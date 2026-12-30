// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// Row filters of an export. A filter is the list of conditions a table view's filter builder makes, and it works the
// same way: the same operators for the same field types, and conditions joined from first to last with AND or OR
// (no grouping). The rows are read first, then the ones that do not match are dropped, before they get a _rid, so
// the rest of the export (links, files, row counts) only sees the rows that stay.
//
// A link field can be filtered too. A link cell holds the keys of the linked rows, so the filter compares the display
// text of those rows (the text the link shows). The text is read from the whole stored table the link points at, not
// from its filtered rows, so the result does not depend on the filter of the other table.

const (
	maxFilterConditions = 20
	maxFilterValueLen   = 1000

	opIsEqual       = "is equal"
	opIsNotEqual    = "is not equal"
	opContains      = "contains"
	opNotContain    = "does not contain"
	opIsEmpty       = "is empty"
	opIsNotEmpty    = "is not empty"
	opGreater       = "greater than"
	opLess          = "less than"
	opGreaterEqual  = "greater than or equal"
	opLessEqual     = "less than or equal"
	opBefore        = "before"
	opAfter         = "after"
	opIsChecked     = "is checked"
	opIsNotChecked  = "is not checked"
	opContainsAny   = "contains any of"
	opNotContainAny = "does not contain any of"
	opRange         = "range"
)

var (
	stringOps = []string{opIsEqual, opIsNotEqual, opContains, opNotContain, opIsEmpty, opIsNotEmpty}
	numberOps = []string{opIsEqual, opIsNotEqual, opLess, opLessEqual, opGreater, opGreaterEqual, opIsEmpty, opIsNotEmpty}
	// "range" is what a table view's filter builder offers for a date ("is within"): the value is {"from","to"}
	dateOps = []string{opRange, opIsEqual, opIsNotEqual, opBefore, opAfter, opIsEmpty, opIsNotEmpty}
	// timeOps are the operators of a time in the filter builder of a table view
	timeOps   = []string{opIsEqual, opIsNotEqual, opBefore, opAfter, opIsEmpty, opIsNotEmpty}
	choiceOps = []string{opIsEqual, opIsNotEqual, opContainsAny, opNotContainAny, opIsEmpty, opIsNotEmpty}
	plainOps  = []string{opIsEqual, opIsNotEqual, opIsEmpty, opIsNotEmpty}
	// linkOps are the operators of a multi-select field: a link is compared with a list of the names it shows (the
	// display value of each linked row)
	linkOps = choiceOps
	// lookupOps are the operators of a lookup: its values are compared as a list of texts, the same way as a link
	lookupOps = linkOps

	// filterOperators are the operators of each field type, as the filter builder of a table view offers them
	filterOperators = map[string][]string{
		"text": stringOps, "email": stringOps, "url": stringOps, "uuid": stringOps, "longText": stringOps,
		"number": numberOps, "decimal": numberOps, "currency": numberOps, "percent": numberOps, "year": numberOps,
		"rating": numberOps, "duration": numberOps,
		"date": dateOps, "time": dateOps,
		"select": choiceOps, "multiSelect": choiceOps,
		"boolean": {opIsChecked, opIsNotChecked},
		"links":   linkOps,
		"lookup":  lookupOps,
	}

	// notFilterable are the field types a row filter cannot use, the same as in a table view's filter builder
	notFilterable = map[string]bool{
		"datetime": true, "attachment": true, "json": true, "id": true,
		"createdTime": true, "lastModifiedTime": true, "createdBy": true, "lastModifiedBy": true,
	}
)

// How a lookup is filtered, by the type of the field it shows, the same as the filter of a table view
// (useLookupFilterColumns): a lookup of one of these fields gets the operators of that field and matches a row when any
// of its values matches. Any other lookup is compared as a list of texts, like a link.
const (
	lookupAsDate        = "date"
	lookupAsPercent     = "percent"
	lookupAsTime        = "time"
	lookupAsMultiSelect = "multiSelect"
	lookupAsUser        = "user"
	lookupAsJSON        = "json"
	// a lookup of an attachment or a date time cannot be filtered, as an attachment or a date time field cannot be
	// filtered in a table view
	lookupNotFilterable = "notFilterable"
)

// lookupTypeOperators are the operators of a typed lookup. A date lookup is filtered by a range of days, as a date is
// in a table view; "is empty" and "is not empty" look at the values the lookup holds.
var lookupTypeOperators = map[string][]string{
	lookupAsDate:        {opRange, opIsEmpty, opIsNotEmpty},
	lookupAsPercent:     numberOps,
	lookupAsTime:        timeOps,
	lookupAsMultiSelect: choiceOps,
	lookupAsUser:        plainOps,
	lookupAsJSON:        stringOps,
}

// lookupFilterType returns how a lookup that shows the field source is filtered: one of the lookupAs types, or "" for
// a lookup compared as a list of texts.
func lookupFilterType(source dto.ColumnResponse) string {
	switch strings.ToLower(source.UIDT) {
	case "date":
		return lookupAsDate
	case "percent":
		return lookupAsPercent
	case "time":
		return lookupAsTime
	case "multiselect", "dropdown":
		return lookupAsMultiSelect
	case "user", "createdby", "lastmodifiedby":
		return lookupAsUser
	case "json":
		return lookupAsJSON
	case "attachment", "file", "datetime":
		return lookupNotFilterable
	}
	return ""
}

// lookupSourceOf returns the field a lookup shows, from sources (the fields by id).
func lookupSourceOf(lookup dto.ColumnResponse, sources map[string]dto.ColumnResponse) (dto.ColumnResponse, bool) {
	source, ok := sources[strings.TrimPrefix(idString(lookup.Meta["lookup_column_id"]), dto.BaseExportRefPrefix)]
	return source, ok
}

// lookupTypeOf returns how a lookup is filtered ("" when the field it shows is not known)
func lookupTypeOf(lookup dto.ColumnResponse, sources map[string]dto.ColumnResponse) string {
	if source, ok := lookupSourceOf(lookup, sources); ok {
		return lookupFilterType(source)
	}
	return ""
}

// isFilterableField reports whether a row filter can use the field
func isFilterableField(c dto.ColumnResponse) bool {
	return !boolOf(c.System) && !notFilterable[c.UIDT]
}

// operatorsOf returns the operators a field type allows
func operatorsOf(uidt string) []string {
	if ops, ok := filterOperators[uidt]; ok {
		return ops
	}
	return plainOps
}

// normalizeOperator makes an operator comparable: lower case, and the spelling "does not contains any of" that a
// table view's filter builder writes is read as "does not contain any of"
func normalizeOperator(op string) string {
	op = strings.ToLower(strings.TrimSpace(op))
	if op == "does not contains any of" {
		return opNotContainAny
	}
	return op
}

func operatorRequiresValue(op string) bool {
	switch op {
	case opIsEmpty, opIsNotEmpty, opIsChecked, opIsNotChecked:
		return false
	}
	return true
}

// filterOptions returns the choices of a select or multi-select field
func filterOptions(c dto.ColumnResponse) []string {
	var out []string
	if list, ok := c.Meta["options"].([]interface{}); ok {
		for _, item := range list {
			switch x := item.(type) {
			case string:
				out = append(out, x)
			case map[string]interface{}:
				if option, ok := x["option"].(string); ok {
					out = append(out, option)
				}
			}
		}
	}
	return out
}

// loadLookupSources returns the fields a lookup filter needs to know what a lookup shows, by id: the fields of the
// exported tables, and the fields of the table a filtered lookup reads (which is often not exported). A table that
// cannot be read is skipped; its lookup is then compared by its stored values.
func (s *baseTransferService) loadLookupSources(ctx context.Context, schemaName string, tables []*exportTable, filters map[string]dto.ExportTableFilter) (map[string]dto.ColumnResponse, error) {
	sources := map[string]dto.ColumnResponse{}
	for _, t := range tables {
		for _, c := range t.columns {
			sources[c.ID.String()] = c
		}
	}
	read := map[string]bool{}
	for _, t := range tables {
		if f, ok := filters[t.model.ID.String()]; ok {
			s.loadTableLookupSources(ctx, schemaName, t, f, sources, read)
		}
	}
	return sources, nil
}

// loadTableLookupSources adds to sources the fields read by the lookups that the filter of one table uses.
// read holds the tables that were already read.
func (s *baseTransferService) loadTableLookupSources(ctx context.Context, schemaName string, t *exportTable, f dto.ExportTableFilter, sources map[string]dto.ColumnResponse, read map[string]bool) {
	byID := map[string]dto.ColumnResponse{}
	for _, c := range t.columns {
		byID[c.ID.String()] = c
	}
	for _, cond := range f.Conditions {
		lookup, ok := byID[cond.Column]
		if !ok || lookup.UIDT != uidtLookup {
			continue
		}
		source := strings.TrimPrefix(idString(lookup.Meta["lookup_column_id"]), dto.BaseExportRefPrefix)
		if _, known := sources[source]; known {
			continue
		}
		target := lookupTargetTable(lookup, byID, t.columns)
		if target == "" || read[target] {
			continue
		}
		read[target] = true
		if cols, err := s.tableService.GetColumnsByModelID(ctx, schemaName, target); err == nil {
			for _, c := range cols {
				sources[c.ID.String()] = c
			}
		}
	}
}

// lookupTargetTable returns the id of the table a lookup reads, or "" when it cannot be found.
func lookupTargetTable(lookup dto.ColumnResponse, byID map[string]dto.ColumnResponse, columns []dto.ColumnResponse) string {
	link, ok := lookupLinkField(lookup, byID, columns)
	if !ok {
		return ""
	}
	return idString(nestedString(link.Meta, "relation", "with"))
}

// lookupLinkField returns the link field a lookup reads through: the one it names, or for an older lookup that names
// only the relation, the link field of the table that has the same relation.
func lookupLinkField(lookup dto.ColumnResponse, byID map[string]dto.ColumnResponse, columns []dto.ColumnResponse) (dto.ColumnResponse, bool) {
	if link, ok := byID[strings.TrimPrefix(idString(lookup.Meta["link_column_id"]), dto.BaseExportRefPrefix)]; ok {
		return link, true
	}
	relation := idString(lookup.Meta["relation_id"])
	for _, c := range columns {
		if c.UIDT == uidtLinks && idString(c.Meta["relation_id"]) != "" && idString(c.Meta["relation_id"]) == relation {
			return c, true
		}
	}
	return dto.ColumnResponse{}, false
}

// ---------------------------------------------------------------------------
// Matching
// ---------------------------------------------------------------------------

// filterRecords keeps the records that match the filter, in order.
// linkTexts holds, by link field id, the display text of the target rows by key; it is only read for link conditions.
// sources holds the fields of every exported table by id; it is only read to find what a lookup shows.
func filterRecords(records []map[string]interface{}, columns []dto.ColumnResponse, f dto.ExportTableFilter, linkTexts map[string]map[string]string, sources map[string]dto.ColumnResponse) []map[string]interface{} {
	if len(f.Conditions) == 0 {
		return records
	}
	byID := map[string]dto.ColumnResponse{}
	for _, c := range columns {
		byID[c.ID.String()] = c
	}
	zones := fltConditionZones(f.Conditions)
	out := make([]map[string]interface{}, 0, len(records))
	for _, rec := range records {
		if recordMatches(rec, byID, f.Conditions, zones, linkTexts, sources) {
			out = append(out, rec)
		}
	}
	return out
}

// recordMatches combines the conditions from first to last: the first one starts the result, each next one is joined
// to it with its own logic (AND unless it says OR). zones holds the time zone of each condition.
func recordMatches(rec map[string]interface{}, columns map[string]dto.ColumnResponse, conditions []dto.ExportFilterCondition, zones []*time.Location, linkTexts map[string]map[string]string, sources map[string]dto.ColumnResponse) bool {
	result := true
	for i, cond := range conditions {
		col, ok := columns[cond.Column]
		matches := true // a condition on a field that is gone does not filter (the request is validated before)
		if ok {
			op := normalizeOperator(cond.Operator)
			switch col.UIDT {
			case uidtLinks:
				matches = fltLinkMatches(rec[col.ColumnName], op, cond.Value, linkTexts[col.ID.String()])
			case uidtLookup:
				matches = fltAnyLookupMatches(rec[col.ColumnName], col, op, cond.Value, zones[i], sources)
			default:
				matches = conditionMatches(rec[col.ColumnName], col.UIDT, op, cond.Value, fltDisplayDecimals(col))
			}
		}
		switch {
		case i == 0:
			result = matches
		case strings.EqualFold(cond.Logic, "OR"):
			result = result || matches
		default:
			result = result && matches
		}
	}
	return result
}

func conditionMatches(raw interface{}, uidt, op, val string, decimals int) bool {
	if op == opIsEmpty {
		return isEmptyValue(raw)
	}
	if op == opIsNotEmpty {
		return !isEmptyValue(raw)
	}
	switch uidt {
	case "multiSelect":
		return fltMultiSelectMatches(raw, op, val)
	case "select":
		return fltSelectMatches(raw, op, val)
	case "boolean":
		checked := isTrue(raw)
		switch op {
		case opIsChecked:
			return checked
		case opIsNotChecked:
			return !checked
		}
		return true
	case "number", "decimal", "currency", "percent", "year", "rating", "duration":
		return fltNumberMatches(raw, op, val, decimals)
	case "date":
		return fltDateMatches(raw, op, val)
	case "time":
		return fltTimeMatches(raw, op, val)
	default:
		return fltTextMatches(raw, op, val)
	}
}

// fltLinkMatches compares the names of the linked rows of a link cell with the list of names of the condition, like a
// multi-select field: "is equal" when both lists have the same names, "contains any of" when at least one linked row
// has one of the names, "does not contain any of" when none has (so also for no links). Names are compared without
// case and surrounding spaces.
func fltLinkMatches(raw interface{}, op, val string, texts map[string]string) bool {
	items := toList(raw)
	switch op {
	case opIsEmpty:
		return len(items) == 0
	case opIsNotEmpty:
		return len(items) > 0
	}
	have := make([]string, 0, len(items))
	for _, item := range items {
		if obj, ok := item.(map[string]interface{}); ok {
			item = obj["id"]
		}
		have = append(have, fltLinkName(texts[cellKey(item)]))
	}
	return fltNameListMatches(have, op, val)
}

// fltNameListMatches compares a list of names with the list of names of a condition: "is equal" when both have the
// same names, "contains any of" when one is in both, and the "not" forms of them. "is empty" and "is not empty" look at
// the list only. Names must already be normalized with fltLinkName.
func fltNameListMatches(have []string, op, val string) bool {
	switch op {
	case opIsEmpty:
		return len(have) == 0
	case opIsNotEmpty:
		return len(have) > 0
	}
	want := multiValues(val)
	for i := range want {
		want[i] = fltLinkName(want[i])
	}
	switch op {
	case opIsEqual:
		return sameSet(have, want)
	case opIsNotEqual:
		return !sameSet(have, want)
	case opContainsAny:
		return anyIn(have, want)
	case opNotContainAny:
		return !anyIn(have, want)
	}
	return true
}

// fltLookupMatches compares the values of a lookup cell (one value or a list) with the list of texts of the condition,
// the same way as a link: each value is read as text, without case and surrounding spaces.
// decimals is how many decimals the source field shows (-1 for a field that shows its value as it is): a number is
// then read as shown, so 73.09 in a one-decimal field is "73.1".
func fltLookupMatches(raw interface{}, op, val string, decimals int) bool {
	items := toList(raw)
	have := make([]string, 0, len(items))
	for _, item := range items {
		if text := valueText(item); text != "" {
			if decimals >= 0 {
				if n, ok := toFloat(text); ok {
					text = strconv.FormatFloat(n, 'f', decimals, 64)
				}
			}
			have = append(have, fltLinkName(text))
		}
	}
	return fltNameListMatches(have, op, val)
}

func fltLinkName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// filterLinkFields returns the ids of the link fields that a row filter uses
func filterLinkFields(tables []*exportTable, filters map[string]dto.ExportTableFilter) map[string]struct{} {
	out := map[string]struct{}{}
	for _, t := range tables {
		f, ok := filters[t.model.ID.String()]
		if !ok {
			continue
		}
		used := map[string]struct{}{}
		for _, cond := range f.Conditions {
			used[cond.Column] = struct{}{}
		}
		for _, c := range t.columns {
			if _, ok := used[c.ID.String()]; ok && c.UIDT == uidtLinks {
				out[c.ID.String()] = struct{}{}
			}
		}
	}
	return out
}

func fltMultiSelectMatches(raw interface{}, op, val string) bool {
	have, want := multiValues(raw), multiValues(val)
	switch op {
	case opIsEqual:
		return sameSet(have, want)
	case opIsNotEqual:
		return !sameSet(have, want)
	case opContainsAny:
		return anyIn(have, want)
	case opNotContainAny:
		return !anyIn(have, want)
	}
	return true
}

func fltSelectMatches(raw interface{}, op, val string) bool {
	s := textValue(raw)
	switch op {
	case opIsEqual:
		return s == val
	case opIsNotEqual:
		return s != val
	case opContainsAny:
		return anyIn([]string{s}, multiValues(val))
	case opNotContainAny:
		return !anyIn([]string{s}, multiValues(val))
	}
	return true
}

// fltDisplayDecimals is how many decimals a field shows, read the way the grid reads it: a decimal field holds a
// pattern such as "1.0" (one decimal) or "1.00" (two), a currency field a plain number; two when none is set. -1 for
// any other field, which shows its value as it is.
func fltDisplayDecimals(c dto.ColumnResponse) int {
	precision := c.Meta["precision"]
	switch strings.ToLower(c.UIDT) {
	case "decimal":
		if text, ok := precision.(string); ok && strings.Contains(text, ".") {
			return len(text[strings.Index(text, ".")+1:])
		}
		return 2
	case "currency":
		if n, ok := toFloat(precision); ok && n >= 0 {
			return int(n)
		}
		return 2
	}
	return -1
}

// fltRoundToDisplay rounds a number to the decimals a field shows (none to round when decimals is below 0).
func fltRoundToDisplay(n float64, decimals int) float64 {
	if decimals < 0 {
		return n
	}
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(n, 'f', decimals, 64), 64)
	if err != nil {
		return n
	}
	return rounded
}

// fltNumberMatches compares a number with the value of a condition; both are rounded to what the field shows
// (decimals below 0: not rounded), so 73.1 finds 73.09 in a one-decimal field.
func fltNumberMatches(raw interface{}, op, val string, decimals int) bool {
	n, okN := toFloat(raw)
	t, okT := toFloat(val)
	if !okN || !okT {
		return false
	}
	n, t = fltRoundToDisplay(n, decimals), fltRoundToDisplay(t, decimals)
	switch op {
	case opIsEqual:
		return n == t
	case opIsNotEqual:
		return n != t
	case opGreater:
		return n > t
	case opLess:
		return n < t
	case opGreaterEqual:
		return n >= t
	case opLessEqual:
		return n <= t
	}
	return true
}

// fltDateRange reads the value of a "range" condition: {"from":"2026-01-01","to":"2026-01-31"}. A blank "to" means the
// single day of "from"; a plain date is read as a single day too. Both ends are whole days.
func fltDateRange(val string) (from, to time.Time, ok bool) {
	var r struct{ From, To string }
	text := strings.TrimSpace(val)
	if strings.HasPrefix(text, "{") {
		if json.Unmarshal([]byte(text), &r) != nil {
			return from, to, false
		}
	} else {
		r.From = text
	}
	f, okF := toTime(r.From)
	if !okF {
		return from, to, false
	}
	t, okT := f, true
	if strings.TrimSpace(r.To) != "" {
		t, okT = toTime(r.To)
	}
	return fltDay(f), fltDay(t), okT
}

// fltDay cuts the time of day off a date
func fltDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func fltDateMatches(raw interface{}, op, val string) bool {
	if op == opRange {
		from, to, ok := fltDateRange(val)
		d, okD := toTime(raw)
		if !ok || !okD {
			return false
		}
		day := fltDay(d)
		return !day.Before(from) && !day.After(to)
	}
	d, okD := toTime(raw)
	t, okT := toTime(val)
	if !okD || !okT {
		return false
	}
	switch op {
	case opIsEqual:
		return d.Equal(t)
	case opIsNotEqual:
		return !d.Equal(t)
	case opBefore:
		return d.Before(t)
	case opAfter:
		return d.After(t)
	}
	return true
}

// fltTimeOfDay is a time of day: H:mm or H:mm:ss, in 24 hours or with AM / PM
var fltTimeOfDay = regexp.MustCompile(`^\s*(\d{1,2}):(\d{2})(?::(\d{2}))?\s*([AaPp][Mm])?\s*$`)

// fltTimeSeconds is timeToSeconds of the view: the seconds since midnight of a time of day; not ok when the text is
// not a time.
func fltTimeSeconds(text string) (int, bool) {
	m := fltTimeOfDay.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	hours, _ := strconv.Atoi(m[1])
	minutes, _ := strconv.Atoi(m[2])
	seconds := 0
	if m[3] != "" {
		seconds, _ = strconv.Atoi(m[3])
	}
	if m[4] != "" {
		if hours < 1 || hours > 12 {
			return 0, false
		}
		hours %= 12
		if strings.EqualFold(m[4], "PM") {
			hours += 12
		}
	}
	if hours > 23 || minutes > 59 || seconds > 59 {
		return 0, false
	}
	return hours*3600 + minutes*60 + seconds, true
}

// fltTimeMatches compares a time of day by the time it is, as the view does (09:00 equals 9:00:00 and 9:00 AM). A value
// that is not a time is equal only to the same text, and is neither before nor after a time.
func fltTimeMatches(raw interface{}, op, val string) bool {
	text := textValue(raw)
	have, okHave := fltTimeSeconds(text)
	want, okWant := fltTimeSeconds(val)
	known := okHave && okWant
	same := text == val
	if known {
		same = have == want
	}
	switch op {
	case opIsEqual:
		return same
	case opIsNotEqual:
		return !same
	case opBefore:
		return known && have < want
	case opAfter:
		return known && have > want
	}
	return true
}

func fltTextMatches(raw interface{}, op, val string) bool {
	s := textValue(raw)
	switch op {
	case opIsEqual:
		return s == val
	case opIsNotEqual:
		return s != val
	case opContains:
		return strings.Contains(strings.ToLower(s), strings.ToLower(val))
	case opNotContain:
		return !strings.Contains(strings.ToLower(s), strings.ToLower(val))
	}
	return true
}

func isEmptyValue(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []interface{}:
		return len(x) == 0
	case []string:
		return len(x) == 0
	}
	return false
}

// textValue is a value as text; a missing value is empty
func textValue(v interface{}) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64, float32, json.Number:
		return cellKey(x)
	}
	return fmt.Sprint(v)
}

func isTrue(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case nil:
		return false
	}
	s := strings.ToLower(textValue(v))
	return s == "true" || s == "1"
}

func toFloat(v interface{}) (float64, bool) {
	if v == nil {
		return 0, false
	}
	s := strings.TrimSpace(textValue(v))
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

var dateLayouts = []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"}

func toTime(v interface{}) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	// the rows of a split or a merge are read straight from the table, where a date is a time and not a text
	if t, ok := v.(time.Time); ok {
		return t, true
	}
	s := strings.TrimSpace(textValue(v))
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// multiValues reads a list of choices: a list, a JSON list in text, or a single value; a comma separates choices in
// plain text. An item written as {"option": "A"} is the choice A.
func multiValues(v interface{}) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case []interface{}:
		return fltMultiFromList(x)
	case []string:
		return x
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		if strings.HasPrefix(s, "[") {
			var list []interface{}
			if json.Unmarshal([]byte(s), &list) == nil {
				return multiValues(list)
			}
		}
		return fltSplitChoices(s)
	}
	return []string{textValue(v)}
}

// fltMultiFromList reads the choices of a list; an item written as {"option": "A"} is the choice A.
func fltMultiFromList(x []interface{}) []string {
	out := make([]string, 0, len(x))
	for _, item := range x {
		if obj, ok := item.(map[string]interface{}); ok {
			if option, ok := obj["option"]; ok {
				item = option
			}
		}
		out = append(out, textValue(item))
	}
	return out
}

// fltSplitChoices splits plain text at commas.
func fltSplitChoices(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func sameSet(a, b []string) bool {
	sa, sb := map[string]struct{}{}, map[string]struct{}{}
	for _, x := range a {
		sa[x] = struct{}{}
	}
	for _, x := range b {
		sb[x] = struct{}{}
	}
	if len(sa) != len(sb) {
		return false
	}
	for x := range sa {
		if _, ok := sb[x]; !ok {
			return false
		}
	}
	return true
}

func anyIn(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Validation
// ---------------------------------------------------------------------------

// matchesTable reports whether a table is named by id, title or alias (case does not matter)
func matchesTable(r dto.TableResponse, name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name != "" && (name == strings.ToLower(r.Model.ID.String()) || name == strings.ToLower(r.Model.Title) ||
		name == strings.ToLower(r.Model.Alias) || strings.TrimPrefix(name, "t_") == strings.ToLower(r.Model.Title))
}

// resolveFilters maps the filters, which name tables by id, title or alias, to the id of each table.
func resolveFilters(responses []dto.TableResponse, filters map[string]dto.ExportTableFilter) map[string]dto.ExportTableFilter {
	out := map[string]dto.ExportTableFilter{}
	for name, f := range filters {
		for _, r := range responses {
			if matchesTable(r, name) && len(f.Conditions) > 0 {
				out[r.Model.ID.String()] = f
				break
			}
		}
	}
	return out
}

// ValidateExportFilters checks the row filters of an export before it starts, so a mistake is refused at once with
// words for the user instead of failing a background job. It lists every problem it finds.
func (s *baseTransferService) ValidateExportFilters(ctx context.Context, schemaName, baseID string, tables []string, filters map[string]dto.ExportTableFilter) error {
	if len(filters) == 0 {
		return nil
	}
	responses, err := s.tableService.GetModelByBaseID(ctx, schemaName, baseID)
	if err != nil {
		return err
	}
	selected := responses
	if len(tables) > 0 {
		selected = filterTableResponses(responses, tables)
	}

	var problems []string
	for name, f := range filters {
		table := fltFindTable(responses, name)
		if table == nil {
			problems = append(problems, fmt.Sprintf("the filter names a table that does not exist: %q", name))
			continue
		}
		if !fltInExport(selected, table) {
			problems = append(problems, fmt.Sprintf("the table %q has a filter but is not part of the export", table.Model.Title))
			continue
		}
		cols, err := s.tableService.GetColumnsByModelID(ctx, schemaName, table.Model.ID.String())
		if err != nil {
			return err
		}
		live := fltLiveColumns(cols)
		problems = append(problems, validateTableFilter(table.Model.Title, live, f, s.filterLookupSources(ctx, schemaName, live, f))...)
	}
	if len(problems) > 0 {
		return &dto.ExportFilterError{Problems: problems}
	}
	return nil
}

// fltFindTable returns the table the filter names, or nil.
func fltFindTable(responses []dto.TableResponse, name string) *dto.TableResponse {
	for i := range responses {
		if matchesTable(responses[i], name) {
			return &responses[i]
		}
	}
	return nil
}

// fltInExport reports whether the table is one of the selected tables.
func fltInExport(selected []dto.TableResponse, table *dto.TableResponse) bool {
	inExport := false
	for _, r := range selected {
		if r.Model.ID == table.Model.ID {
			inExport = true
		}
	}
	return inExport
}

// fltLiveColumns drops the deleted columns.
func fltLiveColumns(cols []dto.ColumnResponse) []dto.ColumnResponse {
	live := make([]dto.ColumnResponse, 0, len(cols))
	for _, c := range cols {
		if !boolOf(c.Deleted) {
			live = append(live, c)
		}
	}
	return live
}

// filterLookupSources returns, by id, the fields of a table and the fields its filtered lookups show (read from the
// table each lookup reads), so a lookup is checked as the type of the field it shows.
func (s *baseTransferService) filterLookupSources(ctx context.Context, schemaName string, columns []dto.ColumnResponse, f dto.ExportTableFilter) map[string]dto.ColumnResponse {
	sources := map[string]dto.ColumnResponse{}
	for _, c := range columns {
		sources[c.ID.String()] = c
	}
	s.loadTableLookupSources(ctx, schemaName, &exportTable{columns: columns}, f, sources, map[string]bool{})
	return sources
}

// validateTableFilter lists what is wrong with the conditions of one table's filter. sources holds the fields its
// lookups show, by id.
func validateTableFilter(title string, columns []dto.ColumnResponse, f dto.ExportTableFilter, sources map[string]dto.ColumnResponse) []string {
	var problems []string
	if len(f.Conditions) > maxFilterConditions {
		return []string{fmt.Sprintf("the filter of %s has more than %d conditions", title, maxFilterConditions)}
	}
	byID := map[string]dto.ColumnResponse{}
	for _, c := range columns {
		byID[c.ID.String()] = c
	}
	for i, cond := range f.Conditions {
		where := fmt.Sprintf("filter of %s, condition %d", title, i+1)
		col, ok := byID[cond.Column]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: the field %q does not exist", where, cond.Column))
			continue
		}
		kind := ""
		if col.UIDT == uidtLookup {
			kind = lookupTypeOf(col, sources)
		}
		if !isFilterableField(col) || kind == lookupNotFilterable {
			problems = append(problems, fmt.Sprintf("%s: the field %s (%s) cannot be filtered", where, col.Title, col.UIDT))
			continue
		}
		problems = append(problems, fltConditionProblems(where, i, cond, col, kind)...)
	}
	return problems
}

// fltConditionProblems lists what is wrong with one condition on a field that exists and can be filtered.
// lookupType is how a lookup is filtered (see lookupFilterType); "" for any other field.
func fltConditionProblems(where string, i int, cond dto.ExportFilterCondition, col dto.ColumnResponse, lookupType string) []string {
	var problems []string
	op := normalizeOperator(cond.Operator)
	// a typed lookup has the operators and the values of the field it shows
	filterType, operators := col.UIDT, operatorsOf(col.UIDT)
	if lookupType != "" {
		filterType, operators = lookupType, lookupTypeOperators[lookupType]
	}
	allowed := false
	for _, a := range operators {
		allowed = allowed || a == op
	}
	if !allowed {
		return []string{fmt.Sprintf("%s: %q cannot be used on the field %s (%s)", where, cond.Operator, col.Title, col.UIDT)}
	}
	if i > 0 && cond.Logic != "" && !strings.EqualFold(cond.Logic, "AND") && !strings.EqualFold(cond.Logic, "OR") {
		problems = append(problems, fmt.Sprintf("%s: the logic must be AND or OR", where))
	}
	if zone := strings.TrimSpace(cond.TimeZone); zone != "" {
		if _, err := time.LoadLocation(zone); err != nil {
			problems = append(problems, fmt.Sprintf("%s: the time zone %q is not known", where, cond.TimeZone))
		}
	}
	if !operatorRequiresValue(op) {
		return problems
	}
	val := strings.TrimSpace(cond.Value)
	switch {
	case val == "":
		problems = append(problems, fmt.Sprintf("%s: a value is needed for %q", where, cond.Operator))
	case len(cond.Value) > maxFilterValueLen:
		problems = append(problems, fmt.Sprintf("%s: the value is too long", where))
	default:
		problems = append(problems, fltValueProblems(where, filterType, op, val, cond.Value)...)
	}
	return problems
}

// fltValueProblems checks that the value has the form the field needs; raw is the value as it was written.
func fltValueProblems(where, uidt, op, val, raw string) []string {
	switch uidt {
	case "number", "decimal", "currency", "percent", "year", "rating", "duration":
		if _, ok := toFloat(val); !ok {
			return []string{fmt.Sprintf("%s: %q is not a number", where, raw)}
		}
	case "date":
		if op == opRange {
			if _, _, ok := fltDateRange(val); !ok {
				return []string{fmt.Sprintf("%s: %q is not a date range (use dates written YYYY-MM-DD)", where, raw)}
			}
			return nil
		}
		if _, ok := toTime(val); !ok {
			return []string{fmt.Sprintf("%s: %q is not a date (use YYYY-MM-DD)", where, raw)}
		}
	}
	return nil
}
