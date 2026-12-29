package rowkey_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSingleColumnKeyIsThePlainValue(t *testing.T) {
	k := rowkey.Key{"id"}
	rk, err := k.Encode([]string{"0b1f6a52-0000-4000-8000-000000000001"})
	require.NoError(t, err)
	assert.Equal(t, "0b1f6a52-0000-4000-8000-000000000001", rk)
	values, err := k.Decode(rk)
	require.NoError(t, err)
	assert.Equal(t, []string{rk}, values)
}

func TestCompositeKeyRoundTrip(t *testing.T) {
	k := rowkey.Key{"code", "year"}
	rk, err := k.Encode([]string{"IN", "2025"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(rk, "k1."))
	values, err := k.Decode(rk)
	require.NoError(t, err)
	assert.Equal(t, []string{"IN", "2025"}, values)
}

func TestCompositeKeyRejectsPlainAndWrongShape(t *testing.T) {
	k := rowkey.Key{"code", "year"}
	_, err := k.Decode("IN")
	assert.True(t, errors.Is(err, rowkey.ErrInvalid))
	_, err = k.Decode("k1.!!!")
	assert.True(t, errors.Is(err, rowkey.ErrInvalid))
	one, _ := rowkey.Key{"a"}.Encode([]string{"x"})
	_, err = k.Decode("k1." + one)
	assert.True(t, errors.Is(err, rowkey.ErrInvalid))
}

func TestEmptyKey(t *testing.T) {
	_, err := rowkey.Key{}.Decode("x")
	assert.ErrorIs(t, err, rowkey.ErrEmptyKey)
	_, _, err = rowkey.Key{}.Predicate("t", nil, 1)
	assert.ErrorIs(t, err, rowkey.ErrEmptyKey)
}

func TestEncodeRowReadsKeyColumns(t *testing.T) {
	k := rowkey.Key{"code", "year"}
	rk, err := k.EncodeRow(map[string]interface{}{"code": "IN", "year": float64(2025), "x": 1})
	require.NoError(t, err)
	values, err := k.Decode(rk)
	require.NoError(t, err)
	assert.Equal(t, []string{"IN", "2025"}, values)
	_, err = k.EncodeRow(map[string]interface{}{"code": "IN"})
	assert.ErrorIs(t, err, rowkey.ErrInvalid)
	_, err = k.EncodeRow(map[string]interface{}{"code": "IN", "year": nil})
	assert.ErrorIs(t, err, rowkey.ErrInvalid)
}

func TestPredicate(t *testing.T) {
	k := rowkey.Key{"code", "year"}
	sql, args, err := k.PredicateFor("t", mustEncode(t, k, "IN", "2025"), 3)
	require.NoError(t, err)
	assert.Equal(t, `"t"."code" = $3 AND "t"."year" = $4`, sql)
	assert.Equal(t, []interface{}{"IN", "2025"}, args)
}

func TestPredicateQuotesColumnNames(t *testing.T) {
	k := rowkey.Key{`we"ird`}
	sql, _, err := k.Predicate("", []string{"1"}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"we""ird" = $1`, sql)
}

func TestInPredicate(t *testing.T) {
	single := rowkey.Key{"id"}
	sql, args, err := single.InPredicate("", []string{"a", `b"c`}, 1)
	require.NoError(t, err)
	assert.Equal(t, `"id"::text = ANY($1)`, sql)
	assert.Equal(t, []interface{}{`{"a","b\"c"}`}, args)

	comp := rowkey.Key{"code", "year"}
	sql, args, err = comp.InPredicate("t", []string{mustEncode(t, comp, "IN", "2025"), mustEncode(t, comp, "US", "2024")}, 2)
	require.NoError(t, err)
	assert.Equal(t, `("t"."code"::text, "t"."year"::text) IN (($2, $3), ($4, $5))`, sql)
	assert.Equal(t, []interface{}{"IN", "2025", "US", "2024"}, args)

	sql, args, err = comp.InPredicate("t", nil, 1)
	require.NoError(t, err)
	assert.Equal(t, "FALSE", sql)
	assert.Empty(t, args)

	_, _, err = comp.InPredicate("t", []string{"plain"}, 1)
	assert.ErrorIs(t, err, rowkey.ErrInvalid)
}

func TestOrderSelectAndJSON(t *testing.T) {
	k := rowkey.Key{"code", "year"}
	assert.Equal(t, `"t"."code" DESC, "t"."year" DESC`, k.OrderBy("t", true))
	assert.Equal(t, `"code" ASC, "year" ASC`, k.OrderBy("", false))
	assert.Equal(t, `"t"."code", "t"."year"`, k.Select("t"))
	assert.Equal(t, `jsonb_build_object('code', "t"."code", 'year', "t"."year")`, k.JSONExpr("t"))
}

func mustEncode(t *testing.T, k rowkey.Key, values ...string) string {
	t.Helper()
	rk, err := k.Encode(values)
	require.NoError(t, err)
	return rk
}
