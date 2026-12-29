// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// The filter of a lookup that shows a date, percent, multi-select, user or JSON field. It does what the filter of a
// table view does in the browser (matchesFilter and matchesLookupValues in services/base-ui/src/utils/filterUtils.ts),
// step by step, so an export keeps the same rows as the view: the values are read as the browser reads them
// (JavaScript String / JSON.stringify), and a date time falls on the day it is in the browser's time zone, which each
// condition carries (time_zone).

// fltConditionZones returns the time zone of each condition; UTC when it names none or one that is not known (a
// condition with an unknown zone is refused before the export).
func fltConditionZones(conditions []dto.ExportFilterCondition) []*time.Location {
	out := make([]*time.Location, len(conditions))
	known := map[string]*time.Location{}
	for i, c := range conditions {
		name := strings.TrimSpace(c.TimeZone)
		loc, ok := known[name]
		if !ok {
			loc = time.UTC
			if l, err := time.LoadLocation(name); name != "" && err == nil {
				loc = l
			}
			known[name] = loc
		}
		out[i] = loc
	}
	return out
}

// fltAnyLookupMatches matches a lookup cell, the way the view does: a "range" condition by the days of the values, a
// lookup of a date, percent, multi-select, user or JSON field as that field, any other lookup as a list of texts.
func fltAnyLookupMatches(raw interface{}, col dto.ColumnResponse, op, val string, loc *time.Location, sources map[string]dto.ColumnResponse) bool {
	if op == opRange {
		return fltViewLookupRange(raw, val, loc)
	}
	source, found := lookupSourceOf(col, sources)
	if found {
		if kind := lookupFilterType(source); kind != "" && kind != lookupNotFilterable {
			return fltTypedLookupMatches(raw, kind, op, val)
		}
	}
	// a lookup of a decimal or currency field is compared as the lookup shows it
	decimals := -1
	if found {
		decimals = fltDisplayDecimals(source)
	}
	return fltLookupMatches(raw, op, val, decimals)
}

// fltNegativeOps are the operators that hold when NO value of a lookup matches; the others hold when ANY value does
var fltNegativeOps = map[string]bool{opIsNotEqual: true, opNotContain: true, opNotContainAny: true}

// fltTypedLookupMatches is matchesLookupValues of the view: a multi-select lookup is one multi-select value of all its
// values, a user lookup matches when one of its users is chosen, a percent or JSON lookup compares each value as that
// field does.
func fltTypedLookupMatches(raw interface{}, kind, op, val string) bool {
	values := fltViewFlatten(raw)
	switch op {
	case opIsEmpty:
		return len(values) == 0
	case opIsNotEmpty:
		return len(values) > 0
	}
	switch kind {
	case lookupAsUser:
		return fltViewUserMatches(values, op, val)
	case lookupAsMultiSelect:
		return fltViewMultiSelectMatches(values, op, val)
	case lookupAsDate:
		return true // a date lookup takes only a range (or is empty), which is matched before
	}
	one := func(v string) bool {
		switch kind {
		case lookupAsPercent:
			return fltViewNumberMatches(v, op, val)
		case lookupAsTime:
			return fltTimeMatches(v, op, val)
		}
		return fltTextMatches(v, op, val)
	}
	// a negative operator holds when every value matches it (none is equal), the others when one value matches
	negative := fltNegativeOps[op]
	for _, v := range values {
		if one(v) != negative {
			return !negative
		}
	}
	return negative
}

// fltViewLookupRange: a row matches when one value of the lookup is a day in the range. No start: every row matches.
func fltViewLookupRange(raw interface{}, val string, loc *time.Location) bool {
	from, to := fltViewDateRange(val)
	if from == "" {
		return true
	}
	if to == "" {
		to = from
	}
	from, to = fltFirstChars(from, 10), fltFirstChars(to, 10)
	for _, item := range fltViewLabels(raw) {
		if day, ok := fltViewDay(item, loc); ok && day >= from && day <= to {
			return true
		}
	}
	return false
}

// fltViewUserMatches: the users of the condition are ids separated by commas; "is not equal" holds when none of the
// values is one of them, any other operator when one is. No user chosen: every row matches.
func fltViewUserMatches(values []string, op, val string) bool {
	wanted := map[string]struct{}{}
	for _, id := range fltSplitChoices(val) {
		wanted[id] = struct{}{}
	}
	if len(wanted) == 0 {
		return true
	}
	found := false
	for _, v := range values {
		for _, id := range fltSplitChoices(v) {
			if _, ok := wanted[id]; ok {
				found = true
			}
		}
	}
	if op == opIsNotEqual {
		return !found
	}
	return found
}

// fltViewMultiSelectMatches compares the values of a lookup with the options of the condition as a multi-select:
// "is equal" when both lists have the same length and the same options, "contains any of" when one is in both.
func fltViewMultiSelectMatches(have []string, op, val string) bool {
	want := fltViewMultiValues(val)
	switch op {
	case opIsEqual:
		return len(have) == len(want) && sameSet(have, want)
	case opIsNotEqual:
		return !(len(have) == len(want) && sameSet(have, want))
	case opContainsAny:
		return anyIn(have, want)
	case opNotContainAny:
		return !anyIn(have, want)
	}
	return true
}

// fltViewNumberMatches compares a value with the number of the condition, both read as JavaScript Number reads them;
// a value that is not a number matches nothing.
func fltViewNumberMatches(v, op, val string) bool {
	n, okN := fltJSToNumber(v)
	t, okT := fltJSToNumber(val)
	if !okN || !okT {
		return false
	}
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

// ---------------------------------------------------------------------------
// Values read as the browser reads them
// ---------------------------------------------------------------------------

// fltViewFlatten is flattenLookup: every value of a lookup cell as text, a list (also a list in a list) spread, a
// missing or empty value left out.
func fltViewFlatten(raw interface{}) []string {
	switch x := raw.(type) {
	case nil:
		return nil
	case []interface{}:
		var out []string
		for _, item := range x {
			out = append(out, fltViewFlatten(item)...)
		}
		return out
	case string:
		if x == "" {
			return nil
		}
	}
	return []string{fltViewText(raw)}
}

// fltViewLabels is lookupLabels: the items of a lookup cell (a list is not spread further) as text, without a missing
// or empty one.
func fltViewLabels(raw interface{}) []string {
	items, ok := raw.([]interface{})
	if !ok {
		items = []interface{}{raw}
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == nil || item == "" {
			continue
		}
		out = append(out, fltViewText(item))
	}
	return out
}

// fltViewText is valueToText: an object or a list as JSON (JSON.stringify), anything else as its own text (String).
func fltViewText(v interface{}) string {
	switch v.(type) {
	case nil:
		return ""
	case map[string]interface{}, []interface{}:
		var b strings.Builder
		fltWriteJSON(&b, v)
		return b.String()
	}
	return fltJSString(v)
}

// fltViewMultiValues is parseMultiSelectValue for a condition value: a JSON list is its items (an item {"option": A}
// is A), any other text is one value, no text no value.
func fltViewMultiValues(val string) []string {
	var parsed interface{}
	if json.Unmarshal([]byte(val), &parsed) == nil {
		if list, ok := parsed.([]interface{}); ok {
			out := make([]string, 0, len(list))
			for _, item := range list {
				out = append(out, fltViewOption(item))
			}
			return out
		}
	}
	if val == "" {
		return nil
	}
	return []string{val}
}

// fltViewOption is an item of a multi-select list as text: {"option": A} is A, anything else String(item).
func fltViewOption(item interface{}) string {
	if obj, ok := item.(map[string]interface{}); ok {
		if option, has := obj["option"]; has {
			return fltJSString(option)
		}
	}
	return fltJSString(item)
}

// fltViewDateRange is parseDateRangeValue for a condition value: {"from","to"} as JSON, or text that is not JSON as a
// single day; anything else has no start.
func fltViewDateRange(val string) (from, to string) {
	if strings.TrimSpace(val) == "" {
		return "", ""
	}
	var parsed interface{}
	if json.Unmarshal([]byte(val), &parsed) != nil {
		return val, val
	}
	if obj, ok := parsed.(map[string]interface{}); ok {
		return fltJSOrEmpty(obj["from"]), fltJSOrEmpty(obj["to"])
	}
	return "", ""
}

var fltDateOnly = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

var (
	fltZonedLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05Z07", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05Z07"}
	fltLocalLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}
)

// fltViewDay is dayOf: the day (YYYY-MM-DD) of a date or date time. A date alone is kept as it is; a date time is the
// day it falls on in the browser's time zone loc (a date time without a zone is a time in that zone).
func fltViewDay(text string, loc *time.Location) (string, bool) {
	t := strings.TrimSpace(text)
	if fltDateOnly.MatchString(t) {
		return t, true
	}
	for _, layout := range fltZonedLayouts {
		if d, err := time.Parse(layout, t); err == nil {
			return d.In(loc).Format("2006-01-02"), true
		}
	}
	for _, layout := range fltLocalLayouts {
		if d, err := time.ParseInLocation(layout, t, loc); err == nil {
			return d.Format("2006-01-02"), true
		}
	}
	return "", false
}

// fltFirstChars is the first n characters of s (JavaScript slice(0, n))
func fltFirstChars(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// fltJSOrEmpty is String(v || ""): a value that JavaScript reads as false (missing, false, 0, "") is empty
func fltJSOrEmpty(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if !x {
			return ""
		}
	case float64:
		if x == 0 || math.IsNaN(x) {
			return ""
		}
	case string:
		return x
	}
	return fltJSString(v)
}

// fltJSString is String(v) of JavaScript for a value read from JSON
func fltJSString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return fltJSNumber(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return fltJSNumber(f)
		}
		return x.String()
	case []interface{}:
		parts := make([]string, len(x))
		for i, item := range x {
			if item != nil {
				parts[i] = fltJSString(item)
			}
		}
		return strings.Join(parts, ",")
	case map[string]interface{}:
		return "[object Object]"
	}
	return valueText(v)
}

// fltJSNumber writes a number as JavaScript does (encoding/json writes a float the way ES6 does)
func fltJSNumber(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	case n == 0:
		return "0"
	}
	// a finite number always marshals
	b, _ := json.Marshal(n)
	return string(b)
}

// fltWriteJSON writes v as JSON.stringify writes the value the browser read: the keys of an object in the order the
// browser keeps them (the server sends them sorted; JavaScript puts the keys that are array indexes first, in
// number order), no spaces, strings escaped as JavaScript escapes them.
func fltWriteJSON(b *strings.Builder, v interface{}) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		fltWriteJSONString(b, x)
	case float64:
		fltWriteJSONNumber(b, x)
	case json.Number:
		b.WriteString(fltJSString(x))
	case []interface{}:
		fltWriteJSONList(b, x)
	case map[string]interface{}:
		fltWriteJSONObject(b, x)
	default:
		fltWriteJSONOther(b, x)
	}
}

// fltWriteJSONNumber writes a number; JSON has no NaN or Infinity, so JSON.stringify writes null for them
func fltWriteJSONNumber(b *strings.Builder, n float64) {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		b.WriteString("null")
		return
	}
	b.WriteString(fltJSNumber(n))
}

// fltWriteJSONList writes a list, its items separated by commas
func fltWriteJSONList(b *strings.Builder, list []interface{}) {
	b.WriteByte('[')
	for i, item := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		fltWriteJSON(b, item)
	}
	b.WriteByte(']')
}

// fltWriteJSONObject writes an object, its keys in the order JavaScript keeps them
func fltWriteJSONObject(b *strings.Builder, obj map[string]interface{}) {
	b.WriteByte('{')
	for i, k := range fltJSKeyOrder(obj) {
		if i > 0 {
			b.WriteByte(',')
		}
		fltWriteJSONString(b, k)
		b.WriteByte(':')
		fltWriteJSON(b, obj[k])
	}
	b.WriteByte('}')
}

// fltWriteJSONOther writes any other Go value as the JSON it marshals to, read back as the browser would read it;
// null when it is not JSON.
func fltWriteJSONOther(b *strings.Builder, v interface{}) {
	raw, err := json.Marshal(v)
	if err != nil {
		b.WriteString("null")
		return
	}
	// what json.Marshal writes is valid JSON, so it reads back
	var parsed interface{}
	_ = json.Unmarshal(raw, &parsed)
	fltWriteJSON(b, parsed)
}

// fltJSKeyOrder orders the keys of an object as a JavaScript object read from the server's JSON keeps them
func fltJSKeyOrder(obj map[string]interface{}) []string {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ni, iIndex := fltArrayIndex(keys[i])
		nj, jIndex := fltArrayIndex(keys[j])
		switch {
		case iIndex && jIndex:
			return ni < nj
		case iIndex != jIndex:
			return iIndex
		}
		return keys[i] < keys[j]
	})
	return keys
}

// fltArrayIndex reports whether a key is an array index of JavaScript ("0", "1", ... below 2^32-1, no leading zero)
func fltArrayIndex(k string) (uint64, bool) {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return n, err == nil && n < math.MaxUint32
}

// fltWriteJSONString writes a string as JSON.stringify does
func fltWriteJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteString(strconv.FormatInt(int64(r)>>4, 16))
				b.WriteString(strconv.FormatInt(int64(r)&0xf, 16))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

var fltJSDecimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// fltJSToNumber is toNumber of the view (Number(v), but no value for empty text): blank text is 0, "Infinity" and
// 0x / 0o / 0b numbers are read, anything else that is not a decimal number is not a number.
func fltJSToNumber(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	t := strings.TrimSpace(s)
	switch t {
	case "":
		return 0, true
	case "Infinity", "+Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	}
	if len(t) > 2 && t[0] == '0' {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[t[1]]
		if base != 0 {
			n, err := strconv.ParseUint(t[2:], base, 64)
			return float64(n), err == nil
		}
	}
	if !fltJSDecimal.MatchString(t) {
		return 0, false
	}
	// the text is a decimal number, so the only error is a number too big, which is ±Infinity as in JavaScript
	f, _ := strconv.ParseFloat(t, 64)
	return f, true
}
