// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	pgsql "github.com/aptlogica/go-postgres-rest/pkg/database/postgres"
	"github.com/aptlogica/go-postgres-rest/pkg/models"
	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/lib/pq"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

// Names that mean the system values in select, sort and filter; a user field with one of these names must
// be referenced by its ID in query parameters
const (
	refID        = "id"
	refCreatedAt = "created_at"
	refUpdatedAt = "updated_at"
)

var systemSortColumns = map[string]string{refID: "id", refCreatedAt: "created_time", refUpdatedAt: "last_modified_time"}

// filterSQL turns filters into SQL. Only its SQL building is used, so it needs no database.
var filterSQL = pgsql.NewPostgresDbServiceInstance(nil)

// filterTerm is one filter[...] parameter or the where tree, as a go-postgres-rest filter group
type filterTerm struct {
	key  string // canonical form, for the cursor hash
	node models.ComplexFilter
}

type sortTerm struct {
	key  string
	col  string // the physical column the term sorts by, when it is a plain column
	expr string
	desc bool
	// notNull: the column is part of the primary key, so it is never empty. last: with this term the sort is
	// unique, so nothing after it can change the order (the key columns are all in the sort by now).
	notNull bool
	last    bool
}

// listOptions are the query parameters of GET /records (and the body of POST /records/query)
type listOptions struct {
	limit    int
	offset   int           // records to skip: only with an old (version 1) cursor
	after    []interface{} // the last record's sort values (version 2 cursor): the page starts after it
	fields   []*field      // fields to return; all fields when select is not given or empty
	filters  []filterTerm
	sorts    []sortTerm
	keysByID bool
	count    bool   // count=true: also count every record the filter matches (meta.total)
	hash     string // filter and sort, so a cursor can't be reused with different ones
}

// linkResolver answers what link filters need from linked tables. A link cell holds the linked records' key
// objects as JSON arrays: [{"id": "<uuid>"}] with the default key, the key columns' object with any other key.
type linkResolver interface {
	// rowKey returns the primary key columns of the table the request addresses: filters, sorts and the
	// tie-breaker of the sort go through them, never through a column named id
	rowKey() (rowkey.Key, error)
	// keys returns the arrays a link cell holds when it links to the record ref names (a record ID for the
	// default key, else the key value or row key); ok is false when the linked table no longer exists, and the
	// error is errBadRecordRef when ref can't name a record of the linked table
	keys(f *field, ref string) (arrays []string, ok bool, err error)
	// target returns the fields of the link field's linked table; ok is false when it no longer exists
	target(link *field) (fields []*field, ok bool, err error)
	// allowRead returns an error when the caller may not read the link field's linked table
	allowRead(link *field) error
	// matching returns the arrays of the linked records where cond (built on the linked table's fields) holds,
	// for at most limit+1 records, and how many records it found
	matching(link *field, cond filterTerm, limit int) (arrays []string, found int, err error)
}

// maxLinkedMatches is how many linked records a condition on a linked field may match (Customer.Country)
const maxLinkedMatches = 1000

// emptyParam tells whether every value of a parameter is empty: "", "{}" or "null"
func emptyParam(values []string) bool {
	for _, v := range values {
		switch strings.TrimSpace(v) {
		case "", "{}", "null":
		default:
			return false
		}
	}
	return true
}

var filterParamPattern = regexp.MustCompile(`^filter\[([^\[\]]+)\](?:\[([a-z_]+)\])?$`)

// parseListOptions reads the list query parameters. Problems are bad_request errors.
func parseListOptions(query url.Values, fields []*field, links linkResolver) (*listOptions, error) {
	opts := &listOptions{limit: defaultLimit, fields: fields}

	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			return nil, badRequest(fmt.Sprintf("limit must be a whole number from 1 to %d.", maxLimit))
		}
		opts.limit = n
	}

	switch query.Get("keys") {
	case "", "name":
	case "id":
		opts.keysByID = true
	default:
		return nil, badRequest("keys must be id or name.")
	}

	switch query.Get("count") {
	case "", "false":
	case "true":
		opts.count = true
	default:
		return nil, badRequest("count must be true or false.")
	}

	// An empty select (select= or "select": []) returns all fields, as when select is not given
	if refs := splitList(strings.Join(query["select"], ",")); len(refs) > 0 {
		selected := []*field{}
		seen := map[*field]bool{}
		for _, ref := range refs {
			if ref == refID || ref == refCreatedAt || ref == refUpdatedAt {
				continue // always returned
			}
			f, err := resolveField(fields, ref)
			if err != nil {
				return nil, asBadRequest(err, "select")
			}
			if !seen[f] {
				seen[f] = true
				selected = append(selected, f)
			}
		}
		opts.fields = selected
	}

	filters, err := parseFilters(query, fields, links)
	if err != nil {
		return nil, err
	}
	opts.filters = filters

	var terms []sortTerm
	if raw := query.Get("sort"); raw != "" {
		refs := splitList(raw)
		if len(refs) > maxSortTerms {
			return nil, badRequest(fmt.Sprintf("sort: at most %d fields.", maxSortTerms))
		}
		seen := map[string]bool{}
		for _, ref := range refs {
			desc := strings.HasPrefix(ref, "-")
			ref = strings.TrimPrefix(ref, "-")
			term, err := buildSort(fields, ref, desc, links)
			if err != nil {
				return nil, err
			}
			if seen[term.key] {
				return nil, badRequest(fmt.Sprintf("sort: %q is listed twice.", ref))
			}
			seen[term.key] = true
			terms = append(terms, term)
		}
	}
	// The primary key is read once the query is known to be valid
	key, err := keyOf(links)
	if err != nil {
		return nil, err
	}
	covered := map[string]bool{} // key columns the sort holds so far
	complete := false            // the sort holds every key column, so it is unique
	for _, term := range terms {
		// Once the sort holds every key column it is unique, so terms after it can't change the order; they are
		// checked but left out of the query and the cursor
		if complete {
			break
		}
		if term.col != "" && slices.Contains(key, term.col) {
			term.notNull = true
			covered[term.col] = true
			if complete = len(covered) == len(key); complete {
				term.last = true
			}
		}
		opts.sorts = append(opts.sorts, term)
	}
	// The key columns are always the last tie-breakers, so pages never overlap or skip records
	if !complete {
		for _, col := range key {
			if !covered[col] {
				opts.sorts = append(opts.sorts, sortTerm{key: tieKey(col), col: col, expr: "t." + pq.QuoteIdentifier(col), notNull: true})
			}
		}
		if len(key) > 0 {
			opts.sorts[len(opts.sorts)-1].last = true
		}
	}

	opts.hash = optionsHash(opts)
	if raw := query.Get("cursor"); raw != "" {
		offset, after, err := decodeCursor(raw, opts.hash, opts.sorts)
		if err != nil {
			return nil, err
		}
		opts.offset, opts.after = offset, after
	}
	return opts, nil
}

// parseFilters reads filter[...], where and search, which are combined using AND. The list and aggregate
// endpoints share it, so a filter selects the same records in both.
func parseFilters(query url.Values, fields []*field, links linkResolver) ([]filterTerm, error) {
	var filters []filterTerm

	// filter[...], in a fixed order so the cursor hash doesn't depend on parameter order
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !strings.HasPrefix(k, "filter") {
			continue
		}
		// A bare filter= or filter={} filters nothing
		if k == "filter" && emptyParam(query[k]) {
			continue
		}
		m := filterParamPattern.FindStringSubmatch(k)
		if m == nil {
			return nil, badRequest(fmt.Sprintf("%q is not a valid filter. Use filter[Field]=value or filter[Field][operator]=value.", k))
		}
		op := m[2]
		if op == "" {
			op = "eq"
		}
		for _, value := range query[k] {
			if len(filters) >= maxConditions {
				return nil, tooManyConditions()
			}
			term, err := buildFilter(fields, m[1], op, value, links)
			if err != nil {
				return nil, err
			}
			filters = append(filters, term)
		}
	}

	// The where tree; combined with the filter[...] parameters using AND
	// Left out, empty, null, {} or a group without conditions: no filter
	if term, ok, err := parseWhereParam(query.Get("where"), fields, links, len(filters)); err != nil {
		return nil, err
	} else if ok {
		filters = append(filters, term)
	}

	// Search across the text fields; combined with the filters using AND, and part of the cursor hash
	if term, ok, err := buildSearch(fields, query.Get("search")); err != nil {
		return nil, err
	} else if ok {
		filters = append(filters, term)
	}
	return filters, nil
}

// tieKey names the tie-breaker on a key column in the cursor hash: id for the default key
func tieKey(col string) string {
	if col == idColumn {
		return refID
	}
	return "k:" + col
}

// hasIDColumn tells whether "id" in select, sort and filter names a column of the table: the table's key holds
// the column id, or it has a field stored in it. A table without such a column has no id to sort or filter by.
func hasIDColumn(key rowkey.Key, fields []*field) bool {
	if slices.Contains(key, idColumn) {
		return true
	}
	for _, f := range fields {
		if f.ColumnName == idColumn {
			return true
		}
	}
	return false
}

// keyOf is the primary key behind a link resolver; none for a nil resolver
func keyOf(links linkResolver) (rowkey.Key, error) {
	if links == nil {
		return nil, nil
	}
	return links.rowKey()
}

// asBadRequest turns a field lookup error in a query parameter into bad_request, keeping ambiguous_name
func asBadRequest(err error, param string) error {
	if apiErr, ok := err.(*Error); ok && apiErr.Code == CodeNotFound {
		return badRequest(fmt.Sprintf("%s: %s", param, apiErr.Message))
	}
	return err
}

// ---- Sort ----

var unsortableTypes = map[string]bool{typeMultiSelect: true, typeLinks: true, typeLookup: true, typeFormula: true, typeAttachment: true, typeJSON: true}

func buildSort(fields []*field, ref string, desc bool, links linkResolver) (sortTerm, error) {
	hasID := false
	if ref == refID {
		key, err := keyOf(links)
		if err != nil {
			return sortTerm{}, err
		}
		hasID = hasIDColumn(key, fields)
	}
	if col, ok := systemSortColumns[ref]; ok && (ref != refID || hasID) {
		return sortTerm{key: ref, col: col, expr: "t." + pq.QuoteIdentifier(col), desc: desc}, nil
	}
	f, err := resolveField(fields, ref)
	if err != nil {
		return sortTerm{}, asBadRequest(err, "sort")
	}
	if unsortable(f) {
		if f.Type == typeLookup {
			return sortTerm{}, badRequest(fmt.Sprintf("sort: %q is a lookup field. It can be filtered on, but not sorted by: a record can have several linked records.", f.Name))
		}
		if computedTypes[f.Type] {
			return sortTerm{}, badRequest("sort: " + computedFieldMessage(f))
		}
		return sortTerm{}, badRequest(fmt.Sprintf("sort: records can't be sorted by %q (%s field).", f.Name, f.APIType()))
	}
	return sortTerm{key: f.ID, col: f.ColumnName, expr: columnExpr(f), desc: desc}, nil
}

// unsortable tells whether records can't be sorted by the field: lists (multi-select, links, multi-user),
// calculated values and JSON
func unsortable(f *field) bool {
	return unsortableTypes[f.Type] || f.Type == typeUser && f.Multiple
}

// columnExpr is the SQL value of a field for sorting. Duration is stored as text minutes, so it is sorted as a
// number.
func columnExpr(f *field) string { return columnExprAs(f, "t") }

// columnExprAs is columnExpr for the table with this alias
func columnExprAs(f *field, alias string) string {
	col := alias + "." + pq.QuoteIdentifier(f.ColumnName)
	if f.Type == typeDuration {
		return fmt.Sprintf(`(CASE WHEN %[1]s ~ '^\s*-?[0-9]+(\.[0-9]+)?\s*$' THEN %[1]s::numeric END)`, col)
	}
	return col
}

// ---- Filter ----

// Every filter is a go-postgres-rest filter group; the library writes the SQL. Field types whose values need
// more than one comparison (empty text, unchecked checkboxes, empty lists) are small any-of groups.

// computedTypes are worked out when a record is read, so there is no stored value to filter or sort by.
// Formula fields aren't in the API yet (see newField); the entry is kept for when the server calculates them.
var computedTypes = map[string]bool{typeFormula: true, typeLookup: true}

var textTypes = map[string]bool{
	typeText: true, typeLongText: true, typeEmail: true, typeURL: true, typePhone: true, typeSelect: true,
	typeUUID: true, typeUser: true, typeTime: true, typeCreatedBy: true, typeLastModifiedBy: true,
}

var numberTypes = map[string]bool{
	typeNumber: true, typeDecimal: true, typeCurrency: true, typePercent: true, typeRating: true, typeYear: true, typeDuration: true,
}

var timeTypes = map[string]bool{typeDateTime: true, typeCreatedTime: true, typeLastModifiedTime: true}

func computedFieldMessage(f *field) string {
	return fmt.Sprintf("%q is a %s field. Its value is calculated when read, so it can't be used to filter or sort.",
		f.Name, f.APIType())
}

// leaf is a group holding one condition
func leaf(col, op string, value interface{}, cast string) models.ComplexFilter {
	return models.ComplexFilter{Filters: []models.QueryFilter{{Column: col, Operator: op, Value: value, Cast: cast}}}
}

// anyOf matches when at least one of the groups matches
func anyOf(nodes ...models.ComplexFilter) models.ComplexFilter {
	return models.ComplexFilter{Logic: "OR", Groups: nodes}
}

// negate matches when the group doesn't; a group that is NULL (an empty value) counts as not matching
func negate(node models.ComplexFilter) models.ComplexFilter {
	return models.ComplexFilter{Logic: "AND", Groups: []models.ComplexFilter{node}, Not: true}
}

// filterCondition is one condition, from a filter[...] parameter or from the where tree
type filterCondition struct {
	label   string // where a problem is reported: filter[Price][gt] or where.conditions[0]
	ref     string
	op      string
	value   string
	list    []string // the values of in, when given as a list
	hasList bool
}

// buildFilter builds the condition of one filter[...] parameter
func buildFilter(fields []*field, ref, op, value string, links linkResolver) (filterTerm, error) {
	return buildCondition(fields, filterCondition{label: fmt.Sprintf("filter[%s][%s]", ref, op), ref: ref, op: op, value: value}, links)
}

// buildCondition builds one condition. Every column, operator and value is checked here, so the library only
// ever gets conditions it can write.
func buildCondition(fields []*field, c filterCondition, links linkResolver) (filterTerm, error) {
	ref, op, value := c.ref, c.op, c.value
	listKey := ""
	if c.hasList {
		listKey = "[" + strings.Join(c.list, "\x1f") + "]"
	}
	key := fmt.Sprintf("%s:%s:%s%s", ref, op, value, listKey)
	bad := func(msg string) (filterTerm, error) {
		return filterTerm{}, badRequest(fmt.Sprintf("%s: %s", c.label, msg))
	}
	if c.hasList && op != "in" {
		return bad("a list of values works only with the in operator.")
	}
	if op == "is_null" && value != "true" && value != "false" {
		return bad("is_null takes true or false.")
	}
	values := func() []string {
		if c.hasList {
			return c.list
		}
		return splitList(value)
	}

	// System values; id only when the table has an id column
	var tableKey rowkey.Key
	hasID := false
	if ref == refID {
		var err error
		if tableKey, err = keyOf(links); err != nil {
			return filterTerm{}, err
		}
		hasID = hasIDColumn(tableKey, fields)
	}
	if col, ok := systemSortColumns[ref]; ok && (ref != refID || hasID) {
		if !slices.Contains(scalarOperators, op) {
			return bad(fmt.Sprintf("%s takes %s.", ref, strings.Join(scalarOperators, ", ")))
		}
		// id is a record ID (rec_…) only with the default key; with another key it is a plain column
		recordIDs := ref == refID && slices.Equal(tableKey, rowkey.Key{idColumn})
		cast := ""
		parse := func(s string) (interface{}, bool) {
			if ref == refID {
				if !recordIDs {
					return s, true
				}
				id, ok := DecodeRecordID(s)
				return id, ok
			}
			t, err := time.Parse(time.RFC3339Nano, s)
			return t.UTC(), err == nil
		}
		if ref == refID && !recordIDs {
			cast = pgsql.CastText
		}
		maxIn := maxInValues
		if ref == refID {
			maxIn = maxInIDs // fetching records by a list of IDs, up to one full page
		}
		hint := systemHint(ref)
		if ref == refID && !recordIDs {
			hint = ""
		}
		return scalarFilter(key, pq.QuoteIdentifier(col), cast, op, value, values, maxIn, parse, hint, bad)
	}

	f, err := resolveField(fields, ref)
	if err != nil {
		// Customer.Country: a field of the linked records
		if link, rest, splitErr := splitExpandPath(fields, ref); splitErr == nil && rest != "" && link.Type == typeLinks {
			if links != nil {
				if err := links.allowRead(link); err != nil {
					return filterTerm{}, err
				}
			}
			return linkedCondition(link, rest, c, links)
		}
		return filterTerm{}, fieldLookupError(err, c.label, fields, ref)
	}
	if f.Type == typeLookup {
		// A lookup is the looked-up field of the linked records, as Customer.Country is
		link := fieldByID(fields, f.LookupLinkColumnID)
		if link == nil || link.Type != typeLinks {
			return bad(fmt.Sprintf("the link field of the lookup %q no longer exists.", f.Name))
		}
		return linkedCondition(link, f.LookupTargetColumnID, c, links)
	}
	key = fmt.Sprintf("%s:%s:%s%s", f.ID, op, value, listKey)
	ops := filterOperators(f)
	if len(ops) == 0 {
		if computedTypes[f.Type] {
			return bad(computedFieldMessage(f))
		}
		return bad(fmt.Sprintf("%q is a %s field and can't be used to filter.", f.Name, f.APIType()))
	}
	if !slices.Contains(ops, op) {
		return bad(fmt.Sprintf("%q is a %s field. You can use: %s.", f.Name, f.APIType(), strings.Join(ops, ", ")))
	}
	col := pq.QuoteIdentifier(f.ColumnName)
	if pgsql.ValidateColumnName(col) != nil {
		return bad(fmt.Sprintf("%q can't be used to filter: its column name isn't supported.", f.Name))
	}

	switch {
	case f.Type == typeMultiSelect:
		if op == "contains" {
			return filterTerm{key: key, node: leaf(col, "any", value, "")}, nil
		}
		return nullTerm(key, value, anyOf(leaf(col, "is_null", nil, ""), leaf(col, "eq", "{}", ""))), nil

	case f.Type == typeLinks:
		if op == "is_null" {
			return nullTerm(key, value, anyOf(leaf(col, "is_null", nil, ""), leaf(col, "eq", "[]", ""))), nil
		}
		// Link cells hold the linked records' primary key objects
		arrays, ok, err := links.keys(f, strings.TrimSpace(value))
		if errors.Is(err, errBadRecordRef) {
			return bad("the value must be the ID of a record in the linked table, like rec_0190f1a2b3c47d4e8f50123456789a12 (or its key value when the table's primary key is other fields).")
		}
		if err != nil {
			return filterTerm{}, err
		}
		if !ok {
			return bad("the linked table of this field no longer exists.")
		}
		nodes := make([]models.ComplexFilter, len(arrays))
		for i, a := range arrays {
			nodes[i] = leaf(col, "jsonb_contains", a, "")
		}
		return filterTerm{key: key, node: anyOf(nodes...)}, nil

	case f.Type == typeCheckbox:
		if op == "is_null" {
			return nullTerm(key, value, leaf(col, "is_null", nil, "")), nil
		}
		b, err := strconv.ParseBool(value)
		if err != nil {
			return bad("the value must be true or false.")
		}
		if op == "eq" && !b || op == "neq" && b {
			// Unchecked includes never set
			return filterTerm{key: key, node: anyOf(leaf(col, "eq", false, ""), leaf(col, "is_null", nil, ""))}, nil
		}
		return filterTerm{key: key, node: leaf(col, "eq", true, "")}, nil

	case f.Type == typeUser && f.Multiple:
		// Stored as one text of user IDs, "u1,u2" (or "u1, u2"): contains matches one whole ID, so u1 doesn't match u12
		if op == "is_null" {
			return nullTerm(key, value, anyOf(leaf(col, "is_null", nil, ""), leaf(col, "eq", "", pgsql.CastText))), nil
		}
		id := strings.TrimSpace(value)
		if id == "" || strings.Contains(id, ",") {
			return bad("the value must be one user ID.")
		}
		var nodes []models.ComplexFilter
		for _, form := range storedForms([]string{id}) {
			esc := likeEscaper.Replace(form)
			nodes = append(nodes, leaf(col, "eq", form, pgsql.CastText))
			for _, pattern := range []string{esc + ",%", "%," + esc, "%, " + esc, "%," + esc + ",%", "%, " + esc + ",%"} {
				nodes = append(nodes, leaf(col, "ilike", pattern, pgsql.CastText))
			}
		}
		return filterTerm{key: key, node: anyOf(nodes...)}, nil

	case f.Type == typeUser && (op == "eq" || op == "neq"):
		// An app user is stored with a mark in front of their ID; the filter takes the ID as records show it
		if op == "eq" {
			return filterTerm{key: key, node: userEquals(col, value)}, nil
		}
		var nodes []models.ComplexFilter
		for _, form := range storedForms([]string{value}) {
			nodes = append(nodes, leaf(col, "neq", form, ""))
		}
		return filterTerm{key: key, node: models.ComplexFilter{Logic: "AND", Groups: nodes}}, nil

	case f.Type == typeUser && op == "in":
		return scalarFilter(key, col, "", op, value, func() []string { return storedForms(values()) }, 2*maxInValues,
			func(s string) (interface{}, bool) { return s, true }, "", bad)

	case textTypes[f.Type]:
		if op == "contains" {
			pattern := "%" + likeEscaper.Replace(value) + "%"
			return filterTerm{key: key, node: leaf(col, "ilike", pattern, pgsql.CastText)}, nil
		}
		if op == "is_null" {
			return nullTerm(key, value, anyOf(leaf(col, "is_null", nil, ""), leaf(col, "eq", "", pgsql.CastText))), nil
		}
		cast := ""
		if f.Type == typeUUID {
			cast = pgsql.CastText
		}
		return scalarFilter(key, col, cast, op, value, values, maxInValues, func(s string) (interface{}, bool) { return s, true }, "", bad)

	case numberTypes[f.Type]:
		cast := ""
		if f.Type == typeDuration || integerTypes[f.Type] && !allIntegers(op, value, values) {
			// Duration is stored as text minutes. A whole-number column compared with 1.5 or a number past its
			// range would be refused by Postgres; as numbers, the comparison is exact.
			cast = pgsql.CastSafeNumeric
		}
		// The value goes to Postgres as the text sent, so long decimals compare exactly (no float64 rounding)
		return scalarFilter(key, col, cast, op, value, values, maxInValues, func(s string) (interface{}, bool) {
			s = strings.TrimSpace(s)
			return s, numberPattern.MatchString(s)
		}, hintNumber, bad)

	case f.Type == typeDate:
		return scalarFilter(key, col, "", op, value, values, maxInValues, func(s string) (interface{}, bool) {
			_, err := time.Parse("2006-01-02", s)
			return s, err == nil
		}, hintDate, bad)

	case timeTypes[f.Type]:
		return scalarFilter(key, col, "", op, value, values, maxInValues, func(s string) (interface{}, bool) {
			t, err := time.Parse(time.RFC3339Nano, s)
			return t.UTC(), err == nil
		}, hintDateTime, bad)
	}
	return bad(fmt.Sprintf("%q is a %s field and can't be used to filter.", f.Name, f.APIType()))
}

// numberPattern is a number as Postgres reads it: no Inf, NaN or hex, which Go would accept
var numberPattern = regexp.MustCompile(`^[-+]?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?$`)

// integerTypes are stored as INTEGER
var integerTypes = map[string]bool{typeNumber: true, typeRating: true, typeYear: true}

var integerPattern = regexp.MustCompile(`^[-+]?\d{1,9}$`)

// allIntegers tells whether every value of the condition fits an INTEGER column as it is
func allIntegers(op, value string, values func() []string) bool {
	if op == "is_null" {
		return true
	}
	list := []string{value}
	if op == "in" {
		list = values()
	}
	for _, v := range list {
		if !integerPattern.MatchString(strings.TrimSpace(v)) {
			return false
		}
	}
	return true
}

// linkedCondition is a condition on a field of the linked records (Customer.Country = India, or a lookup):
// the records linked to at least one linked record where it holds. The linked records are found first, then
// matched like link contains. Negated (none, neq), it also matches records with no linked record.
func linkedCondition(link *field, targetRef string, c filterCondition, links linkResolver) (filterTerm, error) {
	bad := func(msg string) (filterTerm, error) {
		return filterTerm{}, badRequest(fmt.Sprintf("%s: %s", c.label, msg))
	}
	if links == nil {
		return bad(fmt.Sprintf("fields of the linked records of %q can't be used here.", link.Name))
	}
	targetFields, ok, err := links.target(link)
	if err != nil {
		return filterTerm{}, err
	}
	if !ok {
		return bad(fmt.Sprintf("the linked table of %q no longer exists.", link.Name))
	}
	// A lookup gives the looked-up field's ID; Customer.Country gives a name or fld_ ID
	tf := fieldByID(targetFields, targetRef)
	if tf == nil {
		if tf, err = resolveField(targetFields, targetRef); err != nil {
			return filterTerm{}, fieldLookupError(err, c.label+" (in the linked records of "+strconv.Quote(link.Name)+")", targetFields, targetRef)
		}
	}
	if tf.Type == typeLinks || tf.Type == typeLookup {
		return bad(fmt.Sprintf("filters follow one link: %q in the linked records of %q is a %s field.", tf.Name, link.Name, tf.APIType()))
	}
	inner := c
	inner.ref = tf.PublicID()
	cond, err := buildCondition(targetFields, inner, nil)
	if err != nil {
		return filterTerm{}, err
	}
	arrays, found, err := links.matching(link, cond, maxLinkedMatches)
	if err != nil {
		return filterTerm{}, err
	}
	if found > maxLinkedMatches {
		return bad(fmt.Sprintf("this condition matches more than %d records in the linked table of %q. Narrow it, or filter that table directly.",
			maxLinkedMatches, link.Name))
	}
	key := link.ID + ">" + cond.key
	if len(arrays) == 0 {
		// No linked record matches, so no record does: a key column is never empty
		rk, err := keyOf(links)
		if err != nil {
			return filterTerm{}, err
		}
		if len(rk) == 0 {
			return filterTerm{}, rowkey.ErrEmptyKey
		}
		return filterTerm{key: key, node: leaf(pq.QuoteIdentifier(rk[0]), "is_null", nil, "")}, nil
	}
	col := pq.QuoteIdentifier(link.ColumnName)
	nodes := make([]models.ComplexFilter, len(arrays))
	for i, a := range arrays {
		nodes[i] = leaf(col, "jsonb_contains", a, "")
	}
	return filterTerm{key: key, node: anyOf(nodes...)}, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// nullTerm is isNull for is_null=true and its opposite for is_null=false
func nullTerm(key, value string, isNull models.ComplexFilter) filterTerm {
	if value == "true" {
		return filterTerm{key: key, node: isNull}
	}
	return filterTerm{key: key, node: negate(isNull)}
}

// What a filter value must look like, added to the error when it doesn't
const (
	hintNumber   = " Use a number, like 12.5."
	hintDate     = " Use a date as YYYY-MM-DD, like 2026-11-01."
	hintDateTime = " Use a date-time with a time zone (RFC 3339), like 2026-11-01T00:00:00Z or 2026-11-01T09:30:00+05:30."
	hintRecordID = " Use a record ID like rec_0190f1a2b3c47d4e8f50123456789a12."
)

// systemHint is the value hint of id, created_at or updated_at
func systemHint(ref string) string {
	if ref == refID {
		return hintRecordID
	}
	return hintDateTime
}

// scalarFilter handles eq, neq, gt, gte, lt, lte, in and is_null on a single value column. hint says what a value
// must look like, for errors.
func scalarFilter(key, col, cast, op, value string, values func() []string, maxIn int, parse func(string) (interface{}, bool),
	hint string, bad func(string) (filterTerm, error)) (filterTerm, error) {
	if op == "is_null" {
		return nullTerm(key, value, leaf(col, "is_null", nil, cast)), nil
	}
	if op == "in" {
		parts := values()
		if len(parts) == 0 {
			return bad("in takes a list of values (comma-separated in filter[...]).")
		}
		if len(parts) > maxIn {
			return bad(fmt.Sprintf("in takes at most %d values.", maxIn))
		}
		parsed := make([]interface{}, len(parts))
		for i, p := range parts {
			v, ok := parse(p)
			if !ok {
				return bad(fmt.Sprintf("%q is not a valid value for this field.%s", p, hint))
			}
			parsed[i] = v
		}
		return filterTerm{key: key, node: leaf(col, "in", parsed, cast)}, nil
	}
	if !slices.Contains([]string{"eq", "neq", "gt", "gte", "lt", "lte"}, op) {
		return bad(fmt.Sprintf("unknown operator. Use %s.", strings.Join(scalarOperators, ", ")))
	}
	v, ok := parse(value)
	if !ok {
		return bad(fmt.Sprintf("%q is not a valid value for this field.%s", value, hint))
	}
	return filterTerm{key: key, node: leaf(col, op, v, cast)}, nil
}

// fieldLookupError reports a field that doesn't exist as bad_request, suggesting the closest field name
func fieldLookupError(err error, label string, fields []*field, ref string) error {
	apiErr, ok := err.(*Error)
	if !ok || apiErr.Code != CodeNotFound {
		return err
	}
	msg := fmt.Sprintf("%s: %s", label, apiErr.Message)
	if _, isFormula := hiddenFormula(fields, ref); isFormula {
		return badRequest(msg) // it exists; a similar name would be the wrong hint
	}
	if name := closestFieldName(fields, ref); name != "" {
		msg += fmt.Sprintf(" Did you mean %q?", name)
	}
	return badRequest(msg)
}

// closestFieldName returns the field name nearest to ref (case-insensitive, at most 2 edits), or ""
func closestFieldName(fields []*field, ref string) string {
	want := strings.ToLower(ref)
	best, bestDist := "", 3
	for _, f := range fields {
		d := editDistance(want, strings.ToLower(f.Name))
		if d < bestDist && d < len([]rune(want)) {
			best, bestDist = f.Name, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// ---- SQL ----

// errFilterSQL means a checked filter still produced no SQL; it should never happen
var errFilterSQL = errors.New("platform: a filter condition produced no SQL")

// checkFilter makes sure the library writes every condition of the group, so none can be dropped silently
func checkFilter(node models.ComplexFilter) error {
	if len(node.Filters) == 0 && len(node.Groups) == 0 {
		return errFilterSQL
	}
	for _, f := range node.Filters {
		if sql, _, _ := filterSQL.BuildFilterCondition(f, 1); sql == "" {
			return errFilterSQL
		}
	}
	for _, g := range node.Groups {
		if err := checkFilter(g); err != nil {
			return err
		}
	}
	return nil
}

// whereClause is " WHERE …" for the filters (all of them must match), with its arguments numbered from next,
// and the next free argument number. It is "" when there are no filters.
func whereClause(filters []filterTerm, next int) (string, []interface{}, int, error) {
	if len(filters) == 0 {
		return "", nil, next, nil
	}
	all := models.ComplexFilter{Logic: "AND", Groups: make([]models.ComplexFilter, len(filters))}
	for i, f := range filters {
		all.Groups[i] = f.node
	}
	if err := checkFilter(all); err != nil {
		return "", nil, 0, err
	}
	where, args, n := filterSQL.BuildComplexFilter(all, next)
	if where == "" {
		return "", nil, 0, errFilterSQL
	}
	return " WHERE " + where, args, n, nil
}

// listSQL builds the page query: limit+1 rows, so the caller knows whether there is another page. Each row
// comes with its sort values (a JSON array, in sort order), so the last one can become the next cursor.
func listSQL(table string, opts *listOptions) (string, []interface{}, error) {
	var b strings.Builder
	cols := make([]string, len(opts.sorts))
	order := make([]string, len(opts.sorts))
	for i, s := range opts.sorts {
		cols[i] = s.expr
		// Postgres puts empty values last when ascending and first when descending; written out, so the
		// order and the keyset condition visibly agree
		order[i] = s.expr + " ASC NULLS LAST"
		if s.desc {
			order[i] = s.expr + " DESC NULLS FIRST"
		}
	}
	fmt.Fprintf(&b, "SELECT row_to_json(t)::text, json_build_array(%s)::text FROM %s AS t", strings.Join(cols, ", "), table)
	where, args, next, err := whereClause(opts.filters, 1)
	if err != nil {
		return "", nil, err
	}
	if opts.after != nil {
		after, afterArgs, n := keysetClause(opts.sorts, opts.after, next)
		if where == "" {
			where = " WHERE " + after
		} else {
			where = " WHERE (" + strings.TrimPrefix(where, " WHERE ") + ") AND " + after
		}
		args, next = append(args, afterArgs...), n
	}
	b.WriteString(where)
	b.WriteString(" ORDER BY " + strings.Join(order, ", "))
	fmt.Fprintf(&b, " LIMIT $%d", next)
	args = append(args, opts.limit+1)
	if opts.offset > 0 {
		fmt.Fprintf(&b, " OFFSET $%d", next+1)
		args = append(args, opts.offset)
	}
	return b.String(), args, nil
}

// countSQL counts the records the filters match, for meta.total: every page of the list, not only this one
func countSQL(table string, filters []filterTerm) (string, []interface{}, error) {
	where, args, _, err := whereClause(filters, 1)
	if err != nil {
		return "", nil, err
	}
	return "SELECT COUNT(*) FROM " + table + " AS t" + where, args, nil
}

// keysetClause is the condition "the record comes after the bookmark" for the sort keys and the bookmark's
// values (one per key), with its arguments numbered from next, and the next free argument number. A record
// comes after the bookmark when it is equal on the first keys and after on the next one:
//
//	(k1 after v1) OR (k1 = v1 AND k2 after v2) OR … OR (k1 = v1 AND … AND key > vkey)
//
// Empty values are last when ascending and first when descending, as in listSQL's ORDER BY. The key columns are
// never empty and together unique, so the chain ends with the last of them (the term marked last).
func keysetClause(sorts []sortTerm, after []interface{}, next int) (string, []interface{}, int) {
	var args []interface{}
	var terms, equal []string
	for i, s := range sorts {
		var eq, gt string
		if v := after[i]; v == nil {
			eq = s.expr + " IS NULL"
			if s.desc {
				gt = s.expr + " IS NOT NULL" // empty values came first, so every value comes after them
			} // ascending: empty values are last, so nothing comes after an empty value on this key
		} else {
			p := fmt.Sprintf("$%d", next)
			next++
			args = append(args, keysetArg(v))
			eq = s.expr + " = " + p
			switch {
			case s.desc:
				gt = s.expr + " < " + p
			case s.notNull:
				gt = s.expr + " > " + p
			default:
				gt = "(" + s.expr + " > " + p + " OR " + s.expr + " IS NULL)"
			}
		}
		if gt != "" {
			terms = append(terms, strings.Join(append(slices.Clone(equal), gt), " AND "))
		}
		if s.last {
			break
		}
		equal = append(equal, eq)
	}
	if len(terms) == 1 {
		return terms[0], args, next
	}
	return "((" + strings.Join(terms, ") OR (") + "))", args, next
}

// keysetArg is a bookmark value as a query argument. Numbers keep their exact text; Postgres reads each
// argument as the type of the column it is compared with.
func keysetArg(v interface{}) interface{} {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	return v
}

// ---- Cursor ----

// Cursor versions: 1 skips a number of records ("o"); 2 holds the last record's sort values ("k") and the page
// starts after that record, so records added or deleted between pages don't shift the pages. Version 1 is
// still read for one release, so clients paging during the deploy carry on; new pages always get version 2.
const (
	cursorOffset = 1
	cursorKeyset = 2
)

type cursor struct {
	V int             `json:"v"`
	O int             `json:"o,omitempty"`
	K json.RawMessage `json:"k,omitempty"`
	H string          `json:"h"`
}

func optionsHash(opts *listOptions) string {
	parts := make([]string, 0, len(opts.filters)+len(opts.sorts))
	for _, f := range opts.filters {
		parts = append(parts, "f:"+f.key)
	}
	for _, s := range opts.sorts {
		dir := "asc"
		if s.desc {
			dir = "desc"
		}
		parts = append(parts, "s:"+s.key+":"+dir)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// encodeCursor is the cursor of the page after the record whose sort values are keys (a JSON array)
func encodeCursor(keys json.RawMessage, hash string) string {
	b, _ := json.Marshal(cursor{V: cursorKeyset, K: keys, H: hash})
	return base64.RawURLEncoding.EncodeToString(b)
}

func cursorNotValid() error {
	return badRequest("cursor is not valid. Use the next_cursor of the previous page.")
}

// decodeCursor reads a cursor made for the filter and sort with this hash: the number of records to skip
// (version 1) or the last record's sort values, one per sort key (version 2)
func decodeCursor(raw, hash string, sorts []sortTerm) (int, []interface{}, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	var c cursor
	if err != nil || json.Unmarshal(b, &c) != nil {
		return 0, nil, cursorNotValid()
	}
	switch {
	case c.V == cursorOffset && c.O >= 0 && c.K == nil:
	case c.V == cursorKeyset && c.O == 0 && c.K != nil:
	default:
		return 0, nil, cursorNotValid()
	}
	if c.H != hash {
		return 0, nil, badRequest("cursor was made for a different filter or sort. Send the same filter and sort as the first page, or start again without a cursor.")
	}
	if c.V == cursorOffset {
		return c.O, nil, nil
	}
	after, ok := keysetValues(c.K, sorts)
	if !ok {
		return 0, nil, cursorNotValid()
	}
	return 0, after, nil
}

// keysetValues checks a version 2 cursor's sort values: one per sort key, each a text, number, true/false or
// empty, and id never empty. Whether a value suits its column is left to Postgres (see keysetError).
func keysetValues(raw json.RawMessage, sorts []sortTerm) ([]interface{}, bool) {
	v, err := decodeJSON(raw)
	values, ok := v.([]interface{})
	if err != nil || !ok || len(values) != len(sorts) {
		return nil, false
	}
	for i, value := range values {
		switch value.(type) {
		case string, json.Number, bool:
		case nil:
			if sorts[i].notNull {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return values, true
}

// keysetError turns a database error caused by a cursor value that doesn't suit its column (an edited cursor,
// or a field whose type changed between pages) into "cursor is not valid"
func keysetError(err error, opts *listOptions) error {
	var pqErr *pq.Error
	// Class 22 (data exception): a value isn't of the column's type
	if opts.after != nil && errors.As(err, &pqErr) && pqErr.Code.Class() == "22" {
		return cursorNotValid()
	}
	return err
}
