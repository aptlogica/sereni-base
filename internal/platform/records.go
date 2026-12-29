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
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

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
	// CreatedBy and UpdatedBy are null for records from before they were saved
	CreatedBy *actorOut `json:"created_by"`
	UpdatedBy *actorOut `json:"updated_by"`
	// Owner is shown to secret keys only: the app user "own rows" gives the record to
	Owner *ownerOut `json:"owner,omitempty"`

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

	who, _ := callerOf(ctx)
	showOwner := who.Secret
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
			CreatedBy: actorOf(row["created_by"]),
			UpdatedBy: actorOf(row["last_modified_by"]),
		}
		if showOwner {
			owner, _ := row[OwnerColumn].(string)
			out[i].Owner = &ownerOut{owner}
		}
	}
	a.namePeople(ctx, tc.base, out)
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

// maxBulkLinks is how many linked records a request for several records may name
const maxBulkLinks = 1000

type writeInput struct {
	index  int                    // of the record in a bulk request, or -1
	values map[string]interface{} // by column name
	links  map[*field][]string
	users  []userFieldWrite               // user fields: their values wait for checkUsers
	add    map[string]dto.APINumberChange // number fields to add to, by column name
	files  []attachmentWrite              // attachment fields: their values wait for attachFiles
}

// detail is a problem with a field of this record
func (w writeInput) detail(field, id, issue string) ErrorDetail {
	d := ErrorDetail{Field: field, ID: id, Issue: issue}
	if w.index >= 0 {
		i := w.index
		d.Index = &i
	}
	return d
}

// changes tells whether the write changes anything in the record
func (w writeInput) changes() bool {
	return len(w.values) > 0 || len(w.links) > 0 || len(w.files) > 0 || len(w.add) > 0
}

// addTypes are the fields a number can be added to
var addTypes = map[string]bool{typeNumber: true, typeDecimal: true, typeCurrency: true, typePercent: true}

// numberChange reads {"add": -1}, which changes a number by an amount instead of setting it. ok is false for
// any other value.
func numberChange(f *field, v interface{}) (change dto.APINumberChange, issue string, ok bool) {
	obj, isObject := v.(map[string]interface{})
	if !isObject || !addTypes[f.Type] {
		return change, "", false
	}
	by, given := obj["add"]
	if !given || len(obj) != 1 {
		return change, `must be a number, or {"add": number} to change it by an amount`, true
	}
	n, isNumber := by.(json.Number)
	if !isNumber {
		return change, "add must be a number", true
	}
	if _, err := n.Float64(); err != nil {
		return change, "add must be a number", true
	}
	change = dto.APINumberChange{By: n.String(), Places: -1}
	if f.Type == typeNumber {
		if _, issue := wholeNumber(by, math.MinInt32, math.MaxInt32); issue != "" {
			return change, "add " + issue, true
		}
	} else if f.Rules.Places >= 0 {
		change.Places = f.Rules.Places
	}
	return change, "", true
}

// convertFields validates a record's "fields" and converts them for storage. index is the record's position
// in a bulk request, or -1. update is set for records that exist, whose numbers can be changed by an amount.
func convertFields(fields []*field, input map[string]interface{}, index int, update bool) (writeInput, []ErrorDetail) {
	in := writeInput{index: index, values: map[string]interface{}{}, links: map[*field][]string{}, add: map[string]dto.APINumberChange{}}
	var details []ErrorDetail
	issue := func(key, msg string) { details = append(details, in.detail(key, "", msg)) }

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
			ids, msg := linkInput(f, input[key])
			if msg != "" {
				issue(key, msg)
				continue
			}
			in.links[f] = ids
			continue
		}
		if f.Type == typeUser && input[key] != nil && !f.ReadOnly {
			ids, ok := userIDsOf(input[key])
			switch {
			case !ok:
				issue(key, "must be a user ID, or a list of user IDs")
			case !f.Multiple && len(ids) > 1:
				issue(key, "takes one user")
			case len(ids) == 0:
				in.values[f.ColumnName] = nil
			default:
				in.users = append(in.users, userFieldWrite{field: f, ids: ids, index: index})
			}
			continue
		}
		if f.Type == typeAttachment && input[key] != nil {
			items, msg := attachmentInput(input[key])
			switch {
			case msg != "":
				issue(key, msg)
			case len(items) == 0:
				in.values[f.ColumnName] = nil
			default:
				in.files = append(in.files, attachmentWrite{field: f, index: index, items: items})
			}
			continue
		}
		if change, msg, ok := numberChange(f, input[key]); ok && !f.ReadOnly {
			switch {
			case msg != "":
				issue(key, msg)
			case !update:
				issue(key, "add changes the number of a record that exists; send the number itself for a new one")
			default:
				in.add[f.ColumnName] = change
			}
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

// checkLinkTargets reads the link values of the writes as row keys of the linked tables (links is changed in
// place) and reports the ones that point to records that don't exist. A caller may link only to records they may
// read, so a link can't be used to find out which records a table has. Records that are linked already may stay:
// rowKeys are the records being changed, nil for new ones.
func (a *API) checkLinkTargets(ctx context.Context, tc *tableContext, rowKeys []string, writes []writeInput) ([]ErrorDetail, error) {
	total := 0
	for _, w := range writes {
		for _, ids := range w.links {
			total += len(ids)
		}
	}
	if len(writes) > 1 && total > maxBulkLinks {
		return nil, NewError(CodePayloadTooLarge, fmt.Sprintf("At most %d links per bulk request; this one has %d.", maxBulkLinks, total))
	}
	var details []ErrorDetail
	for _, f := range tc.fields {
		bad := func(w writeInput, id, issue string) { details = append(details, w.detail(f.Name, id, issue)) }
		var targetTC *tableContext
		var tk *recordKey
		wanted := make([][]string, len(writes)) // row keys, by record
		given := map[string]string{}            // row key -> the ID as sent
		var all []string
		for i, w := range writes {
			ids := w.links[f]
			if len(ids) == 0 {
				continue
			}
			if targetTC == nil {
				var err error
				if targetTC, err = a.linkedTable(ctx, tc.base, f); err != nil {
					return nil, err
				}
				if targetTC == nil {
					bad(w, "", "the linked table no longer exists")
					break
				}
				if tk, err = a.recordKeyOf(ctx, targetTC); err != nil {
					return nil, err
				}
			}
			for _, id := range ids {
				rk, ok := tk.rowKeyFromID(id)
				if !ok {
					bad(w, id, "not a record ID of the linked table")
					continue
				}
				if _, seen := given[rk]; !seen {
					given[rk] = id
					all = append(all, rk)
				}
				if !slices.Contains(wanted[i], rk) {
					wanted[i] = append(wanted[i], rk)
				}
			}
		}
		if len(all) == 0 {
			continue
		}
		linkable, err := a.linkableRows(ctx, tc, rowKeys, f, targetTC, wanted)
		if err != nil {
			return nil, err
		}
		where, args, err := tk.cols.InPredicate("x", all, 1)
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
		for i, w := range writes {
			if len(w.links[f]) == 0 {
				continue
			}
			for _, rk := range wanted[i] {
				if !exists[rk] || !linkable(i, rk) {
					bad(w, given[rk], "no record with this ID in the linked table")
				}
			}
			w.links[f] = wanted[i]
		}
	}
	return details, nil
}

// linkableRows tells which of the wanted records of the linked table (row keys, by record of the request) the
// caller may link to: with a rule for own rows only theirs. It is an error when they need a record of a table
// they can't read.
func (a *API) linkableRows(ctx context.Context, tc *tableContext, rowKeys []string, f *field, target *tableContext, wanted [][]string) (func(i int, rk string) bool, error) {
	who, ok := callerOf(ctx)
	if !ok || a.access == nil {
		return nil, errAccessUnavailable
	}
	any := func(int, string) bool { return true }
	if who.Secret {
		return any, nil
	}
	rows, refused := a.access.Authorize(ctx, a.schema, tc.base.ID, who.token, http.MethodGet, "/tables/"+target.table.Alias+"/records")
	if refused == nil && !rows.OwnOnly {
		return any, nil
	}
	linked := make([]map[string]bool, len(wanted))
	var added []string
	for i, want := range wanted {
		linked[i] = map[string]bool{}
		if len(want) > 0 && rowKeys != nil {
			row, err := a.readRecord(ctx, tc, rowKeys[i])
			if err != nil {
				return nil, err
			}
			current, err := a.resolveLinks(ctx, tc, f, []interface{}{row[f.ColumnName]})
			if err != nil {
				return nil, err
			}
			for _, rk := range current[0] {
				linked[i][rk] = true
			}
		}
		for _, rk := range want {
			if !linked[i][rk] {
				added = append(added, rk)
			}
		}
	}
	if len(added) == 0 {
		return any, nil
	}
	if refused != nil {
		var e *Error
		if errors.As(refused, &e) && e.Code == CodeForbidden {
			return nil, NewError(CodeForbidden, fmt.Sprintf("The access rules don't let you read %q, so you can't link to its records.", target.table.Title))
		}
		return nil, refused
	}
	owned, err := a.ownedRows(ctx, target, rows.UserID, added)
	if err != nil {
		return nil, err
	}
	return func(i int, rk string) bool { return linked[i][rk] || owned[rk] }, nil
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

// linkWrites are the link fields of a write, in field order
func linkWrites(ctx context.Context, tc *tableContext, w writeInput) []dto.APILinkWrite {
	var out []dto.APILinkWrite
	for _, f := range tc.fields {
		if targets, ok := w.links[f]; ok {
			out = append(out, dto.APILinkWrite{ColumnID: f.ID, Targets: targets, UpdatedBy: actorRef(ctx)})
		}
	}
	return out
}

// linkError names the field and the record of a link that couldn't be saved; nil for other errors
func (a *API) linkError(ctx context.Context, tc *tableContext, err error) error {
	var rec *app_errors.RecordWriteError
	var link *app_errors.LinkWriteError
	if !errors.As(err, &rec) || !errors.As(rec.Err, &link) {
		return nil
	}
	index := rec.Index
	d := ErrorDetail{Index: &index, ID: link.Target, Issue: userMessage(link.Err)}
	for _, f := range tc.fields {
		if f.ID != link.ColumnID {
			continue
		}
		d.Field = f.Name
		if key, err := a.linkTargetKey(ctx, tc, f); err == nil && key != nil {
			d.ID = key.publicID(link.Target)
		}
	}
	return NewError(CodeValidationFailed, "Some records can't be saved. Nothing was changed.", d)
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
	if errors.Is(recErr.Err, app_errors.ErrRecordChanged) {
		return NewError(CodeRecordChanged, "Someone else changed this record after you read it. Nothing was saved. Read it again and repeat your change.",
			ErrorDetail{Index: &index, ID: recordIDs(index), Issue: "updated_at is no longer the one in " + ifUpdatedAt})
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
	issue := userMessage(recErr.Err)
	fields := app_errors.ErrorFields(recErr.Err)
	if len(fields) == 0 {
		fields = []string{""}
	}
	details := make([]ErrorDetail, len(fields))
	for i, f := range fields {
		details[i] = at(index, f, issue)
	}
	return NewError(CodeValidationFailed, "Some records can't be saved. Nothing was changed.", details...)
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

// attachOrRefuse runs attachFiles for a request. It answers the request itself, and returns false, when the files
// can't be attached.
func (a *API) attachOrRefuse(c *gin.Context, tc *tableContext, writes []writeInput, rowKeys []string) (undo func(), ok bool) {
	if !slices.ContainsFunc(writes, func(w writeInput) bool { return len(w.files) > 0 }) {
		return func() {}, true
	}
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(fileTransferTimeout))
	details, undo, err := a.attachFiles(c.Request.Context(), tc, writes, rowKeys)
	if err == nil && len(details) > 0 {
		err = validationFailed(details)
	}
	if err != nil {
		respondError(c, err)
		return nil, false
	}
	return undo, true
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
		if err = onlyKeys(body, "body", "fields", "owner"); err == nil {
			var obj map[string]interface{}
			obj, err = objectOf(body["fields"], "fields")
			inputs = []map[string]interface{}{withOwnerOf(body, obj)}
		}
	}
	if err == nil && many {
		for i, in := range inputs {
			if err = onlyKeys(in, fmt.Sprintf("records[%d]", i), "fields", "owner"); err != nil {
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
		w, d := convertFields(tc.fields, fields, index, false)
		writes[i], values[i] = w, w.values
		details = append(details, d...)
	}
	if len(details) == 0 {
		if details, err = a.checkLinkTargets(c, tc, nil, writes); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) == 0 {
		if details, err = a.checkUsers(c.Request.Context(), tc.base, writes); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}
	if err := a.setOwners(c.Request.Context(), tc, inputs, values, many); err != nil {
		respondError(c, err)
		return
	}

	model, err := modelOf(tc.table)
	if err != nil {
		respondError(c, err)
		return
	}
	for _, v := range values {
		signChange(c.Request.Context(), v, true)
	}
	// A record is owned by the app user who creates it, whatever their rule
	if who, ok := callerOf(c.Request.Context()); ok && who.userID != "" {
		userID := who.userID
		if err := a.ensureOwnerColumn(c.Request.Context(), tc.table); err != nil {
			respondError(c, err)
			return
		}
		for _, v := range values {
			v[OwnerColumn] = userID
		}
	}
	undoFiles, ok := a.attachOrRefuse(c, tc, writes, nil)
	if !ok {
		return
	}
	links := make([][]dto.APILinkWrite, len(writes))
	for i, w := range writes {
		links[i] = linkWrites(c.Request.Context(), tc, w)
	}
	rows, err := a.records.CreateRecordsForAPI(c.Request.Context(), a.schema, model, values, links)
	if err != nil {
		undoFiles()
		if linkErr := a.linkError(c.Request.Context(), tc, err); linkErr != nil {
			respondError(c, linkErr)
			return
		}
		respondError(c, writeError(err, func(int) string { return "" }))
		return
	}
	a.respondRecords(c, tc, rows, !many, c.Query("keys") == "id", http.StatusCreated)
}

// ifUpdatedAt is the optional key of an update that holds the updated_at the client read. When the record was
// changed since, nothing is saved, so the client doesn't overwrite what someone else entered.
const ifUpdatedAt = "if_updated_at"

func unchangedSince(body map[string]interface{}, where string) (*time.Time, error) {
	v, given := body[ifUpdatedAt]
	if !given || v == nil {
		return nil, nil
	}
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil, badRequest(where + ifUpdatedAt + " must be the record's updated_at, exactly as you read it.")
	}
	return &t, nil
}

// checkAdds refuses to change a primary key field by an amount: keys are checked as a whole, by their new value
func (a *API) checkAdds(ctx context.Context, tc *tableContext, writes []writeInput) ([]ErrorDetail, error) {
	if !slices.ContainsFunc(writes, func(w writeInput) bool { return len(w.add) > 0 }) {
		return nil, nil
	}
	key, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return nil, err
	}
	var details []ErrorDetail
	for _, w := range writes {
		for _, f := range tc.fields {
			if _, adds := w.add[f.ColumnName]; adds && slices.Contains(key.cols, f.ColumnName) {
				details = append(details, w.detail(f.Name, "", "is part of the primary key; send the number itself"))
			}
		}
	}
	return details, nil
}

// PATCH /records/{id}: {"fields": {...}} changes only the fields sent
func (a *API) updateRecord(c *gin.Context) {
	body, err := readBody(c)
	if err == nil {
		err = onlyKeys(body, "body", "fields", "owner", ifUpdatedAt)
	}
	var fields map[string]interface{}
	if err == nil {
		if _, ownerOnly := body["owner"]; !ownerOnly || body["fields"] != nil {
			fields, err = objectOf(body["fields"], "fields")
		}
	}
	if err != nil {
		respondError(c, err)
		return
	}
	since, err := unchangedSince(body, "")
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
		d, err := a.checkLinkTargets(c, tc, []string{id}, []writeInput{w})
		if err != nil {
			respondError(c, err)
			return
		}
		details = d
	}
	if len(details) == 0 {
		if details, err = a.checkAdds(c.Request.Context(), tc, []writeInput{w}); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) == 0 {
		if details, err = a.checkUsers(c.Request.Context(), tc.base, []writeInput{w}); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}
	if err := a.setOwners(c.Request.Context(), tc, []map[string]interface{}{body}, []map[string]interface{}{w.values}, false); err != nil {
		respondError(c, err)
		return
	}
	if w.changes() {
		signChange(c.Request.Context(), w.values, false)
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
	undoFiles, ok := a.attachOrRefuse(c, tc, []writeInput{w}, []string{id})
	if !ok {
		return
	}
	rows, err := a.records.UpdateRecordsForAPI(c.Request.Context(), a.schema, model, []dto.APIRecordUpdate{{
		RowID: id, Values: w.values, Add: w.add, Links: linkWrites(c.Request.Context(), tc, w), UnchangedSince: since}})
	if err != nil {
		undoFiles()
		var recErr *app_errors.RecordWriteError
		if errors.As(err, &recErr) && errors.Is(recErr.Err, app_errors.ErrRecordNotFound) {
			respondError(c, notFound(fmt.Sprintf("No record %s.", pathRef(c).label())))
			return
		}
		if linkErr := a.linkError(c.Request.Context(), tc, err); linkErr != nil {
			respondError(c, linkErr)
			return
		}
		respondError(c, writeError(err, func(int) string { return pathRef(c).label() }))
		return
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
		if err := onlyKeys(in, where, "id", "key", "fields", "owner", ifUpdatedAt); err != nil {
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
	writes := make([]writeInput, len(inputs))
	values := make([]map[string]interface{}, len(inputs))
	var details []ErrorDetail
	for i, in := range inputs {
		var fields map[string]interface{}
		if _, hasOwner := in["owner"]; !hasOwner || in["fields"] != nil {
			if fields, err = objectOf(in["fields"], fmt.Sprintf("records[%d].fields", i)); err != nil {
				respondError(c, err)
				return
			}
		}
		w, d := convertFields(tc.fields, fields, i, true)
		writes[i], values[i] = w, w.values
		updates[i] = dto.APIRecordUpdate{RowID: ids[i], Values: w.values, Add: w.add}
		if updates[i].UnchangedSince, err = unchangedSince(in, fmt.Sprintf("records[%d].", i)); err != nil {
			respondError(c, err)
			return
		}
		details = append(details, d...)
	}
	if len(details) == 0 {
		if details, err = a.checkLinkTargets(c, tc, ids, writes); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) == 0 {
		if details, err = a.checkAdds(c.Request.Context(), tc, writes); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) == 0 {
		if details, err = a.checkUsers(c.Request.Context(), tc.base, writes); err != nil {
			respondError(c, err)
			return
		}
	}
	if len(details) > 0 {
		respondError(c, validationFailed(details))
		return
	}
	if err := a.setOwners(c.Request.Context(), tc, inputs, values, true); err != nil {
		respondError(c, err)
		return
	}
	for i, v := range values {
		if len(v) > 0 || writes[i].changes() {
			signChange(c.Request.Context(), v, false)
		}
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
	undoFiles, ok := a.attachOrRefuse(c, tc, writes, ids)
	if !ok {
		return
	}
	for i, w := range writes {
		updates[i].Links = linkWrites(c.Request.Context(), tc, w)
	}
	rows, err := a.records.UpdateRecordsForAPI(c.Request.Context(), a.schema, model, updates)
	if err != nil {
		undoFiles()
		if linkErr := a.linkError(c.Request.Context(), tc, err); linkErr != nil {
			respondError(c, linkErr)
			return
		}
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
