// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A table keyed by code + year has no id column: sorting, paging and filtering go through the key columns

func codeYearLinks() linkResolver { return &fakeLinks{matches: 2, key: rowkey.Key{"code", "year"}} }

func TestSortEndsWithTheKeyColumns(t *testing.T) {
	opts, err := parseListOptions(url.Values{"sort": {"-Amount"}}, whereFields(), codeYearLinks())
	require.NoError(t, err)
	sql, _, err := listSQL(`"s"."orders"`, opts)
	require.NoError(t, err)
	assert.Equal(t, `SELECT row_to_json(t)::text, json_build_array(t."amount", t."code", t."year")::text FROM "s"."orders" AS t`+
		` ORDER BY t."amount" DESC NULLS FIRST, t."code" ASC NULLS LAST, t."year" ASC NULLS LAST LIMIT $1`, sql)
	assert.NotContains(t, sql, `"id"`)

	// No sort: the key alone gives a stable order
	opts, err = parseListOptions(url.Values{}, whereFields(), codeYearLinks())
	require.NoError(t, err)
	sql, _, err = listSQL(`"s"."orders"`, opts)
	require.NoError(t, err)
	assert.Contains(t, sql, `ORDER BY t."code" ASC NULLS LAST, t."year" ASC NULLS LAST LIMIT $1`)
}

func TestKeysetOverACompositeKey(t *testing.T) {
	opts, err := parseListOptions(url.Values{"sort": {"-Amount"}}, whereFields(), codeYearLinks())
	require.NoError(t, err)
	after, ok := keysetValues(json.RawMessage(`[120, "C1", 2026]`), opts.sorts)
	require.True(t, ok)
	opts.after = after
	sql, args, err := listSQL(`"s"."orders"`, opts)
	require.NoError(t, err)
	assert.Contains(t, sql, `WHERE ((t."amount" < $1) OR (t."amount" = $1 AND t."code" > $2) OR `+
		`(t."amount" = $1 AND t."code" = $2 AND t."year" > $3)) ORDER BY`)
	assert.Equal(t, []interface{}{"120", "C1", "2026", 51}, args)

	// A key column is never empty, so a cursor without its value is not valid
	_, ok = keysetValues(json.RawMessage(`[120, null, 2026]`), opts.sorts)
	assert.False(t, ok)
}

func TestSortByKeyColumnsInKeyOrderIsComplete(t *testing.T) {
	fields := append(whereFields(),
		&field{ID: "00000000-0000-0000-0000-0000000000a1", Name: "Code", ColumnName: "code", Type: typeText},
		&field{ID: "00000000-0000-0000-0000-0000000000a2", Name: "Year", ColumnName: "year", Type: typeYear})
	// The sort holds the whole key, so what follows it can't change the order and nothing is appended
	opts, err := parseListOptions(url.Values{"sort": {"Year,Code,Name"}}, fields, codeYearLinks())
	require.NoError(t, err)
	require.Len(t, opts.sorts, 2)
	assert.True(t, opts.sorts[1].last)
	assert.True(t, opts.sorts[0].notNull)
	_, _, err = listSQL(`"s"."orders"`, opts)
	require.NoError(t, err)

	// One key column named: the other one is appended as the tie-breaker
	opts, err = parseListOptions(url.Values{"sort": {"-Code"}}, fields, codeYearLinks())
	require.NoError(t, err)
	require.Len(t, opts.sorts, 2)
	assert.Equal(t, `t."year"`, opts.sorts[1].expr)
	assert.True(t, opts.sorts[1].last)
}

func TestIDMeansTheIDColumnOnlyWhenTheTableHasOne(t *testing.T) {
	// A table without an id column: id is not a field to filter or sort by
	for _, q := range []url.Values{
		{"filter[id]": {"rec_12"}},
		{"filter[id][in]": {"rec_1,rec_2"}},
		{"sort": {"id"}},
	} {
		_, err := parseListOptions(q, whereFields(), codeYearLinks())
		require.Error(t, err, "%v", q)
		assert.Contains(t, err.Error(), `id`, "%v", q)
	}

	// A table with a uuid field stored in id but keyed by code: id is a plain column, not a record ID
	withID := append(whereFields(), &field{ID: "00000000-0000-0000-0000-0000000000a3", Name: "Ident", ColumnName: "id", Type: typeUUID})
	opts, err := parseListOptions(url.Values{"filter[id]": {"A1"}, "sort": {"id"}}, withID, codeYearLinks())
	require.NoError(t, err)
	sql, args, err := listSQL(`"s"."orders"`, opts)
	require.NoError(t, err)
	assert.Contains(t, sql, `WHERE (("id")::text = $1) ORDER BY t."id" ASC NULLS LAST, t."code" ASC NULLS LAST, t."year" ASC NULLS LAST`)
	assert.Equal(t, []interface{}{"A1", 51}, args)

	// The default key keeps record IDs
	_, err = parseListOptions(url.Values{"filter[id]": {"rec_12"}}, whereFields(), testLinks)
	require.NoError(t, err)
	_, err = parseListOptions(url.Values{"filter[id]": {"12"}}, whereFields(), testLinks)
	assert.Error(t, err, "a record ID is rec_...")
}

func TestRowKeyAndPublicID(t *testing.T) {
	composite := &recordKey{cols: rowkey.Key{"code", "year"}}
	row := map[string]interface{}{"code": "C1", "year": json.Number("2026"), "other": "x"}
	rk := composite.rowKey(row)
	want, err := composite.cols.Encode([]string{"C1", "2026"})
	require.NoError(t, err)
	assert.Equal(t, want, rk)
	assert.Equal(t, want, composite.publicID(rk), "no rec_ prefix for a key that is not id")
	assert.True(t, strings.HasPrefix(rk, "k1."))

	single := &recordKey{cols: rowkey.Key{"sku"}}
	assert.Equal(t, "A_1", single.rowKey(map[string]interface{}{"sku": "A_1"}))
	assert.Equal(t, "A_1", single.publicID("A_1"))

	idKey := &recordKey{cols: rowkey.Key{"id"}, idKey: true}
	id := "0190f1a2-7b3c-7d4e-8f50-123456789abc"
	assert.Equal(t, id, idKey.rowKey(map[string]interface{}{"id": id}))
	assert.Equal(t, "rec_0190f1a27b3c7d4e8f50123456789abc", idKey.publicID(id))
	assert.Equal(t, "rec_12", (*recordKey)(nil).publicID("12"), "a gone linked table: ids as they were")

	// A row with no key value has no row key (the services may have added row_key)
	assert.Equal(t, "", composite.rowKey(map[string]interface{}{"code": "C1"}))
	assert.Equal(t, "k1.x", composite.rowKey(map[string]interface{}{"code": "C1", "row_key": "k1.x"}))
}

func TestRowKeyFromID(t *testing.T) {
	idKey := &recordKey{cols: rowkey.Key{"id"}, idKey: true}
	rk, ok := idKey.rowKeyFromID("rec_12")
	assert.True(t, ok)
	assert.Equal(t, "12", rk)
	_, ok = idKey.rowKeyFromID("12")
	assert.False(t, ok, "the default key takes record IDs")

	// A key that merely looks like a record ID is a value of another key
	sku := &recordKey{cols: rowkey.Key{"sku"}}
	rk, ok = sku.rowKeyFromID("rec_12")
	assert.True(t, ok)
	assert.Equal(t, "rec_12", rk)

	composite := &recordKey{cols: rowkey.Key{"code", "year"}}
	_, ok = composite.rowKeyFromID("C1")
	assert.False(t, ok)
	encoded, err := composite.cols.Encode([]string{"C1", "2026"})
	require.NoError(t, err)
	rk, ok = composite.rowKeyFromID(encoded)
	assert.True(t, ok)
	assert.Equal(t, encoded, rk)
}

func TestLinkCellsReadThroughTheTargetKey(t *testing.T) {
	id := &recordKey{cols: rowkey.Key{"id"}, idKey: true}
	rk, direct := cellRowKey(id, map[string]interface{}{"id": "0190f1a2-7b3c-7d4e-8f50-123456789abc"})
	assert.True(t, direct)
	assert.Equal(t, "0190f1a2-7b3c-7d4e-8f50-123456789abc", rk, "the id as the cell holds it")
	rk, direct = cellRowKey(id, map[string]interface{}{"id": json.Number("12")})
	assert.True(t, direct)
	assert.Equal(t, "12", rk)
	_, direct = cellRowKey(id, map[string]interface{}{"code": "C1"})
	assert.False(t, direct, "a key object without id is looked up")

	composite := &recordKey{cols: rowkey.Key{"code", "year"}}
	rk, direct = cellRowKey(composite, map[string]interface{}{"code": "C1", "year": json.Number("2026")})
	assert.True(t, direct)
	want, _ := composite.cols.Encode([]string{"C1", "2026"})
	assert.Equal(t, want, rk)
	// An old cell with just the record id, on a table that is not keyed by it: looked up through the key
	_, direct = cellRowKey(composite, map[string]interface{}{"id": json.Number("12")})
	assert.False(t, direct)

	// No linked table: only {"id": ...} can be read, nothing can be looked up
	rk, direct = cellRowKey(nil, map[string]interface{}{"id": json.Number("12")})
	assert.True(t, direct)
	assert.Equal(t, "12", rk)
	rk, direct = cellRowKey(nil, map[string]interface{}{"code": "C1"})
	assert.True(t, direct)
	assert.Equal(t, "", rk)
}

func TestFindRecordNamesAreRowKeys(t *testing.T) {
	// Decoding is driven by the table's key: a composite key refuses a plain value
	composite := &recordKey{cols: rowkey.Key{"code", "year"}, fields: []*field{nil, nil}}
	_, apiErr, err := (&API{}).findRecord(nil, composite, recordRef{ref: "C1"}, "path")
	require.NoError(t, err)
	require.NotNil(t, apiErr)
	assert.Equal(t, CodeBadRequest, apiErr.Code)
	assert.Contains(t, apiErr.Message, "code + year")

	_, apiErr, err = (&API{}).findRecord(nil, composite, recordRef{ref: " "}, "path")
	require.NoError(t, err)
	require.NotNil(t, apiErr)
	assert.Equal(t, CodeNotFound, apiErr.Code)

	// The default key still takes rec_...
	id, apiErr, err := (&API{}).findRecord(nil, &recordKey{cols: rowkey.Key{"id"}, fields: []*field{nil}, idKey: true}, recordRef{ref: "rec_12"}, "path")
	require.NoError(t, err)
	require.Nil(t, apiErr)
	assert.Equal(t, "12", id)
}
