// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/aptlogica/sereni-base/internal/utils/helpers"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	// maxBulkRecords is the most records one create, update or delete request may hold
	maxBulkRecords = 100
	maxBodyBytes   = 10 << 20
)

// ---- Output ----

type fieldValue struct {
	key   string
	value interface{}
}

// orderedFields marshals as a JSON object in the table's field order
type orderedFields []fieldValue

func (o orderedFields) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, fv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := json.Marshal(fv.key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(fv.value)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

type recordOut struct {
	ID string `json:"id"`
	// Key holds the primary key fields' values when the table's key is other fields than id
	Key       orderedFields `json:"key,omitempty"`
	Fields    orderedFields `json:"fields"`
	CreatedAt interface{}   `json:"created_at"`
	UpdatedAt interface{}   `json:"updated_at"`

	rowKey string // the record's row key, its identity inside the platform
}

type deletedOut struct {
	ID      string        `json:"id"`
	Key     orderedFields `json:"key,omitempty"`
	Deleted bool          `json:"deleted"`
}

// fieldKeys returns the key of each field in "fields": its name, or its ID with ?keys=id. Fields that share a
// name with another field of the table are keyed by ID, so no value is hidden.
func fieldKeys(fields []*field, byID bool) map[*field]string {
	count := map[string]int{}
	for _, f := range fields {
		count[f.Name]++
	}
	keys := make(map[*field]string, len(fields))
	for _, f := range fields {
		if byID || count[f.Name] > 1 {
			keys[f] = f.PublicID()
		} else {
			keys[f] = f.Name
		}
	}
	return keys
}

// buildRecords turns stored rows into API records with the given fields. A link field becomes a list of
// objects, one per linked record: its id and the values of the lookups that go through the link. Lookups are
// not keys of their own: a selected lookup brings its link field, holding only the selected lookups.
// The objects of the link fields in expand also hold the linked record's fields, under "fields". Without
// lookups (records inside an expand), link objects hold only their id.
func (a *API) buildRecords(ctx context.Context, tc *tableContext, rows []map[string]interface{}, fields []*field, keysByID bool,
	expand expandSet, withLookups bool) ([]recordOut, error) {
	if len(rows) == 0 {
		return []recordOut{}, nil
	}
	keys := fieldKeys(tc.fields, keysByID)
	pk, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return nil, err
	}

	// The fields to return, in order, with the lookups each link field carries
	selected := map[*field]bool{}
	for _, f := range fields {
		selected[f] = true
	}
	var returned []*field
	carried := map[*field][]*field{}
	added := map[*field]bool{}
	for _, f := range fields {
		link := f
		if f.Type == typeLookup {
			link = fieldByID(tc.fields, f.LookupLinkColumnID)
			if link == nil || link.Type != typeLinks {
				continue
			}
		}
		if added[link] {
			continue
		}
		added[link] = true
		returned = append(returned, link)
		if link.Type != typeLinks {
			continue
		}
		// A selected link field carries all its lookups; otherwise only the selected ones
		for _, lf := range tc.fields {
			if withLookups && lf.Type == typeLookup && strings.EqualFold(lf.LookupLinkColumnID, link.ID) && (selected[link] || selected[lf]) {
				carried[link] = append(carried[link], lf)
			}
		}
	}

	linkIDs := map[*field][][]string{}
	linkKeys := map[*field]*recordKey{} // the linked table's key, for the IDs in link objects; nil when it is gone
	lookups := map[*field][]linkLookup{}
	expanded := map[*field]map[string]orderedFields{}
	for _, f := range returned {
		if f.Type != typeLinks {
			continue
		}
		cells := make([]interface{}, len(rows))
		for i, row := range rows {
			cells[i] = row[f.ColumnName]
		}
		ids, err := a.resolveLinks(ctx, tc, f, cells)
		if err != nil {
			return nil, err
		}
		linkIDs[f] = ids
		if linkKeys[f], err = a.linkTargetKey(ctx, tc, f); err != nil {
			return nil, err
		}
		values, err := a.linkLookups(ctx, tc, f, carried[f], ids, keysByID)
		if err != nil {
			return nil, err
		}
		lookups[f] = values
		if node := expand[f]; node != nil {
			if expanded[f], err = a.expandedRecords(ctx, node, ids, keysByID); err != nil {
				return nil, err
			}
		}
	}

	out := make([]recordOut, len(rows))
	for i, row := range rows {
		values := make(orderedFields, 0, len(returned))
		for _, f := range returned {
			var v interface{}
			if f.Type == typeLinks {
				list := make([]orderedFields, 0, len(linkIDs[f][i]))
				for j, id := range linkIDs[f][i] {
					obj := orderedFields{{key: refID, value: linkKeys[f].publicID(id)}}
					for _, lk := range lookups[f] {
						key := lk.key
						if expanded[f] != nil && key == expandKey {
							key = lk.id // "fields" holds the expanded record
						}
						obj = append(obj, fieldValue{key: key, value: lk.values[id]})
					}
					if fv, ok := expanded[f][id]; ok && j < maxExpandPerRecord {
						obj = append(obj, fieldValue{key: expandKey, value: fv})
					}
					list = append(list, obj)
				}
				v = list
			} else {
				v = apiValue(f, row[f.ColumnName])
				if f.Type == typeAttachment || f.Type == typeLookup {
					v = a.signLinks(v)
				}
			}
			values = append(values, fieldValue{key: keys[f], value: v})
		}
		rk := pk.rowKey(row)
		out[i] = recordOut{
			ID:        pk.publicID(rk),
			rowKey:    rk,
			Key:       pk.keyValues(row, keys),
			Fields:    values,
			CreatedAt: apiTime(row["created_time"]),
			UpdatedAt: apiTime(row["last_modified_time"]),
		}
	}
	return out, nil
}

// linkLookup is one lookup in a link field's objects: its key and its value in each linked record
type linkLookup struct {
	key    string
	id     string // the looked-up field's ID, the key when its name is taken
	values map[string]interface{}
}

// lookupTargets returns the linked table and the looked-up fields of the lookups, in order and once each.
// Lookups whose linked table or field no longer exists, or isn't stored, are left out.
func (a *API) lookupTargets(ctx context.Context, base baseRef, link *field, lookups []*field) (*tableInfo, []*field, error) {
	if len(lookups) == 0 || link.LinkTargetModelID == "" {
		return nil, nil, nil
	}
	target, err := a.tableByID(ctx, base, link.LinkTargetModelID)
	if err != nil || target == nil {
		return nil, nil, err
	}
	targetFields, err := a.fields(ctx, base, target)
	if err != nil {
		return nil, nil, err
	}
	var out []*field
	seen := map[*field]bool{}
	for _, lf := range lookups {
		tf := fieldByID(targetFields, lf.LookupTargetColumnID)
		if tf == nil || !tf.physical() || seen[tf] {
			continue
		}
		seen[tf] = true
		out = append(out, tf)
	}
	return target, out, nil
}

// lookupKeys returns the key of each looked-up field in a link object: its name, or its ID with ?keys=id,
// when the name is "id" or when two of the fields share it
func lookupKeys(targets []*field, keysByID bool) map[*field]string {
	keys := fieldKeys(targets, keysByID)
	for f, key := range keys {
		if key == refID {
			keys[f] = f.PublicID()
		}
	}
	return keys
}

// linkLookups returns the lookups a link field carries, with their values in the linked records
func (a *API) linkLookups(ctx context.Context, tc *tableContext, link *field, lookups []*field, linkIDs [][]string, keysByID bool) ([]linkLookup, error) {
	target, targets, err := a.lookupTargets(ctx, tc.base, link, lookups)
	if err != nil || len(targets) == 0 {
		return nil, err
	}
	targetKey, err := a.linkTargetKey(ctx, tc, link)
	if err != nil || targetKey == nil {
		return nil, err
	}
	var ids []string
	seen := map[string]bool{}
	for _, list := range linkIDs {
		for _, id := range list {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	keys := lookupKeys(targets, keysByID)
	out := make([]linkLookup, len(targets))
	for i, tf := range targets {
		out[i] = linkLookup{key: keys[tf], id: tf.PublicID(), values: map[string]interface{}{}}
		if len(ids) == 0 {
			continue
		}
		values, err := a.lookupValues(ctx, target, targetKey.cols, tf, ids)
		if err != nil {
			return nil, err
		}
		out[i].values = values
	}
	return out, nil
}

// linkTargetKey is the primary key of a link field's linked table; nil when the table no longer exists
// It is read once per request for each link field of the table addressed by tc; the linked table's fields are
// not needed for it, so they are not read.
func (a *API) linkTargetKey(ctx context.Context, tc *tableContext, link *field) (*recordKey, error) {
	if k, ok := tc.targetKeys[link]; ok {
		return k, nil
	}
	var k *recordKey
	if link.LinkTargetModelID != "" {
		table, err := a.tableByID(ctx, tc.base, link.LinkTargetModelID)
		if err != nil {
			return nil, err
		}
		if table != nil {
			if k, err = a.recordKeyOf(ctx, &tableContext{base: tc.base, table: table}); err != nil {
				return nil, err
			}
		}
	}
	if tc.targetKeys == nil {
		tc.targetKeys = map[*field]*recordKey{}
	}
	tc.targetKeys[link] = k
	return k, nil
}

// resolveLinks returns, for each link cell, the row keys of the linked records. Cells hold the linked records'
// primary key objects: {"id": "<uuid>"} for the default key, the key columns' values for any other key.
func (a *API) resolveLinks(ctx context.Context, tc *tableContext, f *field, cells []interface{}) ([][]string, error) {
	out := make([][]string, len(cells))
	target, err := a.linkTargetKey(ctx, tc, f)
	if err != nil {
		return nil, err
	}

	// Cells whose object doesn't carry the key columns are looked up in the linked table, once per distinct object
	var lookup []string
	index := map[string]int{}
	for _, cell := range cells {
		list, _ := cell.([]interface{})
		for _, item := range list {
			obj, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if _, direct := cellRowKey(target, obj); direct {
				continue
			}
			key, _ := json.Marshal(obj)
			if _, seen := index[string(key)]; !seen {
				index[string(key)] = len(lookup)
				lookup = append(lookup, string(key))
			}
		}
	}
	found := make([]string, len(lookup))
	if len(lookup) > 0 && target != nil {
		rows, err := a.db.QueryContext(ctx, fmt.Sprintf(
			`SELECT k.ord, row_to_json(x)::text FROM jsonb_array_elements($1::jsonb) WITH ORDINALITY AS k(obj, ord) JOIN %s AS x ON to_jsonb(x) @> k.obj`,
			a.recordsTable(target.tc.table)), "["+strings.Join(lookup, ",")+"]")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ord int64
			var raw string
			if err := rows.Scan(&ord, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			v, err := decodeJSON([]byte(raw))
			if err != nil {
				rows.Close()
				return nil, err
			}
			row, _ := v.(map[string]interface{})
			found[ord-1] = target.rowKey(row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	for i, cell := range cells {
		ids := []string{}
		list, _ := cell.([]interface{})
		for _, item := range list {
			obj, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if id, direct := cellRowKey(target, obj); direct {
				if id != "" {
					ids = append(ids, id)
				}
				continue
			}
			key, _ := json.Marshal(obj)
			if id := found[index[string(key)]]; id != "" {
				ids = append(ids, id)
			}
		}
		out[i] = ids
	}
	return out, nil
}

// cellRowKey reads the row key out of a link cell's key object without a query. direct is false when the object
// doesn't hold the linked table's key columns, so the record has to be looked up; a direct row key is empty when
// the object holds an unusable value. With no linked table (it was deleted) only {"id": …} can be read.
func cellRowKey(target *recordKey, obj map[string]interface{}) (rowKey string, direct bool) {
	if target == nil || target.idKey {
		raw, has := obj[idColumn]
		if !has {
			return "", target == nil // without the table there is nothing to look up
		}
		id, _ := linkCellID(raw)
		return id, true
	}
	for _, col := range target.cols {
		if v, has := obj[col]; !has || v == nil {
			return "", false
		}
	}
	rk, err := target.cols.EncodeRow(obj)
	if err != nil {
		return "", true
	}
	return rk, true
}

// linkCellID reads the record id in a link cell's {"id": ...}: a uuid string, or a number on older tables.
// It is returned as the database holds it; a value that isn't a valid id is not ok.
func linkCellID(v interface{}) (string, bool) {
	switch x := v.(type) {
	case string:
		return helpers.NormalizeRowID(x)
	case json.Number:
		return helpers.NormalizeRowID(x.String())
	}
	return "", false
}

// idJSON is a record id as JSON the way link cells hold it: a quoted uuid, or a bare number on older tables
func idJSON(id string) string {
	if _, err := uuid.Parse(id); err == nil {
		return strconv.Quote(id)
	}
	return id
}

// lookupValues returns the looked-up field's value in each of the linked records, by row key
func (a *API) lookupValues(ctx context.Context, target *tableInfo, key rowkey.Key, tf *field, rowKeys []string) (map[string]interface{}, error) {
	where, whereArgs, err := key.InPredicate("x", rowKeys, 2)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s::text, (to_jsonb(x) -> $1)::text FROM %s AS x WHERE %s`,
		key.JSONExpr("x"), a.recordsTable(target), where), append([]interface{}{tf.ColumnName}, whereArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]interface{}{}
	for rows.Next() {
		var keyObj string
		var raw sql.NullString
		if err := rows.Scan(&keyObj, &raw); err != nil {
			return nil, err
		}
		kv, err := decodeJSON([]byte(keyObj))
		if err != nil {
			return nil, err
		}
		row, _ := kv.(map[string]interface{})
		rk, err := key.EncodeRow(row)
		if err != nil {
			continue
		}
		var v interface{}
		if raw.Valid {
			v, _ = decodeJSON([]byte(raw.String))
		}
		values[rk] = apiValue(tf, v)
	}
	return values, rows.Err()
}

// ---- Reads ----

func decodeJSON(b []byte) (interface{}, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v interface{}
	err := dec.Decode(&v)
	return v, err
}

// queryRows runs a query that returns row_to_json text per row
func (a *API) queryRows(ctx context.Context, query string, args ...interface{}) ([]map[string]interface{}, error) {
	rows, err := a.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]interface{}{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		v, err := decodeJSON([]byte(raw))
		if err != nil {
			return nil, err
		}
		row, _ := v.(map[string]interface{})
		out = append(out, row)
	}
	return out, rows.Err()
}

// queryPage runs listSQL's query: each row's row_to_json text and its sort values (a JSON array)
func (a *API) queryPage(ctx context.Context, query string, args ...interface{}) ([]map[string]interface{}, []json.RawMessage, error) {
	rows, err := a.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, keys := []map[string]interface{}{}, []json.RawMessage{}
	for rows.Next() {
		var raw, key string
		if err := rows.Scan(&raw, &key); err != nil {
			return nil, nil, err
		}
		v, err := decodeJSON([]byte(raw))
		if err != nil {
			return nil, nil, err
		}
		row, _ := v.(map[string]interface{})
		out = append(out, row)
		keys = append(keys, json.RawMessage(key))
	}
	return out, keys, rows.Err()
}

// apiLinks is the linkResolver of a request: it reads the table's own key, linked tables, their keys and their
// records. Each linked table's key is read once per request.
type apiLinks struct {
	a       *API
	ctx     context.Context
	tc      *tableContext // the table the request addresses
	base    baseRef
	targets map[*field]*tableContext
}

func (a *API) linkResolver(ctx context.Context, tc *tableContext) linkResolver {
	return &apiLinks{a: a, ctx: ctx, tc: tc, base: tc.base, targets: map[*field]*tableContext{}}
}

// rowKey is the primary key of the table the request addresses, read on first use (once per request)
func (l *apiLinks) rowKey() (rowkey.Key, error) {
	k, err := l.a.recordKeyOf(l.ctx, l.tc)
	if err != nil {
		return nil, err
	}
	return k.cols, nil
}

// table is a link field's linked table; nil when it no longer exists
func (l *apiLinks) table(link *field) (*tableContext, error) {
	if t, ok := l.targets[link]; ok {
		return t, nil
	}
	t, err := l.a.linkedTable(l.ctx, l.base, link)
	if err != nil {
		return nil, err
	}
	l.targets[link] = t
	return t, nil
}

// allowRead refuses a caller who may not read the link field's table
func (l *apiLinks) allowRead(link *field) error {
	t, err := l.table(link)
	if err != nil || t == nil {
		return err
	}
	return l.a.allowLinkedRead(l.ctx, l.base, t.table)
}

// keys finds what a link cell holds for the linked record named by ref (the filter's value: a record ID for the
// default key, the row key for any other), for link filters: the record's primary key object as a one-item array
func (l *apiLinks) keys(f *field, ref string) ([]string, bool, error) {
	if f.LinkTargetModelID == "" {
		return nil, false, nil
	}
	k, err := l.a.linkTargetKey(l.ctx, l.tc, f)
	if err != nil || k == nil {
		return nil, false, err
	}
	var values []string
	if k.idKey {
		id, ok := DecodeRecordID(ref)
		if !ok {
			return nil, true, errBadRecordRef
		}
		return []string{`[{"id": ` + idJSON(id) + `}]`}, true, nil
	}
	if values, err = k.cols.Decode(ref); err != nil {
		return nil, true, errBadRecordRef
	}
	// The cell holds the key columns with their stored types, so the record's own key object is read
	where, args, err := k.cols.Predicate("x", values, 1)
	if err != nil {
		return nil, true, errBadRecordRef
	}
	rows, err := l.a.db.QueryContext(l.ctx, fmt.Sprintf(`SELECT %s::text FROM %s AS x WHERE %s`,
		k.cols.JSONExpr("x"), l.a.recordsTable(k.tc.table), where), args...)
	if err == nil {
		defer rows.Close()
		if rows.Next() {
			var obj string
			if err := rows.Scan(&obj); err != nil {
				return nil, false, err
			}
			return []string{"[" + obj + "]"}, true, nil
		}
		return []string{textKeyObject(k.cols, values)}, true, rows.Err()
	}
	if isDataException(err) {
		return nil, true, errBadRecordRef
	}
	return nil, false, err
}

// errBadRecordRef means the value names no possible record of the linked table
var errBadRecordRef = errors.New("platform: not a record of the linked table")

// textKeyObject is a key object of the values as text, one array item: it matches no cell when the record doesn't
// exist
func textKeyObject(key rowkey.Key, values []string) string {
	obj := make(map[string]string, len(key))
	for i, col := range key {
		obj[col] = values[i]
	}
	b, _ := json.Marshal(obj)
	return "[" + string(b) + "]"
}

// target is the fields of a link field's linked table; ok is false when it no longer exists
func (l *apiLinks) target(link *field) ([]*field, bool, error) {
	t, err := l.table(link)
	if err != nil || t == nil {
		return nil, false, err
	}
	return t.fields, true, nil
}

// matching returns what link cells hold for the linked records where cond holds (built on the linked table's
// fields, columns without a table prefix): at most limit+1 records, so the caller can tell there are more
func (l *apiLinks) matching(link *field, cond filterTerm, limit int) ([]string, int, error) {
	k, err := l.a.linkTargetKey(l.ctx, l.tc, link)
	if err != nil || k == nil {
		return nil, 0, err
	}
	where, whereArgs, next, err := whereClause([]filterTerm{cond}, 1)
	if err != nil {
		return nil, 0, err
	}
	args := append(whereArgs, limit+1)
	rows, err := l.a.db.QueryContext(l.ctx, fmt.Sprintf(`SELECT %s::text FROM %s AS x%s ORDER BY %s LIMIT $%d`,
		k.cols.JSONExpr("x"), l.a.recordsTable(k.tc.table), where, k.cols.OrderBy("x", false), next), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var arrays []string
	found := 0
	for rows.Next() {
		var obj string
		if err := rows.Scan(&obj); err != nil {
			return nil, 0, err
		}
		found++
		arrays = append(arrays, "["+obj+"]")
	}
	return arrays, found, rows.Err()
}

// GET /records
func (a *API) listRecords(c *gin.Context) {
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	a.runList(c, tc, c.Request.URL.Query())
}

// POST /records/query: the list query in a JSON body, for filters too long or nested for a URL.
// Body: {"where": {...}, "sort": ["-Price"] or "-Price", "select": ["Name"] or "Name", "limit", "cursor", "keys"}.
func (a *API) queryRecords(c *gin.Context) {
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	// No body lists every record, as GET /records does
	body, err := readOptionalBody(c)
	if err == nil {
		err = rejectURLOptions(c, "/records/query", queryBodyKeys)
	}
	if err == nil {
		err = onlyKeys(body, "body", queryBodyKeys...)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	query := url.Values{}
	for _, k := range []string{"sort", "select", "expand"} {
		if v, ok := body[k]; ok && v != nil {
			list, err := stringOrList(v, k)
			if err != nil {
				respondError(c, err)
				return
			}
			query.Set(k, list)
		}
	}
	for _, k := range []string{"cursor", "keys", "search"} {
		if v, ok := body[k]; ok && v != nil {
			s, ok := v.(string)
			if !ok {
				respondError(c, badRequest(k+" must be text."))
				return
			}
			query.Set(k, s)
		}
	}
	if v, ok := body["count"]; ok && v != nil {
		b, ok := v.(bool)
		if !ok {
			respondError(c, badRequest("count must be true or false."))
			return
		}
		query.Set("count", strconv.FormatBool(b))
	}
	if v, ok := body["limit"]; ok && v != nil {
		n, ok := v.(json.Number)
		if !ok {
			respondError(c, badRequest(fmt.Sprintf("limit must be a whole number from 1 to %d.", maxLimit)))
			return
		}
		query.Set("limit", n.String())
	}
	if v, ok := body["where"]; ok && v != nil {
		// Re-encoded and read like the where query parameter, so both give the same filter and cursor
		raw, err := json.Marshal(v)
		if err != nil {
			respondError(c, badRequest("where must be a JSON object."))
			return
		}
		query.Set("where", string(raw))
	}
	a.runList(c, tc, query)
}

// stringOrList reads "a,b" or ["a", "b"] as "a,b"
func stringOrList(v interface{}, name string) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case []interface{}:
		parts := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return "", badRequest(fmt.Sprintf("%s[%d] must be a field name or ID.", name, i))
			}
			parts[i] = s
		}
		return strings.Join(parts, ","), nil
	}
	return "", badRequest(name + " must be a list of field names, or one comma-separated text.")
}

// runList answers a list request: GET /records and POST /records/query
func (a *API) runList(c *gin.Context, tc *tableContext, params url.Values) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), queryTimeout)
	defer cancel()
	fail := func(err error) { respondError(c, timeoutError(ctx, err)) }

	opts, err := parseListOptions(params, tc.fields, a.linkResolver(ctx, tc))
	if err != nil {
		fail(err)
		return
	}
	// A caller limited to own rows lists, and counts, only those
	if opts.filters, err = a.withOwner(ctx, tc.table, opts.filters); err != nil {
		fail(err)
		return
	}
	expand, err := a.parseExpand(ctx, tc, params["expand"]...)
	if err != nil {
		fail(err)
		return
	}
	query, args, err := listSQL(a.recordsTable(tc.table), opts)
	if err != nil {
		fail(err)
		return
	}
	rows, keys, err := a.queryPage(ctx, query, args...)
	if err != nil {
		fail(keysetError(err, opts))
		return
	}
	next := ""
	if len(rows) > opts.limit {
		rows = rows[:opts.limit]
		// The next page starts after the last record of this one
		next = encodeCursor(keys[opts.limit-1], opts.hash)
	}
	out, err := a.buildRecords(ctx, tc, rows, withExpanded(opts.fields, tc.fields, expand), opts.keysByID, expand, true)
	if err != nil {
		fail(err)
		return
	}
	var total *int64
	if opts.count {
		if total, err = a.countRecords(ctx, a.recordsTable(tc.table), opts.filters); err != nil {
			fail(err)
			return
		}
	}
	respondList(c, out, next, opts.limit, total)
}

// countRecords counts the records the filters match
func (a *API) countRecords(ctx context.Context, table string, filters []filterTerm) (*int64, error) {
	query, args, err := countSQL(table, filters)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var n int64
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
	}
	return &n, rows.Err()
}

func keysByID(c *gin.Context) (bool, error) {
	switch c.Query("keys") {
	case "", "name":
		return false, nil
	case "id":
		return true, nil
	}
	return false, badRequest("keys must be id or name.")
}

// readRecord reads the record with the row key, through its primary key columns
func (a *API) readRecord(ctx context.Context, tc *tableContext, rowKey string) (map[string]interface{}, error) {
	k, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return nil, err
	}
	notFoundErr := notFound(fmt.Sprintf("No record with ID %q.", k.publicID(rowKey)))
	where, args, err := k.cols.PredicateFor("t", rowKey, 1)
	if err != nil {
		return nil, notFoundErr
	}
	// Someone else's row is not found for a caller limited to own rows
	if userID, own := ownerOf(ctx); own {
		if err := a.ensureOwnerColumn(ctx, tc.table); err != nil {
			return nil, err
		}
		args = append(args, userID)
		where = fmt.Sprintf("(%s) AND t.%s = $%d", where, pq.QuoteIdentifier(OwnerColumn), len(args))
	}
	rows, err := a.queryRows(ctx, fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE %s`, a.recordsTable(tc.table), where), args...)
	if err != nil {
		if isDataException(err) {
			return nil, notFoundErr
		}
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFoundErr
	}
	return rows[0], nil
}

// GET /records/{id}
func (a *API) getRecord(c *gin.Context) {
	byID, err := keysByID(c)
	if err != nil {
		respondError(c, err)
		return
	}
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	id, err := a.recordFromPath(c, tc)
	if err != nil {
		respondError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), queryTimeout)
	defer cancel()
	expand, err := a.parseExpand(ctx, tc, c.QueryArray("expand")...)
	if err != nil {
		respondError(c, timeoutError(ctx, err))
		return
	}
	row, err := a.readRecord(ctx, tc, id)
	if err != nil {
		respondError(c, timeoutError(ctx, err))
		return
	}
	out, err := a.buildRecords(ctx, tc, []map[string]interface{}{row}, tc.fields, byID, expand, true)
	if err != nil {
		respondError(c, timeoutError(ctx, err))
		return
	}
	respond(c, http.StatusOK, out[0])
}

// respondRecords writes one record, or the list when single is false
func (a *API) respondRecords(c *gin.Context, tc *tableContext, rows []map[string]interface{}, single, byID bool, status int) {
	out, err := a.buildRecords(c, tc, rows, tc.fields, byID, nil, true)
	if err != nil {
		respondError(c, err)
		return
	}
	if single {
		respond(c, status, out[0])
		return
	}
	respond(c, status, out)
}

// ---- Writes ----

// readBody reads the request body as a JSON object, keeping numbers exact
func readBody(c *gin.Context) (map[string]interface{}, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes))
	if err != nil {
		return nil, NewError(CodePayloadTooLarge, "The request body is too large.")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var body map[string]interface{}
	if err := dec.Decode(&body); err != nil || body == nil || dec.More() {
		return nil, badRequest("The request body must be a JSON object.")
	}
	return body, nil
}

// readOptionalBody reads a JSON object body; an empty body is {}
func readOptionalBody(c *gin.Context) (map[string]interface{}, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes))
	if err != nil {
		return nil, NewError(CodePayloadTooLarge, "The request body is too large.")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]interface{}{}, nil
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	return readBody(c)
}

// queryBodyKeys are the options POST /records/query reads from its body
var queryBodyKeys = []string{"where", "sort", "select", "limit", "cursor", "keys", "expand", "search", "count"}

// rejectURLOptions answers bad_request when an endpoint that reads its options from the body gets a query
// option in the URL. It would otherwise be ignored without a word: ?filter[Status]=Open would return every
// record. Other parameters (cache busters, tracking tags) have no meaning here and are ignored.
func rejectURLOptions(c *gin.Context, endpoint string, bodyKeys []string) error {
	params := c.Request.URL.Query()
	names := make([]string, 0, len(params))
	for k := range params {
		if k == "filter" || strings.HasPrefix(k, "filter[") || slices.Contains(bodyKeys, k) {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return nil
	}
	// Every wrong option in one answer: filter[...] options become one where, body options are named together
	sort.Strings(names)
	var filters, conditions []string
	var bodyOpts []string
	bare := false
	for _, k := range names {
		switch m := filterParamPattern.FindStringSubmatch(k); {
		case m != nil:
			op := m[2]
			if op == "" {
				op = "eq"
			}
			cond, _ := json.Marshal(map[string]string{"field": m[1], "op": op, "value": params.Get(k)})
			filters, conditions = append(filters, k), append(conditions, string(cond))
		case slices.Contains(bodyKeys, k):
			bodyOpts = append(bodyOpts, strconv.Quote(k))
		default:
			bare = true
		}
	}
	parts := []string{c.Request.Method + " " + endpoint + " reads its options from the body, not the URL."}
	switch len(filters) {
	case 0:
	case 1:
		parts = append(parts, fmt.Sprintf("Move %s into where, e.g. {\"where\": %s}.", filters[0], conditions[0]))
	default:
		parts = append(parts, fmt.Sprintf("Move %s into where, e.g. {\"where\": {\"match\": \"all\", \"conditions\": [%s]}}.",
			joinAnd(filters), strings.Join(conditions, ", ")))
	}
	if len(bodyOpts) > 0 {
		parts = append(parts, fmt.Sprintf("Send %s in the body instead.", joinAnd(bodyOpts)))
	}
	if bare {
		parts = append(parts, "Move filter into where, e.g. {\"where\": {\"field\": \"Status\", \"value\": \"Open\"}}.")
	}
	return badRequest(strings.Join(parts, " "))
}

// joinAnd joins a list as "a", "a and b" or "a, b and c"
func joinAnd(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// onlyKeys rejects body keys other than the allowed ones, so typos surface
func onlyKeys(obj map[string]interface{}, where string, allowed ...string) error {
	for k := range obj {
		ok := false
		for _, a := range allowed {
			if k == a {
				ok = true
			}
		}
		if !ok {
			return badRequest(fmt.Sprintf("%s: unknown key %q. Allowed: %s.", where, k, strings.Join(allowed, ", ")))
		}
	}
	return nil
}

func objectOf(v interface{}, where string) (map[string]interface{}, error) {
	if v == nil {
		return map[string]interface{}{}, nil
	}
	obj, ok := v.(map[string]interface{})
	if !ok {
		return nil, badRequest(where + " must be a JSON object.")
	}
	return obj, nil
}

// recordsArray reads body["records"]: 1 to 100 objects
func recordsArray(body map[string]interface{}) ([]map[string]interface{}, error) {
	list, ok := body["records"].([]interface{})
	if !ok || len(list) == 0 {
		return nil, badRequest("records must be a non-empty array.")
	}
	if len(list) > maxBulkRecords {
		return nil, NewError(CodePayloadTooLarge, fmt.Sprintf("At most %d records per request; this one has %d.", maxBulkRecords, len(list)))
	}
	out := make([]map[string]interface{}, len(list))
	for i, item := range list {
		obj, err := objectOf(item, fmt.Sprintf("records[%d]", i))
		if err != nil || item == nil {
			return nil, badRequest(fmt.Sprintf("records[%d] must be a JSON object.", i))
		}
		out[i] = obj
	}
	return out, nil
}

type writeInput struct {
	values map[string]interface{} // by column name
	links  map[*field][]string
}

// convertFields validates a record's "fields" and converts them for storage. index is the record's position
// in a bulk request, or -1. Link fields are only accepted when allowLinks is set (single-record writes).
func convertFields(fields []*field, input map[string]interface{}, index int, allowLinks bool) (writeInput, []ErrorDetail) {
	in := writeInput{values: map[string]interface{}{}, links: map[*field][]string{}}
	var details []ErrorDetail
	issue := func(key, msg string) {
		d := ErrorDetail{Field: key, Issue: msg}
		if index >= 0 {
			i := index
			d.Index = &i
		}
		details = append(details, d)
	}

	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seen := map[*field]bool{}
	for _, key := range keys {
		f, err := resolveField(fields, key)
		if err != nil {
			var apiErr *Error
			if errors.As(err, &apiErr) && apiErr.Code == CodeAmbiguousName {
				issue(key, "several fields have this name; use the field ID")
			} else if _, isFormula := hiddenFormula(fields, key); isFormula {
				issue(key, "formula field; formula fields aren't in the API yet and can't be written")
			} else {
				issue(key, "unknown field")
			}
			continue
		}
		if seen[f] {
			issue(key, "is given twice (by name and by ID)")
			continue
		}
		seen[f] = true

		if f.Type == typeLinks {
			if !allowLinks {
				issue(key, "link fields can only be set when writing one record")
				continue
			}
			ids, msg := linkInput(f, input[key])
			if msg != "" {
				issue(key, msg)
				continue
			}
			in.links[f] = ids
			continue
		}
		value, msg := dbValue(f, input[key])
		if msg != "" {
			issue(key, msg)
			continue
		}
		in.values[f.ColumnName] = value
	}
	return in, details
}

// linkInput reads a link field's value: an array of the linked records' IDs (rec_… for the default key, the key
// value or row key for any other), or of objects with an id as the API returns them (other keys are ignored);
// null clears the field. The IDs are read against the linked table's key later (see checkLinkTargets).
func linkInput(f *field, v interface{}) ([]string, string) {
	const invalid = "must be an array of the linked records' IDs, or of objects with an id"
	if v == nil {
		return []string{}, ""
	}
	list, ok := v.([]interface{})
	if !ok {
		return nil, invalid
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, item := range list {
		if obj, isObject := item.(map[string]interface{}); isObject {
			item = obj[refID]
		}
		var s string
		switch x := item.(type) {
		case string:
			s = strings.TrimSpace(x)
		case json.Number:
			s = x.String()
		}
		if s == "" {
			return nil, invalid
		}
		if !seen[s] {
			seen[s] = true
			ids = append(ids, s)
		}
	}
	if !f.LinkMulti && len(ids) > 1 {
		return nil, "links to one record only"
	}
	return ids, ""
}

// checkLinkTargets reads the link values as row keys of the linked tables (links is changed in place) and
// reports the ones that point to records that don't exist
func (a *API) checkLinkTargets(ctx context.Context, tc *tableContext, links map[*field][]string) ([]ErrorDetail, error) {
	var details []ErrorDetail
	for _, f := range tc.fields {
		ids, ok := links[f]
		if !ok || len(ids) == 0 {
			continue
		}
		targetTC, err := a.linkedTable(ctx, tc.base, f)
		if err != nil {
			return nil, err
		}
		if targetTC == nil {
			details = append(details, ErrorDetail{Field: f.Name, Issue: "the linked table no longer exists"})
			continue
		}
		tk, err := a.recordKeyOf(ctx, targetTC)
		if err != nil {
			return nil, err
		}
		// Each ID as the row key of the linked record
		rowKeys := make([]string, 0, len(ids))
		given := map[string]string{} // row key -> the ID as sent
		for _, id := range ids {
			rk, ok := tk.rowKeyFromID(id)
			if !ok {
				details = append(details, ErrorDetail{Field: f.Name, ID: id, Issue: "not a record ID of the linked table"})
				continue
			}
			if _, dup := given[rk]; !dup {
				given[rk] = id
				rowKeys = append(rowKeys, rk)
			}
		}
		if len(rowKeys) == 0 {
			continue
		}
		where, args, err := tk.cols.InPredicate("x", rowKeys, 1)
		if err != nil {
			return nil, err
		}
		rows, err := a.queryRows(ctx, fmt.Sprintf(`SELECT row_to_json(x)::text FROM %s AS x WHERE %s`, a.recordsTable(targetTC.table), where), args...)
		if err != nil {
			return nil, err
		}
		exists := map[string]bool{}
		for _, row := range rows {
			exists[tk.rowKey(row)] = true
		}
		for _, rk := range rowKeys {
			if !exists[rk] {
				details = append(details, ErrorDetail{Field: f.Name, ID: given[rk], Issue: "no record with this ID in the linked table"})
			}
		}
		links[f] = rowKeys
	}
	return details, nil
}

// rowKeyFromID reads the ID a request gives for a record of the table as the record's row key: a record ID for
// the default key, otherwise the row key itself. ok is false when it can't name a record of this table.
func (k *recordKey) rowKeyFromID(id string) (string, bool) {
	if k.idKey {
		return DecodeRecordID(id)
	}
	if _, err := k.cols.Decode(id); err != nil {
		return "", false
	}
	return id, true
}

// applyLinks makes each given link field hold exactly the given records (row keys of the linked table), linking
// and unlinking one pair at a time so both sides stay in sync. It runs after the record is saved, outside its
// transaction.
func (a *API) applyLinks(ctx context.Context, tc *tableContext, row map[string]interface{}, links map[*field][]string) error {
	pk, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return err
	}
	id := pk.rowKey(row)
	for _, f := range tc.fields {
		want, ok := links[f]
		if !ok {
			continue
		}
		current, err := a.resolveLinks(ctx, tc, f, []interface{}{row[f.ColumnName]})
		if err != nil {
			return err
		}
		targetKey, err := a.linkTargetKey(ctx, tc, f)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, t := range current[0] {
			have[t] = true
		}
		keep := map[string]bool{}
		for _, t := range want {
			keep[t] = true
		}
		change := func(target string, action string) error {
			_, err := a.records.UpdateRawDataForLinks(ctx, a.schema, dto.UpdateRowDataLinksRequest{
				ModelID: tc.table.ID, ColumnId: f.ID, SourceRowId: id, TargetRowId: target, Action: action,
			})
			if err != nil {
				return NewError(CodeValidationFailed,
					"The record was saved, but its link fields could not be updated.",
					ErrorDetail{Field: f.Name, ID: targetKey.publicID(target), Issue: userMessage(err)})
			}
			return nil
		}
		for _, t := range current[0] {
			if !keep[t] {
				if err := change(t, "unlink"); err != nil {
					return err
				}
			}
		}
		for _, t := range want {
			if !have[t] {
				if err := change(t, "link"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func modelOf(t *tableInfo) (tenant.Model, error) {
	id, err := uuid.Parse(t.ID)
	if err != nil {
		return tenant.Model{}, fmt.Errorf("table %s has an invalid ID: %w", t.ID, err)
	}
	baseID, _ := uuid.Parse(t.BaseID)
	return tenant.Model{ID: id, BaseID: baseID, Title: t.Title, Alias: t.Alias}, nil
}

// writeError turns a write service error into the API error; recordIDs gives the ID of each record in the
// request, for not-found details
func writeError(err error, recordIDs func(int) string) error {
	var recErr *app_errors.RecordWriteError
	if !errors.As(err, &recErr) {
		if stopped := stoppedWriteError(err); stopped != nil {
			return stopped
		}
		return err
	}
	index := recErr.Index
	if errors.Is(recErr.Err, app_errors.ErrRecordNotFound) {
		return NewError(CodeNotFound, "Some records don't exist. Nothing was changed.",
			ErrorDetail{Index: &index, ID: recordIDs(index), Issue: "no record with this ID"})
	}
	if errors.Is(recErr.Err, app_errors.DatabaseError) {
		return recErr.Err
	}
	// A busy table or a failed automation isn't about this record's values; a rejection is, and names it below
	if !errors.Is(recErr.Err, app_errors.AutomationRejected) {
		if stopped := stoppedWriteError(recErr.Err); stopped != nil {
			return stopped
		}
	}
	return NewError(CodeValidationFailed, "Some records can't be saved. Nothing was changed.",
		ErrorDetail{Index: &index, Issue: userMessage(recErr.Err)})
}

// stoppedWriteError is the API error for a write stopped by the table's automations or by a busy database,
// or nil for other errors. A trigger function that raised an error gives its own message.
func stoppedWriteError(err error) *Error {
	switch {
	case errors.Is(err, app_errors.AutomationRejected):
		return NewError(CodeValidationFailed, userMessage(err))
	case errors.Is(err, app_errors.AutomationFailed):
		return NewError(CodeInternalError, userMessage(err))
	case errors.Is(err, app_errors.DatabaseBusy):
		return NewError(CodeConflict, userMessage(err))
	}
	return nil
}

// cantSaveMessage is shown for a write error that has no message meant for users
const cantSaveMessage = "This change can't be saved."

// userMessage is the message the app shows for a write error. Errors without a message meant for users get
// the app's message for their kind, never their internal text.
func userMessage(err error) string {
	var detailed *app_errors.DetailedError
	if errors.As(err, &detailed) && detailed.Message != "" {
		return detailed.Message
	}
	var apiErr *app_errors.APIError
	if errors.As(err, &apiErr) && apiErr.Message != "" {
		return apiErr.Message
	}
	if code := responseConst.MapError(err); code != "" {
		if meta, ok := responseConst.ErrorCodes[code]; ok && meta.Message != "" && !errors.Is(err, app_errors.DatabaseError) {
			return meta.Message
		}
	}
	logger.Get().Warn().Err(err).Msg("public API write error without a message for users")
	return cantSaveMessage
}

func validationFailed(details []ErrorDetail) error {
	return NewError(CodeValidationFailed, "Some fields have invalid values. Nothing was saved.", details...)
}

// POST /records: {"fields": {...}} creates one record; {"records": [{"fields": {...}}]} creates many
func (a *API) createRecords(c *gin.Context) {
	body, err := readBody(c)
	if err != nil {
		respondError(c, err)
		return
	}
	_, many := body["records"]
	var inputs []map[string]interface{}
	if many {
		if err = onlyKeys(body, "body", "records"); err == nil {
			inputs, err = recordsArray(body)
		}
	} else {
		if err = onlyKeys(body, "body", "fields"); err == nil {
			var obj map[string]interface{}
			obj, err = objectOf(body["fields"], "fields")
			inputs = []map[string]interface{}{{"fields": obj}}
		}
	}
	if err == nil && many {
		for i, in := range inputs {
			if err = onlyKeys(in, fmt.Sprintf("records[%d]", i), "fields"); err != nil {
				break
			}
		}
	}
	if err != nil {
		respondError(c, err)
		return
	}

	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	writes := make([]writeInput, len(inputs))
	values := make([]map[string]interface{}, len(inputs))
	var details []ErrorDetail
	for i, in := range inputs {
		fields, err := objectOf(in["fields"], fmt.Sprintf("records[%d].fields", i))
		if err != nil {
			respondError(c, err)
			return
		}
		index := i
		if !many {
			index = -1
		}
		w, d := convertFields(tc.fields, fields, index, !many)
		writes[i], values[i] = w, w.values
		details = append(details, d...)
	}
	if !many && len(details) == 0 {
		d, err := a.checkLinkTargets(c, tc, writes[0].links)
		if err != nil {
			respondError(c, err)
			return
		}
		details = append(details, d...)
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}

	model, err := modelOf(tc.table)
	if err != nil {
		respondError(c, err)
		return
	}
	// The records of a caller limited to own rows are theirs
	if userID, own := ownerOf(c.Request.Context()); own {
		if err := a.ensureOwnerColumn(c.Request.Context(), tc.table); err != nil {
			respondError(c, err)
			return
		}
		for _, v := range values {
			v[OwnerColumn] = userID
		}
	}
	rows, err := a.records.CreateRecordsForAPI(c.Request.Context(), a.schema, model, values)
	if err != nil {
		respondError(c, writeError(err, func(int) string { return "" }))
		return
	}
	if !many && len(writes[0].links) > 0 {
		if err := a.applyLinks(c, tc, rows[0], writes[0].links); err != nil {
			respondError(c, err)
			return
		}
		pk, err := a.recordKeyOf(c, tc)
		if err != nil {
			respondError(c, err)
			return
		}
		if rows[0], err = a.readRecord(c, tc, pk.rowKey(rows[0])); err != nil {
			respondError(c, err)
			return
		}
	}
	a.respondRecords(c, tc, rows, !many, c.Query("keys") == "id", http.StatusCreated)
}

// PATCH /records/{id}: {"fields": {...}} changes only the fields sent
func (a *API) updateRecord(c *gin.Context) {
	body, err := readBody(c)
	if err == nil {
		err = onlyKeys(body, "body", "fields")
	}
	var fields map[string]interface{}
	if err == nil {
		fields, err = objectOf(body["fields"], "fields")
	}
	if err != nil {
		respondError(c, err)
		return
	}
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	id, err := a.recordFromPath(c, tc)
	if err != nil {
		respondError(c, err)
		return
	}
	w, details := convertFields(tc.fields, fields, -1, true)
	if len(details) == 0 {
		d, err := a.checkLinkTargets(c, tc, w.links)
		if err != nil {
			respondError(c, err)
			return
		}
		details = d
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}

	model, err := modelOf(tc.table)
	if err != nil {
		respondError(c, err)
		return
	}
	if missing, err := a.notOwned(c.Request.Context(), tc, []string{id}); err != nil {
		respondError(c, err)
		return
	} else if len(missing) > 0 {
		respondError(c, notFound(fmt.Sprintf("No record %s.", pathRef(c).label())))
		return
	}
	rows, err := a.records.UpdateRecordsForAPI(c.Request.Context(), a.schema, model, []dto.APIRecordUpdate{{RowID: id, Values: w.values}})
	if err != nil {
		var recErr *app_errors.RecordWriteError
		if errors.As(err, &recErr) && errors.Is(recErr.Err, app_errors.ErrRecordNotFound) {
			respondError(c, notFound(fmt.Sprintf("No record %s.", pathRef(c).label())))
			return
		}
		respondError(c, writeError(err, func(int) string { return pathRef(c).label() }))
		return
	}
	if len(w.links) > 0 {
		if err := a.applyLinks(c, tc, rows[0], w.links); err != nil {
			respondError(c, err)
			return
		}
		if rows[0], err = a.readRecord(c, tc, id); err != nil {
			respondError(c, err)
			return
		}
	}
	a.respondRecords(c, tc, rows, true, c.Query("keys") == "id", http.StatusOK)
}

// PATCH /records: {"records": [{"id": "rec_1", "fields": {...}}]}. On a table whose primary key is other fields,
// each record has "key": {"SKU": "A1", "Region": "EU"} instead (or "id" with the value of a one-field key).
func (a *API) updateRecords(c *gin.Context) {
	body, err := readBody(c)
	if err == nil {
		err = onlyKeys(body, "body", "records")
	}
	var inputs []map[string]interface{}
	if err == nil {
		inputs, err = recordsArray(body)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	refs := make([]recordRef, len(inputs))
	for i, in := range inputs {
		where := fmt.Sprintf("records[%d]", i)
		if err := onlyKeys(in, where, "id", "key", "fields"); err != nil {
			respondError(c, err)
			return
		}
		ref, err := bulkRef(in["id"], in["key"], where)
		if err != nil {
			respondError(c, err)
			return
		}
		refs[i] = ref
	}
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	ids, err := a.recordRefs(c, tc, refs, "records")
	if err != nil {
		respondError(c, err)
		return
	}
	updates := make([]dto.APIRecordUpdate, len(inputs))
	var details []ErrorDetail
	for i, in := range inputs {
		fields, err := objectOf(in["fields"], fmt.Sprintf("records[%d].fields", i))
		if err != nil {
			respondError(c, err)
			return
		}
		w, d := convertFields(tc.fields, fields, i, false)
		updates[i] = dto.APIRecordUpdate{RowID: ids[i], Values: w.values}
		details = append(details, d...)
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}

	model, err := modelOf(tc.table)
	if err != nil {
		respondError(c, err)
		return
	}
	if missing, err := a.notOwned(c.Request.Context(), tc, ids); err != nil {
		respondError(c, err)
		return
	} else if len(missing) > 0 {
		details := make([]ErrorDetail, len(missing))
		for i, at := range missing {
			details[i] = ErrorDetail{ID: refs[at].label(), Issue: "no record with this ID or key"}
		}
		respondError(c, NewError(CodeNotFound, "Some records don't exist. Nothing was changed.", details...))
		return
	}
	rows, err := a.records.UpdateRecordsForAPI(c.Request.Context(), a.schema, model, updates)
	if err != nil {
		respondError(c, writeError(err, func(i int) string { return refs[i].label() }))
		return
	}
	a.respondRecords(c, tc, rows, false, c.Query("keys") == "id", http.StatusOK)
}

// deleteIDs deletes the records, or none of them when some don't exist; refs are the IDs or keys sent for them
func (a *API) deleteIDs(c *gin.Context, tc *tableContext, ids []string, refs []string) ([]deletedOut, error) {
	model, err := modelOf(tc.table)
	if err != nil {
		return nil, err
	}
	pk, err := a.recordKeyOf(c, tc)
	if err != nil {
		return nil, err
	}
	keyOf := map[string]orderedFields{}
	if !pk.idKey {
		where, args, err := pk.cols.InPredicate("t", ids, 1)
		if err != nil {
			return nil, err
		}
		rows, err := a.queryRows(c, fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE %s`, a.recordsTable(tc.table), where), args...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			keyOf[pk.rowKey(row)] = pk.keyValues(row, fieldKeys(tc.fields, false))
		}
	}
	if notOwned, err := a.notOwned(c.Request.Context(), tc, ids); err != nil {
		return nil, err
	} else if len(notOwned) > 0 {
		details := make([]ErrorDetail, len(notOwned))
		for i, at := range notOwned {
			details[i] = ErrorDetail{ID: refs[at], Issue: "no record with this ID or key"}
		}
		return nil, NewError(CodeNotFound, "Some records don't exist. Nothing was deleted.", details...)
	}
	missing, err := a.records.DeleteRecordsForAPI(c.Request.Context(), a.schema, model, ids)
	if err != nil {
		if stopped := stoppedWriteError(err); stopped != nil {
			return nil, stopped
		}
		return nil, err
	}
	if len(missing) > 0 {
		ref := map[string]string{}
		for i, id := range ids {
			ref[id] = refs[i]
		}
		details := make([]ErrorDetail, len(missing))
		for i, id := range missing {
			details[i] = ErrorDetail{ID: ref[id], Issue: "no record with this ID or key"}
		}
		return nil, NewError(CodeNotFound, "Some records don't exist. Nothing was deleted.", details...)
	}
	out := make([]deletedOut, len(ids))
	for i, id := range ids {
		out[i] = deletedOut{ID: pk.publicID(id), Key: keyOf[id], Deleted: true}
	}
	return out, nil
}

// DELETE /records/{id}
func (a *API) deleteRecord(c *gin.Context) {
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	id, err := a.recordFromPath(c, tc)
	if err != nil {
		respondError(c, err)
		return
	}
	out, err := a.deleteIDs(c, tc, []string{id}, []string{pathRef(c).label()})
	if err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) && apiErr.Code == CodeNotFound && len(apiErr.Details) > 0 {
			err = notFound(fmt.Sprintf("No record %s.", pathRef(c).label()))
		}
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, out[0])
}

// POST /records/delete: {"ids": ["rec_1", "rec_2"]}. On a table whose primary key is other fields,
// {"keys": [{"SKU": "A1", "Region": "EU"}]} (or "ids" with the values of a one-field key).
func (a *API) deleteRecords(c *gin.Context) {
	body, err := readBody(c)
	if err == nil {
		err = onlyKeys(body, "body", "ids", "keys")
	}
	if err != nil {
		respondError(c, err)
		return
	}
	part := "ids"
	if _, hasKeys := body["keys"]; hasKeys {
		if _, hasIDs := body["ids"]; hasIDs {
			respondError(c, badRequest("Send ids or keys, not both."))
			return
		}
		part = "keys"
	}
	list, ok := body[part].([]interface{})
	if !ok || len(list) == 0 {
		respondError(c, badRequest("ids must be a non-empty array of record IDs, or keys a non-empty array of key objects."))
		return
	}
	if len(list) > maxBulkRecords {
		respondError(c, NewError(CodePayloadTooLarge, fmt.Sprintf("At most %d records per request; this one has %d.", maxBulkRecords, len(list))))
		return
	}
	refs := make([]recordRef, len(list))
	for i, item := range list {
		where := fmt.Sprintf("%s[%d]", part, i)
		var ref recordRef
		if part == "keys" {
			ref, err = bulkRef(nil, item, where)
		} else {
			ref, err = bulkRef(item, nil, where)
		}
		if err != nil {
			respondError(c, err)
			return
		}
		refs[i] = ref
	}
	tc, err := a.resolveTablePath(c)
	if err != nil {
		respondError(c, err)
		return
	}
	ids, err := a.recordRefs(c, tc, refs, part)
	if err != nil {
		respondError(c, err)
		return
	}
	labels := make([]string, len(refs))
	for i, ref := range refs {
		labels[i] = ref.label()
	}
	out, err := a.deleteIDs(c, tc, ids, labels)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, out)
}

// bulkRef reads how a bulk request names a record: an id (a record ID, or the value of a one-field key) or a
// key object
func bulkRef(id, key interface{}, where string) (recordRef, error) {
	switch {
	case id != nil && key != nil:
		return recordRef{}, badRequest(fmt.Sprintf("%s: send id or key, not both.", where))
	case key != nil:
		obj, ok := key.(map[string]interface{})
		if !ok || len(obj) == 0 {
			return recordRef{}, badRequest(fmt.Sprintf(`%s: the key must be an object of the key fields' values, like {"SKU": "A1", "Region": "EU"}.`, where))
		}
		return recordRef{key: obj}, nil
	}
	switch v := id.(type) {
	case string:
		return recordRef{ref: v}, nil
	case json.Number:
		return recordRef{ref: v.String()}, nil
	}
	return recordRef{}, badRequest(fmt.Sprintf("%s: needs a record ID, or a key object.", where))
}
