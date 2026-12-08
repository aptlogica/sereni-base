// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
)

const (
	// idColumn is the default primary key column. Only a key of exactly this column names records by record IDs
	// (rec_<id>); no query may take it for granted that a table has such a column.
	idColumn = "id"
	// byKeySegment is the record path that finds a record by its named key fields: records/by-key?key[SKU]=A1
	byKeySegment = "by-key"
)

var keyParamPattern = regexp.MustCompile(`^key\[([^\[\]]+)\]$`)

// recordKey is what finds a table's records: its primary key columns and their fields, and whether that is the
// default key (id)
type recordKey struct {
	tc     *tableContext
	cols   rowkey.Key // the key columns in key order; records are found, changed and linked through them only
	fields []*field   // the field of each key column; nil when a column has none
	idKey  bool       // the key is the one column id: records are named by record IDs (rec_<id>)
}

// recordKeyOf reads the table's primary key, once per request
func (a *API) recordKeyOf(ctx context.Context, tc *tableContext) (*recordKey, error) {
	if tc.key != nil {
		return tc.key, nil
	}
	cols, err := a.primaryKeyColumns(ctx, tc)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("table %s: %w", tc.table.ID, rowkey.ErrEmptyKey)
	}
	k := &recordKey{tc: tc, cols: rowkey.Key(cols), fields: make([]*field, len(cols)),
		idKey: len(cols) == 1 && cols[0] == idColumn}
	for i, col := range cols {
		for _, f := range tc.fields {
			if f.ColumnName == col {
				k.fields[i] = f
				break
			}
		}
	}
	tc.key = k
	return k, nil
}

// rowKey is the row key of a stored row (row_to_json): the internal identity of the record. It is empty when the
// row lacks a key value, which a primary key never does.
func (k *recordKey) rowKey(row map[string]interface{}) string {
	rk, err := k.cols.EncodeRow(row)
	if err != nil {
		if s, ok := row["row_key"].(string); ok {
			return s
		}
		return ""
	}
	return rk
}

// publicID is the record's ID in responses: rec_<id> for the default key, else the row key (the key value of a
// one-column key, k1.… for several columns), which is also what the record path takes
func (k *recordKey) publicID(rowKey string) string {
	if k == nil || k.idKey {
		return EncodeRecordID(rowKey)
	}
	return rowKey
}

// titles are the key fields' names, in key order
func (k *recordKey) titles() []string {
	out := make([]string, len(k.cols))
	for i, col := range k.cols {
		out[i] = col
		if k.fields[i] != nil {
			out[i] = k.fields[i].Name
		}
	}
	return out
}

func (k *recordKey) title() string { return strings.Join(k.titles(), " + ") }

// pathHint tells how to address a record of the table on the record path
func (k *recordKey) pathHint() string {
	titles := k.titles()
	params := make([]string, len(titles))
	for i, t := range titles {
		params[i] = fmt.Sprintf("key[%s]=…", t)
	}
	byKey := "records/" + byKeySegment + "?" + strings.Join(params, "&")
	if len(titles) == 1 {
		return fmt.Sprintf("records/<%s> or %s", titles[0], byKey)
	}
	return byKey
}

// objectHint is the key object for a bulk request: {"SKU": …, "Region": …}
func (k *recordKey) objectHint() string {
	titles := k.titles()
	parts := make([]string, len(titles))
	for i, t := range titles {
		parts[i] = fmt.Sprintf("%q: …", t)
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// keyValues is the record's key for responses, {"SKU": "A1", "Region": "EU"}; nil with the default key
func (k *recordKey) keyValues(row map[string]interface{}, keys map[*field]string) orderedFields {
	if k == nil || k.idKey {
		return nil
	}
	out := make(orderedFields, len(k.cols))
	for i, col := range k.cols {
		name, v := col, row[col]
		if col == idColumn {
			if id, ok := cellID(row[col]); ok {
				v = EncodeRecordID(id)
			}
		}
		if f := k.fields[i]; f != nil {
			name, v = f.Name, apiValue(f, row[col])
			if key, ok := keys[f]; ok {
				name = key
			}
		}
		out[i] = fieldValue{key: name, value: v}
	}
	return out
}

// recordRef is how a request names one record: a record ID or single key value (ref), or the key fields'
// values (key: field name or ID to value)
type recordRef struct {
	ref string
	key map[string]interface{}
}

// label names the record in errors and delete results: the ID or key value sent, or the key object as JSON
func (r recordRef) label() string {
	if r.key == nil {
		return r.ref
	}
	b, _ := json.Marshal(r.key)
	return string(b)
}

// recordFromPath reads the {record} path segment. With the default key that is the record ID (rec_ + the uuid
// without dashes; rec_<n> on older tables) or its bare id; with a key of one other field, that field's value; records/by-key?key[SKU]=A1&key[Region]=EU names
// each key field. A record ID is refused when the key is other fields.
func (a *API) recordFromPath(c *gin.Context, tc *tableContext) (string, error) {
	k, err := a.recordKeyOf(c, tc)
	if err != nil {
		return "", err
	}
	ref := recordRef{ref: c.Param("record")}
	if ref.ref == byKeySegment {
		key, apiErr := keyFromQuery(c.Request.URL.Query(), k)
		if apiErr != nil {
			return "", apiErr
		}
		ref = recordRef{key: key}
	}
	id, apiErr, err := a.findRecord(c, k, ref, "path")
	if err != nil {
		return "", err
	}
	if apiErr != nil {
		return "", apiErr
	}
	return id, nil
}

// pathRef is how the record path named the record, for messages and delete results
func pathRef(c *gin.Context) recordRef {
	if c.Param("record") != byKeySegment {
		return recordRef{ref: c.Param("record")}
	}
	key := map[string]interface{}{}
	for name, values := range c.Request.URL.Query() {
		if m := keyParamPattern.FindStringSubmatch(name); m != nil && len(values) > 0 {
			key[m[1]] = values[0]
		}
	}
	return recordRef{key: key}
}

// keyFromQuery reads the key[Field]=value parameters of records/by-key
func keyFromQuery(query url.Values, k *recordKey) (map[string]interface{}, *Error) {
	key := map[string]interface{}{}
	for name, values := range query {
		m := keyParamPattern.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		if len(values) != 1 {
			return nil, badRequest(fmt.Sprintf("%s is given more than once.", name))
		}
		key[m[1]] = values[0]
	}
	if len(key) == 0 {
		if k.idKey {
			return nil, badRequest("The primary key of this table is the record ID: use records/rec_….")
		}
		return nil, badRequest(fmt.Sprintf("Name the key fields: %s.", k.pathHint()))
	}
	return key, nil
}

// recordRefs finds the records of a bulk request. Records that don't exist give one not_found error naming
// each; the same record twice is a bad request. where names the request part ("records", "ids", "keys").
func (a *API) recordRefs(ctx context.Context, tc *tableContext, refs []recordRef, where string) ([]string, error) {
	k, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(refs))
	seen := map[string]int{}
	var missing []ErrorDetail
	for i, ref := range refs {
		id, apiErr, err := a.findRecord(ctx, k, ref, where)
		if err != nil {
			return nil, err
		}
		if apiErr != nil {
			if apiErr.Code == CodeNotFound {
				index := i
				missing = append(missing, ErrorDetail{Index: &index, ID: ref.label(), Issue: "no record with this ID or key"})
				continue
			}
			return nil, NewError(apiErr.Code, fmt.Sprintf("%s[%d]: %s", where, i, apiErr.Message))
		}
		if j, dup := seen[id]; dup {
			return nil, badRequest(fmt.Sprintf("%s: positions %d and %d are the same record (%s).", where, j, i, ref.label()))
		}
		seen[id] = i
		ids[i] = id
	}
	if len(missing) > 0 {
		return nil, NewError(CodeNotFound, "Some records don't exist. Nothing was changed.", missing...)
	}
	return ids, nil
}

// findRecord finds one record. apiErr is the caller's problem (not found, a record ID where the key is
// needed, a wrong key object); err is a failure. where is "path", or the bulk request part for the hints.
func (a *API) findRecord(ctx context.Context, k *recordKey, ref recordRef, where string) (string, *Error, error) {
	hint := k.pathHint()
	switch where {
	case "records":
		hint = fmt.Sprintf(`"key": %s instead of "id"`, k.objectHint())
	case "ids":
		hint = fmt.Sprintf(`"keys": [%s] instead of "ids"`, k.objectHint())
	}
	if ref.key != nil {
		if k.idKey {
			return "", badRequest("The primary key of this table is the record ID: use a record ID (rec_…), not key fields."), nil
		}
		values, apiErr := keyObjectValues(k, ref.key)
		if apiErr != nil {
			return "", apiErr, nil
		}
		return a.findByValues(ctx, k, values)
	}
	if k.idKey {
		// The default key names records by record IDs; a bare id value is taken too
		if id, ok := DecodeRecordID(ref.ref); ok {
			return id, nil, nil
		}
	}
	if strings.TrimSpace(ref.ref) == "" {
		return "", notFound(fmt.Sprintf("No record with ID %q.", ref.ref)), nil
	}
	// Any other key: the row key, which is the key value for one column and k1.… for several
	values, err := k.cols.Decode(ref.ref)
	if err != nil {
		return "", badRequest(fmt.Sprintf("%q is not a record of this table: its primary key is %s. Use %s.", ref.ref, k.title(), hint)), nil
	}
	return a.findByValues(ctx, k, values)
}

// cellID reads a key cell of a stored row as text
func cellID(v interface{}) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, x != ""
	case json.Number:
		return x.String(), true
	}
	return "", false
}

// keyObjectValues reads a key object, {"SKU": "A1", "Region": "EU"} with field names or IDs, as the key
// columns' values in key order
func keyObjectValues(k *recordKey, key map[string]interface{}) ([]string, *Error) {
	values := make([]string, len(k.cols))
	given := make([]bool, len(k.cols))
	refs := make([]string, 0, len(key))
	for ref := range key {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		pos, name, apiErr := k.keyPosition(ref)
		if apiErr != nil {
			return nil, apiErr
		}
		if given[pos] {
			return nil, badRequest(fmt.Sprintf("%s is given more than once.", name))
		}
		given[pos] = true
		switch v := key[ref].(type) {
		case string:
			// The record ID in a key may be given as rec_<id> or the bare id
			if k.cols[pos] == idColumn {
				if id, ok := DecodeRecordID(v); ok {
					v = fmt.Sprint(id)
				}
			}
			values[pos] = v
		case json.Number:
			values[pos] = v.String()
		case float64, int, int64, bool:
			values[pos] = fmt.Sprint(v)
		case nil:
			return nil, badRequest(fmt.Sprintf("%s can't be empty: it is part of the primary key (%s).", name, k.title()))
		default:
			return nil, badRequest(fmt.Sprintf("%s must be a single value.", name))
		}
	}
	var missing []string
	titles := k.titles()
	for i, ok := range given {
		if !ok {
			missing = append(missing, titles[i])
		}
	}
	switch len(missing) {
	case 0:
		return values, nil
	case 1:
		return nil, badRequest(fmt.Sprintf("The primary key is %s; %s is missing.", k.title(), missing[0]))
	}
	return nil, badRequest(fmt.Sprintf("The primary key is %s; %s are missing.", k.title(), strings.Join(missing, " and ")))
}

// keyPosition finds which key column a key object entry names: a field by name or ID, or "id", the record ID,
// when it is part of the key
func (k *recordKey) keyPosition(ref string) (int, string, *Error) {
	if ref == refID {
		for i, col := range k.cols {
			if col == idColumn {
				return i, refID, nil
			}
		}
		return 0, "", badRequest(fmt.Sprintf("id is not part of the primary key (%s).", k.title()))
	}
	f, err := resolveField(k.tc.fields, ref)
	if err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) {
			return 0, "", badRequest(apiErr.Message)
		}
		return 0, "", badRequest(err.Error())
	}
	for i, kf := range k.fields {
		if kf == f {
			return i, f.Name, nil
		}
	}
	return 0, "", badRequest(fmt.Sprintf("%s is not part of the primary key (%s).", f.Name, k.title()))
}

// findByValues finds the record whose key columns hold values
func (a *API) findByValues(ctx context.Context, k *recordKey, values []string) (string, *Error, error) {
	ids, err := a.rowKeysByValues(ctx, k.tc, k.cols, values)
	if err != nil {
		return "", nil, err
	}
	if len(ids) == 0 {
		titles := k.titles()
		parts := make([]string, len(values))
		for i := range values {
			parts[i] = fmt.Sprintf("%s %q", titles[i], values[i])
		}
		return "", notFound(fmt.Sprintf("No record with %s.", strings.Join(parts, " and "))), nil
	}
	return ids[0], nil, nil
}

// primaryKeyColumns returns the table's primary key columns in key order
func (a *API) primaryKeyColumns(ctx context.Context, tc *tableContext) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT a.attname::text
		FROM pg_index i
		CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, pos)
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE i.indrelid = $1::regclass AND i.indisprimary
		ORDER BY k.pos`, a.recordsTable(tc.table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, err
		}
		cols = append(cols, col)
	}
	return cols, rows.Err()
}

// rowKeysByValues returns the row keys of the records whose key columns hold values. A value the column can't
// hold ("abc" for a number key) matches nothing.
func (a *API) rowKeysByValues(ctx context.Context, tc *tableContext, key rowkey.Key, values []string) ([]string, error) {
	where, args, err := key.Predicate("t", values, 1)
	if err != nil {
		return nil, nil
	}
	rows, err := a.queryRows(ctx, fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE %s LIMIT 2`,
		a.recordsTable(tc.table), where), args...)
	if err != nil {
		if isDataException(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if rk, err := key.EncodeRow(row); err == nil {
			out = append(out, rk)
		}
	}
	return out, nil
}

// isDataException tells whether Postgres refused a value for the column's type (class 22: "abc" for a number)
func isDataException(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code.Class() == "22"
}
