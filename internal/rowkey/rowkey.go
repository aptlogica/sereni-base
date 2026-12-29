// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package rowkey addresses table records by their primary key columns. No code that finds, updates, deletes or
// links a record may assume a column named id: it asks this package for the key predicate instead.
//
// A record is named by its row key, a string:
//   - a table keyed by one column: that column's value as text (for the default id key, the uuid);
//   - a table keyed by several columns: "k1." followed by the base64url of the JSON array of the key values
//     as text, in key order.
//
// Decoding is driven by the table's key columns, so a plain value is never mistaken for an encoded key.
package rowkey

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const compositePrefix = "k1."

// ErrEmptyKey means a table has no primary key columns; every table has at least one.
var ErrEmptyKey = errors.New("table has no primary key")

// ErrInvalid means a row key does not fit the table's key columns.
var ErrInvalid = errors.New("invalid row key")

// Key is a table's primary key columns in key order.
type Key []string

// Valid reports whether the key names at least one column.
func (k Key) Valid() bool { return len(k) > 0 }

// Encode builds the row key of a record from its key values (text, in key order).
func (k Key) Encode(values []string) (string, error) {
	if len(k) == 0 {
		return "", ErrEmptyKey
	}
	if len(values) != len(k) {
		return "", fmt.Errorf("%w: expected %d key values, got %d", ErrInvalid, len(k), len(values))
	}
	if len(k) == 1 {
		return values[0], nil
	}
	b, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return compositePrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// EncodeRow builds the row key of a record read as a map (for example from row_to_json). Values are turned
// into text: strings as they are, json.Number and other scalars with fmt.
func (k Key) EncodeRow(row map[string]interface{}) (string, error) {
	values := make([]string, len(k))
	for i, col := range k {
		v, ok := row[col]
		if !ok || v == nil {
			return "", fmt.Errorf("%w: key column %q is empty", ErrInvalid, col)
		}
		values[i] = text(v)
	}
	return k.Encode(values)
}

// Decode reads a row key into the key values, in key order.
func (k Key) Decode(rowKey string) ([]string, error) {
	if len(k) == 0 {
		return nil, ErrEmptyKey
	}
	rowKey = strings.TrimSpace(rowKey)
	if rowKey == "" {
		return nil, fmt.Errorf("%w: empty", ErrInvalid)
	}
	if len(k) == 1 {
		return []string{rowKey}, nil
	}
	rest, ok := strings.CutPrefix(rowKey, compositePrefix)
	if !ok {
		return nil, fmt.Errorf("%w: this table's key has %d columns", ErrInvalid, len(k))
	}
	raw, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return nil, fmt.Errorf("%w: not a key", ErrInvalid)
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil || len(values) != len(k) {
		return nil, fmt.Errorf("%w: not a key of %d columns", ErrInvalid, len(k))
	}
	return values, nil
}

// Predicate returns the SQL condition that selects the record with the given key values and its arguments.
// alias qualifies the columns ("" for none); argStart is the number of the first placeholder, so a caller
// that already has arguments can continue its numbering.
func (k Key) Predicate(alias string, values []string, argStart int) (string, []interface{}, error) {
	if len(k) == 0 {
		return "", nil, ErrEmptyKey
	}
	if len(values) != len(k) {
		return "", nil, fmt.Errorf("%w: expected %d key values, got %d", ErrInvalid, len(k), len(values))
	}
	conds := make([]string, len(k))
	args := make([]interface{}, len(k))
	for i, col := range k {
		conds[i] = fmt.Sprintf("%s = $%d", qualified(alias, col), argStart+i)
		args[i] = values[i]
	}
	return strings.Join(conds, " AND "), args, nil
}

// PredicateFor is Predicate for a row key.
func (k Key) PredicateFor(alias, rowKey string, argStart int) (string, []interface{}, error) {
	values, err := k.Decode(rowKey)
	if err != nil {
		return "", nil, err
	}
	return k.Predicate(alias, values, argStart)
}

// InPredicate returns the condition that selects any of the records named by rowKeys: col = ANY($n) for a
// single-column key, a row-value IN list for a composite key. Placeholders start at argStart.
func (k Key) InPredicate(alias string, rowKeys []string, argStart int) (string, []interface{}, error) {
	if len(k) == 0 {
		return "", nil, ErrEmptyKey
	}
	if len(rowKeys) == 0 {
		return "FALSE", nil, nil
	}
	decoded := make([][]string, len(rowKeys))
	for i, rk := range rowKeys {
		values, err := k.Decode(rk)
		if err != nil {
			return "", nil, err
		}
		decoded[i] = values
	}
	if len(k) == 1 {
		vals := make([]string, len(decoded))
		for i, d := range decoded {
			vals[i] = d[0]
		}
		return fmt.Sprintf("%s::text = ANY($%d)", qualified(alias, k[0]), argStart), []interface{}{textArray(vals)}, nil
	}
	cols := make([]string, len(k))
	for i, col := range k {
		cols[i] = qualified(alias, col) + "::text"
	}
	tuples := make([]string, len(decoded))
	args := make([]interface{}, 0, len(decoded)*len(k))
	n := argStart
	for i, d := range decoded {
		ph := make([]string, len(d))
		for j, v := range d {
			ph[j] = fmt.Sprintf("$%d", n)
			args = append(args, v)
			n++
		}
		tuples[i] = "(" + strings.Join(ph, ", ") + ")"
	}
	return fmt.Sprintf("(%s) IN (%s)", strings.Join(cols, ", "), strings.Join(tuples, ", ")), args, nil
}

// OrderBy returns the tie-breaking order for stable paging: the key columns in key order.
func (k Key) OrderBy(alias string, desc bool) string {
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	parts := make([]string, len(k))
	for i, col := range k {
		parts[i] = qualified(alias, col) + " " + dir
	}
	return strings.Join(parts, ", ")
}

// Select returns the key columns as a select list, "t"."code", "t"."year".
func (k Key) Select(alias string) string {
	parts := make([]string, len(k))
	for i, col := range k {
		parts[i] = qualified(alias, col)
	}
	return strings.Join(parts, ", ")
}

// JSONExpr returns the SQL expression that builds the key object of a record, jsonb_build_object('code', t."code", ...)
func (k Key) JSONExpr(alias string) string {
	parts := make([]string, 0, len(k)*2)
	for _, col := range k {
		parts = append(parts, quoteLiteral(col), qualified(alias, col))
	}
	return "jsonb_build_object(" + strings.Join(parts, ", ") + ")"
}

func qualified(alias, col string) string {
	if alias == "" {
		return quoteIdent(col)
	}
	return quoteIdent(alias) + "." + quoteIdent(col)
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func text(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// textArray renders values as a Postgres text[] literal, so one placeholder carries them all.
func textArray(values []string) string {
	parts := make([]string, len(values))
	for i, v := range values {
		v = strings.ReplaceAll(v, `\`, `\\`)
		v = strings.ReplaceAll(v, `"`, `\"`)
		parts[i] = `"` + v + `"`
	}
	return "{" + strings.Join(parts, ",") + "}"
}
