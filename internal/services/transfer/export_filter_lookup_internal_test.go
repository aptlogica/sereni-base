package services

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/google/uuid"
)

func TestLookupFilterType(t *testing.T) {
	cases := map[string]string{
		"date": lookupAsDate, "DateTime": lookupNotFilterable, "time": lookupAsTime, "percent": lookupAsPercent, "multiSelect": lookupAsMultiSelect,
		"dropdown": lookupAsMultiSelect, "user": lookupAsUser, "createdBy": lookupAsUser, "lastModifiedBy": lookupAsUser,
		"json": lookupAsJSON, "attachment": lookupNotFilterable, "file": lookupNotFilterable, "text": "", "decimal": "",
	}
	for uidt, want := range cases {
		if got := lookupFilterType(dto.ColumnResponse{UIDT: uidt}); got != want {
			t.Errorf("lookupFilterType(%s) = %q, want %q", uidt, got, want)
		}
	}
	lookup := dto.ColumnResponse{UIDT: uidtLookup, Meta: map[string]interface{}{"lookup_column_id": "gone"}}
	if got := lookupTypeOf(lookup, map[string]dto.ColumnResponse{}); got != "" {
		t.Errorf("lookupTypeOf of an unknown source = %q, want none", got)
	}
	if _, _, ok := lookupSourceColumn(lookup, map[string]*exportTable{}); ok {
		t.Error("lookupSourceColumn found a field that is gone")
	}
}

func TestFltTimeSeconds(t *testing.T) {
	tests := []struct {
		text string
		want int
		ok   bool
	}{
		{"09:00", 9 * 3600, true},
		{" 9:05:07 ", 9*3600 + 5*60 + 7, true},
		{"12:00 AM", 0, true},
		{"12:30 pm", 12*3600 + 30*60, true},
		{"1:30 PM", 13*3600 + 30*60, true},
		{"13:00 PM", 0, false},
		{"0:10 AM", 0, false},
		{"24:00", 0, false},
		{"10:60", 0, false},
		{"10:00:60", 0, false},
		{"10", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		if got, ok := fltTimeSeconds(tc.text); got != tc.want || ok != tc.ok {
			t.Errorf("timeToSeconds(%q) = %d, %v; want %d, %v", tc.text, got, ok, tc.want, tc.ok)
		}
	}
	if !fltTimeMatches("soon", opIsEqual, "soon") || fltTimeMatches("soon", opIsNotEqual, "soon") || fltTimeMatches("soon", opBefore, "10:00") {
		t.Error("a value that is not a time is equal only to the same text and is not before a time")
	}
	if !fltTimeMatches("10:00", opContains, "x") {
		t.Error("an operator a time does not have does not filter")
	}
}

func TestFltConditionZones(t *testing.T) {
	zones := fltConditionZones([]dto.ExportFilterCondition{
		{}, {TimeZone: "Asia/Kolkata"}, {TimeZone: "Mars/Olympus"}, {TimeZone: " Asia/Kolkata "},
	})
	if zones[0] != time.UTC || zones[2] != time.UTC {
		t.Errorf("no zone or an unknown one must be UTC, got %v and %v", zones[0], zones[2])
	}
	if zones[1].String() != "Asia/Kolkata" || zones[3] != zones[1] {
		t.Errorf("a known zone must be loaded once and reused, got %v and %v", zones[1], zones[3])
	}
}

func TestFltAnyLookupMatches(t *testing.T) {
	source := func(uidt string, meta map[string]interface{}) (dto.ColumnResponse, map[string]dto.ColumnResponse) {
		src := dto.ColumnResponse{ID: uuid.New(), UIDT: uidt, Meta: meta}
		col := dto.ColumnResponse{UIDT: uidtLookup, Meta: map[string]interface{}{"lookup_column_id": dto.BaseExportRefPrefix + src.ID.String()}}
		return col, map[string]dto.ColumnResponse{src.ID.String(): src}
	}
	col, sources := source("decimal", map[string]interface{}{"precision": "1.0"})
	if !fltAnyLookupMatches([]interface{}{73.09}, col, opIsEqual, `["73.1"]`, time.UTC, sources) {
		t.Error("a lookup of a decimal is compared as it is shown")
	}
	if !fltAnyLookupMatches([]interface{}{"Acme"}, col, opContainsAny, `["acme"]`, time.UTC, map[string]dto.ColumnResponse{}) {
		t.Error("a lookup of an unknown field is compared as a list of texts")
	}
	col, sources = source("attachment", nil)
	if !fltAnyLookupMatches([]interface{}{"a.png"}, col, opIsNotEmpty, "", time.UTC, sources) {
		t.Error("a lookup of an attachment is compared as a list of texts")
	}
	col, sources = source("percent", nil)
	if !fltAnyLookupMatches([]interface{}{50.0}, col, opGreater, "40", time.UTC, sources) {
		t.Error("a lookup of a percent is compared as numbers")
	}
	if !fltAnyLookupMatches([]interface{}{"2026-01-31T20:00:00Z"}, col, opRange, `{"from":"2026-02-01"}`, mustZone(t, "Asia/Kolkata"), sources) {
		t.Error("a range is matched by the day in the browser's time zone")
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestFltTypedLookupMatches(t *testing.T) {
	tests := []struct {
		name      string
		raw       interface{}
		kind, op  string
		val       string
		wantMatch bool
	}{
		{"empty", []interface{}{}, lookupAsPercent, opIsEmpty, "", true},
		{"not empty", []interface{}{"", nil}, lookupAsJSON, opIsNotEmpty, "", false},
		{"user", []interface{}{"u1, u2"}, lookupAsUser, opIsEqual, "u2", true},
		{"multi-select", []interface{}{"x"}, lookupAsMultiSelect, opContainsAny, `["x"]`, true},
		{"date takes only a range", []interface{}{"2026-01-01"}, lookupAsDate, opIsEqual, "2026-01-01", true},
		{"percent any", []interface{}{10.0, 50.0}, lookupAsPercent, opGreater, "40", true},
		{"percent none", []interface{}{10.0, 20.0}, lookupAsPercent, opGreater, "40", false},
		{"percent not equal: every", []interface{}{10.0, 50.0}, lookupAsPercent, opIsNotEqual, "50", false},
		{"percent not equal: none equal", []interface{}{10.0, 20.0}, lookupAsPercent, opIsNotEqual, "50", true},
		{"no values, negative", nil, lookupAsPercent, opIsNotEqual, "50", true},
		{"no values, positive", nil, lookupAsJSON, opContains, "a", false},
		{"json", []interface{}{"hello"}, lookupAsJSON, opContains, "HEL", true},
		{"json does not contain", []interface{}{"hello", "bye"}, lookupAsJSON, opNotContain, "bye", false},
	}
	for _, tc := range tests {
		if got := fltTypedLookupMatches(tc.raw, tc.kind, tc.op, tc.val); got != tc.wantMatch {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.wantMatch)
		}
	}
}

func TestFltViewLookupRange(t *testing.T) {
	if !fltViewLookupRange([]interface{}{"2026-05-01"}, `{"from":"","to":""}`, time.UTC) {
		t.Error("a range with no start keeps every row")
	}
	if !fltViewLookupRange([]interface{}{"x", nil, "2026-01-10"}, `{"from":"2026-01-10"}`, time.UTC) {
		t.Error("a blank end is the day of the start")
	}
	if !fltViewLookupRange("2026-01-15", `{"from":"2026-01-01T00:00:00","to":"2026-01-31T23:59:59"}`, time.UTC) {
		t.Error("the ends are cut to their days")
	}
	if fltViewLookupRange([]interface{}{"not a date"}, `{"from":"2026-01-01","to":"2026-12-31"}`, time.UTC) {
		t.Error("a value that is not a date is in no range")
	}
}

func TestFltViewUserMatches(t *testing.T) {
	if !fltViewUserMatches([]string{"u1"}, opIsEqual, " , ") {
		t.Error("no user chosen keeps every row")
	}
	if !fltViewUserMatches([]string{"u1"}, opIsNotEqual, "u2") || fltViewUserMatches([]string{"u1"}, opIsNotEqual, "u1") {
		t.Error("is not equal holds when none of the users is chosen")
	}
}

func TestFltViewMultiSelectMatches(t *testing.T) {
	have := []string{"x", "y"}
	tests := []struct {
		op, val string
		want    bool
	}{
		{opIsEqual, `["y","x"]`, true},
		{opIsEqual, `["x"]`, false},
		{opIsNotEqual, `["x"]`, true},
		{opIsNotEqual, `["x","y"]`, false},
		{opContainsAny, `["z","y"]`, true},
		{opNotContainAny, `["z"]`, true},
		{opNotContainAny, `["x"]`, false},
		{opContains, `["x"]`, true}, // not an operator of a multi-select
	}
	for _, tc := range tests {
		if got := fltViewMultiSelectMatches(have, tc.op, tc.val); got != tc.want {
			t.Errorf("%s %s = %v, want %v", tc.op, tc.val, got, tc.want)
		}
	}
}

func TestFltViewNumberMatches(t *testing.T) {
	tests := []struct {
		v, op, val string
		want       bool
	}{
		{"5", opIsEqual, "5.0", true},
		{"5", opIsNotEqual, "5", false},
		{"5", opGreater, "4", true},
		{"5", opLess, "4", false},
		{"5", opGreaterEqual, "5", true},
		{"5", opLessEqual, "4", false},
		{"5", opContains, "4", true}, // not a number operator
		{"abc", opIsEqual, "5", false},
		{"5", opIsEqual, "", false},
	}
	for _, tc := range tests {
		if got := fltViewNumberMatches(tc.v, tc.op, tc.val); got != tc.want {
			t.Errorf("%s %s %s = %v, want %v", tc.v, tc.op, tc.val, got, tc.want)
		}
	}
}

func TestFltViewFlattenAndLabels(t *testing.T) {
	raw := []interface{}{"a", "", nil, []interface{}{1.5, []interface{}{true}}, map[string]interface{}{"k": "v"}}
	if got := strings.Join(fltViewFlatten(raw), "|"); got != `a|1.5|true|{"k":"v"}` {
		t.Errorf("flatten = %q", got)
	}
	if got := fltViewFlatten(nil); len(got) != 0 {
		t.Errorf("flatten(nil) = %v", got)
	}
	if got := fltViewFlatten(""); len(got) != 0 {
		t.Errorf(`flatten("") = %v`, got)
	}
	// labels do not spread a list in the list
	if got := strings.Join(fltViewLabels(raw), "|"); got != `a|[1.5,[true]]|{"k":"v"}` {
		t.Errorf("labels = %q", got)
	}
	if got := fltViewLabels("2026-01-01"); len(got) != 1 || got[0] != "2026-01-01" {
		t.Errorf("labels of one value = %v", got)
	}
	if fltViewText(nil) != "" || fltViewText(7.0) != "7" {
		t.Error("valueToText of nothing is empty, of a number its text")
	}
}

func TestFltViewMultiValues(t *testing.T) {
	tests := map[string]string{
		`["a",{"option":"b"},{"x":1},2,null]`: "a|b|[object Object]|2|null",
		`5`:                                   "5",
		`x, z`:                                "x, z",
		``:                                    "",
	}
	for val, want := range tests {
		if got := strings.Join(fltViewMultiValues(val), "|"); got != want {
			t.Errorf("parseMultiSelectValue(%q) = %q, want %q", val, got, want)
		}
	}
}

func TestFltViewDateRange(t *testing.T) {
	tests := []struct{ val, from, to string }{
		{"", "", ""},
		{`{"from":"2026-01-01","to":"2026-01-31"}`, "2026-01-01", "2026-01-31"},
		{`{"from":"2026-01-01"}`, "2026-01-01", ""},
		{"2026-01-05", "2026-01-05", "2026-01-05"}, // not JSON: one day
		{`["2026-01-01"]`, "", ""},
		{`2026`, "", ""},
		{`{"from":0,"to":false}`, "", ""},
	}
	for _, tc := range tests {
		if from, to := fltViewDateRange(tc.val); from != tc.from || to != tc.to {
			t.Errorf("parseDateRangeValue(%q) = %q, %q; want %q, %q", tc.val, from, to, tc.from, tc.to)
		}
	}
}

func TestFltViewDay(t *testing.T) {
	kolkata := mustZone(t, "Asia/Kolkata")
	tests := []struct {
		text string
		loc  *time.Location
		want string
		ok   bool
	}{
		{" 2026-01-31 ", kolkata, "2026-01-31", true},
		{"2026-01-31T20:00:00Z", kolkata, "2026-02-01", true},
		{"2026-01-31T20:00:00.123+00:00", time.UTC, "2026-01-31", true},
		{"2026-01-31 20:00:00+05", time.UTC, "2026-01-31", true},
		{"2026-01-31T23:30", kolkata, "2026-01-31", true},
		{"2026-01-31 23:30:00", kolkata, "2026-01-31", true},
		{"Jan 31", time.UTC, "", false},
	}
	for _, tc := range tests {
		if got, ok := fltViewDay(tc.text, tc.loc); got != tc.want || ok != tc.ok {
			t.Errorf("dayOf(%q) = %q, %v; want %q, %v", tc.text, got, ok, tc.want, tc.ok)
		}
	}
	if fltFirstChars("2026-01-01T00:00", 10) != "2026-01-01" || fltFirstChars("2026", 10) != "2026" {
		t.Error("slice(0, 10)")
	}
}

func TestFltJSOrEmptyAndString(t *testing.T) {
	empties := []interface{}{nil, false, 0.0, math.NaN(), ""}
	for _, v := range empties {
		if got := fltJSOrEmpty(v); got != "" {
			t.Errorf("String(%v || '') = %q, want empty", v, got)
		}
	}
	if fltJSOrEmpty(true) != "true" || fltJSOrEmpty(2.5) != "2.5" || fltJSOrEmpty("x") != "x" || fltJSOrEmpty(map[string]interface{}{}) != "[object Object]" {
		t.Error("String(v || '') of a true value is String(v)")
	}
	tests := []struct {
		v    interface{}
		want string
	}{
		{nil, "null"},
		{"s", "s"},
		{false, "false"},
		{12.0, "12"},
		{json.Number("1.50"), "1.5"},
		{json.Number("abc"), "abc"},
		{[]interface{}{1.0, nil, "a"}, "1,,a"},
		{map[string]interface{}{"a": 1.0}, "[object Object]"},
		{7, "7"},
	}
	for _, tc := range tests {
		if got := fltJSString(tc.v); got != tc.want {
			t.Errorf("String(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestFltJSNumber(t *testing.T) {
	tests := []struct {
		n    float64
		want string
	}{
		{math.NaN(), "NaN"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
		{math.Copysign(0, -1), "0"},
		{1e21, "1e+21"},
		{1.5e-7, "1.5e-7"},
		{12.5, "12.5"},
		{100, "100"},
	}
	for _, tc := range tests {
		if got := fltJSNumber(tc.n); got != tc.want {
			t.Errorf("String(%v) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestFltWriteJSON(t *testing.T) {
	text := func(v interface{}) string {
		var b strings.Builder
		fltWriteJSON(&b, v)
		return b.String()
	}
	value := map[string]interface{}{
		"b":  []interface{}{1.0, true, nil, math.Inf(1), json.Number("2.50")},
		"a":  "q\"b\\c\b\f\n\r\t\x01é<",
		"10": 1.0, "2": 2.0, "01": 3.0, "4294967295": 4.0,
	}
	want := `{"2":2,"10":1,"01":3,"4294967295":4,"a":"q\"b\\c\b\f\n\r\t\u0001é<","b":[1,true,null,null,2.5]}`
	if got := text(value); got != want {
		t.Errorf("JSON.stringify =\n%s\nwant\n%s", got, want)
	}
	if got := text([]string{"x"}); got != `["x"]` {
		t.Errorf("a Go list = %s", got)
	}
	if got := text(make(chan int)); got != "null" {
		t.Errorf("a value that is not JSON = %s", got)
	}
}

func TestFltJSToNumber(t *testing.T) {
	tests := []struct {
		s    string
		want float64
		ok   bool
	}{
		{"", 0, false},
		{"   ", 0, true},
		{" 12 ", 12, true},
		{"Infinity", math.Inf(1), true},
		{"+Infinity", math.Inf(1), true},
		{"-Infinity", math.Inf(-1), true},
		{"0x1A", 26, true},
		{"0o17", 15, true},
		{"0b101", 5, true},
		{"0xZZ", 0, false},
		{"0x", 0, false},
		{"1e400", math.Inf(1), true},
		{".5", 0.5, true},
		{"-1.5e2", -150, true},
		{"0", 0, true},
		{"inf", 0, false},
		{"12abc", 0, false},
	}
	for _, tc := range tests {
		got, ok := fltJSToNumber(tc.s)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("Number(%q) = %v, %v; want %v, %v", tc.s, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAuxFieldInfo(t *testing.T) {
	customers := &exportTable{model: dto.ModelResponse{ID: uuid.New(), Title: "Customers"}}
	tags := dto.ColumnResponse{ID: uuid.New(), Title: "Tags", UIDT: "multiSelect",
		Meta: map[string]interface{}{"options": []interface{}{map[string]interface{}{"option": "A"}, "B"}}}
	files := dto.ColumnResponse{ID: uuid.New(), Title: "Files", UIDT: "attachment"}
	customers.columns = []dto.ColumnResponse{tags, files}
	byID := map[string]*exportTable{customers.model.ID.String(): customers}
	lookupOf := func(source string) dto.ColumnResponse {
		return dto.ColumnResponse{ID: uuid.New(), Title: "L", UIDT: uidtLookup, Meta: map[string]interface{}{"lookup_column_id": source}}
	}

	field, ok := auxFieldInfo(lookupOf(tags.ID.String()), byID)
	if !ok || field.LookupOf != "Customers.Tags" || field.LookupType != lookupAsMultiSelect || strings.Join(field.Options, ",") != "A,B" {
		t.Errorf("a lookup of a multi-select = %+v, %v", field, ok)
	}
	if _, ok := auxFieldInfo(lookupOf(files.ID.String()), byID); ok {
		t.Error("a lookup of an attachment is offered")
	}
	field, ok = auxFieldInfo(lookupOf("gone"), byID)
	if !ok || field.LookupOf != "" || field.LookupType != "" {
		t.Errorf("a lookup whose field is gone is offered as a plain lookup, got %+v, %v", field, ok)
	}

	link := dto.ColumnResponse{ID: uuid.New(), Title: "Customer", UIDT: uidtLinks,
		Meta: map[string]interface{}{"relation": map[string]interface{}{"with": customers.model.ID.String()}, "display_column_id": tags.ID.String()}}
	field, ok = auxFieldInfo(link, byID)
	if !ok || field.LinkedTable != "Customers" || field.LinkedTableID != customers.model.ID.String() || field.DisplayColumnID != tags.ID.String() {
		t.Errorf("a link = %+v, %v", field, ok)
	}
	link.Meta = map[string]interface{}{"relation": map[string]interface{}{"with": "gone"}}
	if field, ok = auxFieldInfo(link, byID); !ok || field.LinkedTable != "" {
		t.Errorf("a link to a table that is gone = %+v, %v", field, ok)
	}

	system := true
	if _, ok := auxFieldInfo(dto.ColumnResponse{ID: uuid.New(), UIDT: "text", System: &system}, byID); ok {
		t.Error("a system field is offered")
	}
}
