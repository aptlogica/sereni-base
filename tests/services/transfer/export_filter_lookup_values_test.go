package transfer_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// How a lookup filter reads the values of a lookup and of a condition, step by step as the table view does in the
// browser. Each case gives both orders the same lookup value and exports them with one condition, so a value either
// keeps both orders or none.

type valueCase struct {
	name    string
	raw     interface{}
	op, val string
	want    bool
}

func (l *typedLookup) checkValues(t *testing.T, zone string, cases []valueCase) {
	t.Helper()
	for _, tc := range cases {
		if got := l.matches(t, zone, tc.raw, tc.op, tc.val); got != tc.want {
			t.Errorf("%s: %#v %s %q = %v, want %v", tc.name, tc.raw, tc.op, tc.val, got, tc.want)
		}
	}
}

// list is a lookup cell of the given values
func list(values ...interface{}) []interface{} { return values }

// The type a lookup is filtered as comes from the type of the field it shows; an attachment, a file or a date time
// cannot be filtered, and any other field is a list of texts.
func TestExportLookupFilterTypeOfEachField(t *testing.T) {
	typed := map[string]string{
		"date": "date", "time": "time", "percent": "percent", "multiSelect": "multiSelect", "dropdown": "multiSelect",
		"user": "user", "createdBy": "user", "lastModifiedBy": "user", "json": "json", "text": "", "decimal": "",
	}
	for uidt, want := range typed {
		l := seedTypedLookup(t, uidt, nil, nil, nil)
		f := l.field(t)
		if f.ID == "" || f.LookupType != want {
			t.Errorf("a lookup of a %s: field %+v, want lookup_type %q", uidt, f, want)
		}
	}
	for _, uidt := range []string{"DateTime", "attachment", "file"} {
		if f := seedTypedLookup(t, uidt, nil, nil, nil).field(t); f.ID != "" {
			t.Errorf("a lookup of a %s is offered: %+v", uidt, f)
		}
	}
}

// A lookup whose field is gone is offered as a plain lookup and is compared as a list of texts.
func TestExportLookupFilterWhoseFieldIsGone(t *testing.T) {
	l := seedTypedLookup(t, "percent", nil, nil, nil)
	for i, c := range l.c.db.columns[l.c.orders] {
		if c.ID.String() == l.lookupID {
			l.c.db.columns[l.c.orders][i].Meta["lookup_column_id"] = "gone"
		}
	}
	if f := l.field(t); f.ID == "" || f.LookupOf != "" || f.LookupType != "" {
		t.Errorf("field = %+v, want a plain lookup", f)
	}
	if err := l.validate("contains any of", `["acme"]`); err != nil {
		t.Errorf("the list operators are refused: %v", err)
	}
	if l.validate("range", `{"from":"2026-01-01"}`) == nil {
		t.Error("a range is not refused")
	}
	l.checkValues(t, "", []valueCase{{"texts, without case", list("Acme"), "contains any of", `["acme"]`, true}})
}

// The lookup is read through the field it shows also when its id is written as an export reference; a decimal is
// compared as the lookup shows it, an attachment as texts, a percent as numbers, and a range by days in any lookup.
func TestExportLookupFilterBySourceField(t *testing.T) {
	l := seedTypedLookup(t, "decimal", map[string]interface{}{"precision": "1.0"}, nil, nil)
	for i, c := range l.c.db.columns[l.c.orders] {
		if c.ID.String() == l.lookupID {
			src := l.c.db.columns[l.c.orders][i].Meta["lookup_column_id"].(string)
			l.c.db.columns[l.c.orders][i].Meta["lookup_column_id"] = dto.BaseExportRefPrefix + src
		}
	}
	l.checkValues(t, "", []valueCase{{"decimal as shown", list(73.09), "is equal", `["73.1"]`, true}})

	seedTypedLookup(t, "attachment", nil, nil, nil).checkValues(t, "", []valueCase{
		{"attachment as texts", list("a.png"), "is not empty", "", true},
	})
	p := seedTypedLookup(t, "percent", nil, nil, nil)
	p.checkValues(t, "", []valueCase{{"percent as numbers", list(50.0), "greater than", "40", true}})
	p.checkValues(t, "Asia/Kolkata", []valueCase{
		{"range by the day in the browser's zone", list("2026-01-31T20:00:00Z"), "range", `{"from":"2026-02-01"}`, true},
	})
}

// A time is compared by the time of day it is, in 24 hours or with AM / PM; a value that is not a time is equal only to
// the same text and is neither before nor after a time.
func TestExportLookupFilterTimesOfDay(t *testing.T) {
	l := seedTypedLookup(t, "time", nil, nil, nil)
	l.checkValues(t, "", []valueCase{
		{"leading zero", list("09:00"), "is equal", "9:00", true},
		{"seconds and spaces", list(" 9:05:07 "), "is equal", "09:05:07", true},
		{"midnight", list("12:00 AM"), "is equal", "00:00", true},
		{"noon", list("12:30 pm"), "is equal", "12:30", true},
		{"afternoon", list("1:30 PM"), "is equal", "13:30", true},
		{"13 PM", list("13:00 PM"), "before", "23:59", false},
		{"0 AM", list("0:10 AM"), "before", "23:59", false},
		{"hour 24", list("24:00"), "after", "00:00", false},
		{"minute 60", list("10:60"), "before", "23:59", false},
		{"second 60", list("10:00:60"), "before", "23:59", false},
		{"no minutes", list("10"), "before", "23:59", false},
		{"no value", list(""), "before", "23:59", false},
		{"text equal", list("soon"), "is equal", "soon", true},
		{"text not equal", list("soon"), "is not equal", "soon", false},
		{"text before", list("soon"), "before", "10:00", false},
		{"not an operator of a time", list("10:00"), "contains", "x", true},
	})
}

// Each condition has the time zone of the browser: UTC when it names none or one that is not known, a known one with
// spaces around it is read, and conditions with the same zone agree.
func TestExportLookupFilterTimeZones(t *testing.T) {
	l := seedTypedLookup(t, "date", nil, nil, nil)
	l.set(list("2026-01-31T20:00:00Z"), list("2026-01-31T20:00:00Z"))
	feb1 := `{"from":"2026-02-01"}`
	if got := l.countIn(t, "Mars/Olympus", "range", feb1); got != 0 {
		t.Errorf("an unknown zone is UTC: %d orders, want 0", got)
	}
	if got := l.countIn(t, "", "range", feb1); got != 0 {
		t.Errorf("no zone is UTC: %d orders, want 0", got)
	}
	got := l.countWhere(t,
		dto.ExportFilterCondition{Operator: "range", Value: feb1, TimeZone: "Asia/Kolkata"},
		dto.ExportFilterCondition{Operator: "range", Value: feb1, TimeZone: " Asia/Kolkata ", Logic: "AND"},
		dto.ExportFilterCondition{Operator: "range", Value: `{"from":"2026-01-31"}`, TimeZone: "Mars/Olympus", Logic: "AND"})
	if got != 2 {
		t.Errorf("two conditions in Kolkata and one in UTC: %d orders, want 2", got)
	}
}

// A typed lookup matches when any of its values does; "is not equal" and "does not contain" when none does; a lookup
// with no values is empty.
func TestExportLookupFilterAnyValue(t *testing.T) {
	seedTypedLookup(t, "percent", nil, nil, nil).checkValues(t, "", []valueCase{
		{"empty", list(), "is empty", "", true},
		{"one of the values", list(10.0, 50.0), "greater than", "40", true},
		{"none of the values", list(10.0, 20.0), "greater than", "40", false},
		{"not equal: one is equal", list(10.0, 50.0), "is not equal", "50", false},
		{"not equal: none is equal", list(10.0, 20.0), "is not equal", "50", true},
		{"no values, negative", nil, "is not equal", "50", true},
	})
	seedTypedLookup(t, "json", nil, nil, nil).checkValues(t, "", []valueCase{
		{"blank values are no values", list("", nil), "is not empty", "", false},
		{"no values, positive", nil, "contains", "a", false},
		{"contains, without case", list("hello"), "contains", "HEL", true},
		{"does not contain: one does", list("hello", "bye"), "does not contain", "bye", false},
	})
	seedTypedLookup(t, "user", nil, nil, nil).checkValues(t, "", []valueCase{
		{"users in one value", list("u1, u2"), "is equal", "u2", true},
		{"no user chosen", list("u1"), "is equal", " , ", true},
		{"not equal: not chosen", list("u1"), "is not equal", "u2", true},
		{"not equal: chosen", list("u1"), "is not equal", "u1", false},
	})
	seedTypedLookup(t, "date", nil, nil, nil).checkValues(t, "", []valueCase{
		{"a date takes only a range", list("2026-01-01"), "is equal", "2030-01-01", true},
	})
}

// A multi-select lookup is one multi-select value: "is equal" needs the same options, "contains any of" one of them.
func TestExportLookupFilterMultiSelectOperators(t *testing.T) {
	xy := list("x", "y")
	seedTypedLookup(t, "multiSelect", nil, nil, nil).checkValues(t, "", []valueCase{
		{"equal in any order", xy, "is equal", `["y","x"]`, true},
		{"equal needs every option", xy, "is equal", `["x"]`, false},
		{"not equal", xy, "is not equal", `["x"]`, true},
		{"not equal to the same", xy, "is not equal", `["x","y"]`, false},
		{"any of", xy, "contains any of", `["z","y"]`, true},
		{"none of", xy, "does not contains any of", `["z"]`, true},
		{"none of: one is", xy, "does not contain any of", `["x"]`, false},
		{"not an operator of a multi-select", xy, "contains", `["x"]`, true},
	})
}

// The options of a condition are read as the browser reads them: a JSON list is its items ({"option": A} is A, other
// items as String(item)), any other text is one option, no text no option.
func TestExportLookupFilterConditionOptions(t *testing.T) {
	many := `["a",{"option":"b"},{"x":1},2,null]`
	seedTypedLookup(t, "multiSelect", nil, nil, nil).checkValues(t, "", []valueCase{
		{"an option as text", list("a"), "contains any of", many, true},
		{"an option as an object", list("b"), "contains any of", many, true},
		{"another object", list("[object Object]"), "contains any of", many, true},
		{"a number", list(2.0), "contains any of", many, true},
		{"null", list("null"), "contains any of", many, true},
		{"a list in the list", list("1,,a"), "contains any of", `[[1,null,"a"]]`, true},
		{"false", list("false"), "contains any of", `[false]`, true},
		{"JSON that is not a list", list("5"), "contains any of", `5`, true},
		{"text is one option", list("x, z"), "contains any of", "x, z", true},
		{"text is not split", list("x"), "contains any of", "x, z", false},
		{"no text", list("x"), "contains any of", "", false},
	})
}

// A percent is compared as numbers read as JavaScript Number reads them; a value that is not a number matches nothing.
func TestExportLookupFilterNumbers(t *testing.T) {
	seedTypedLookup(t, "percent", nil, nil, nil).checkValues(t, "", []valueCase{
		{"5 is 5.0", list("5"), "is equal", "5.0", true},
		{"not equal", list("5"), "is not equal", "5", false},
		{"greater", list("5"), "greater than", "4", true},
		{"less", list("5"), "less than", "4", false},
		{"greater or equal", list("5"), "greater than or equal", "5", true},
		{"less or equal", list("5"), "less than or equal", "4", false},
		{"not an operator of a number", list("5"), "contains", "4", true},
		{"not a number", list("abc"), "is equal", "5", false},
		{"no number in the condition", list("5"), "is equal", "", false},
		{"blank text is 0", list("   "), "is equal", "0", true},
		{"spaces", list(" 12 "), "is equal", "12", true},
		{"Infinity", list("Infinity"), "greater than", "1e308", true},
		{"+Infinity", list("+Infinity"), "greater than", "1e308", true},
		{"-Infinity", list("-Infinity"), "less than", "-1e308", true},
		{"hex", list("0x1A"), "is equal", "26", true},
		{"octal", list("0o17"), "is equal", "15", true},
		{"binary", list("0b101"), "is equal", "5", true},
		{"bad hex", list("0xZZ"), "greater than", "-1", false},
		{"0x alone", list("0x"), "greater than", "-1", false},
		{"too big", list("1e400"), "greater than", "1e308", true},
		{"no leading digit", list(".5"), "is equal", "0.5", true},
		{"exponent", list("-1.5e2"), "is equal", "-150", true},
		{"zero", list("0"), "is equal", "0", true},
		{"inf is not a number", list("inf"), "greater than", "-1", false},
		{"trailing text", list("12abc"), "is equal", "12", false},
		{"a number value", list(json.Number("1.50")), "is equal", "1.5", true},
		{"an int value", list(7), "is equal", "7", true},
	})
}

// A JSON lookup is compared as the text the browser shows: a list in the list is spread, a blank or missing value is
// left out, an object is its JSON text, a number is written as JavaScript writes it.
func TestExportLookupFilterValuesAsText(t *testing.T) {
	nested := list("a", "", nil, list(1.5, list(true)), map[string]interface{}{"k": "v"})
	seedTypedLookup(t, "json", nil, nil, nil).checkValues(t, "", []valueCase{
		{"a list in the list is spread", nested, "is equal", "1.5", true},
		{"deeper", nested, "is equal", "true", true},
		{"an object", nested, "is equal", `{"k":"v"}`, true},
		{"a value of the list", nested, "is not equal", "a", false},
		{"NaN", list(math.NaN()), "is equal", "NaN", true},
		{"Infinity", list(math.Inf(1)), "is equal", "Infinity", true},
		{"-Infinity", list(math.Inf(-1)), "is equal", "-Infinity", true},
		{"-0", list(math.Copysign(0, -1)), "is equal", "0", true},
		{"big", list(1e21), "is equal", "1e+21", true},
		{"small", list(1.5e-7), "is equal", "1.5e-7", true},
		{"decimal", list(12.5), "is equal", "12.5", true},
		{"whole", list(100.0), "is equal", "100", true},
		{"false", list(false), "is equal", "false", true},
		{"a number that is not one", list(json.Number("abc")), "is equal", "abc", true},
	})
}

// An object is written as JSON.stringify writes it: keys that are array indexes first in number order, then the others
// in order, strings escaped as JavaScript escapes them, NaN and Infinity as null.
func TestExportLookupFilterJSONText(t *testing.T) {
	value := map[string]interface{}{
		"b":  list(1.0, true, nil, math.Inf(1), json.Number("2.50")),
		"a":  "q\"b\\c\b\f\n\r\t\x01é<",
		"10": 1.0, "2": 2.0, "01": 3.0, "4294967295": 4.0,
	}
	want := `{"2":2,"10":1,"01":3,"4294967295":4,"a":"q\"b\\c\b\f\n\r\t\u0001é<","b":[1,true,null,null,2.5]}`
	seedTypedLookup(t, "json", nil, nil, nil).checkValues(t, "", []valueCase{
		{"key order and escapes", list(value), "is equal", want, true},
		{"a Go list", list(map[string]interface{}{"l": []string{"x"}}), "is equal", `{"l":["x"]}`, true},
		{"a value that is not JSON", list(map[string]interface{}{"c": func() {}}), "is equal", `{"c":null}`, true},
	})
}

// A range keeps an order when one value of its lookup is a day in it: no start keeps every order, a blank end is the
// start day, the ends are cut to their days, and a value is not spread further than the lookup's own list.
func TestExportLookupFilterRanges(t *testing.T) {
	seedTypedLookup(t, "date", nil, nil, nil).checkValues(t, "", []valueCase{
		{"no start", list("1999-01-01"), "range", `{"from":"","to":""}`, true},
		{"blank text", list("1999-01-01"), "range", ``, true},
		{"a list", list("1999-01-01"), "range", `["2026-01-01"]`, true},
		{"a number", list("1999-01-01"), "range", `2026`, true},
		{"false ends", list("1999-01-01"), "range", `{"from":0,"to":false}`, true},
		{"an end that is not a day", list("1999-01-01"), "range", `{"from":true}`, false},
		{"an object end", list("1999-01-01"), "range", `{"from":{}}`, false},
		{"start and end", list("2026-01-20"), "range", `{"from":"2026-01-01","to":"2026-01-31"}`, true},
		{"blank end is the start day", list("2026-01-02"), "range", `{"from":"2026-01-01"}`, false},
		{"not JSON is one day", list("2026-01-05"), "range", "2026-01-05", true},
		{"values that are not days", list("x", nil, "2026-01-10"), "range", `{"from":"2026-01-10"}`, true},
		{"one value, not a list", "2026-01-15", "range", `{"from":"2026-01-01T00:00:00","to":"2026-01-31T23:59:59"}`, true},
		{"not a date", list("not a date"), "range", `{"from":"2026-01-01","to":"2026-12-31"}`, false},
		{"a list is not spread", list(list("2026-01-01")), "range", `{"from":"2026-01-01"}`, false},
	})
}

// A date time is the day it falls on in the browser's time zone; one without a zone is a time in that zone, and a date
// alone is its day.
func TestExportLookupFilterDays(t *testing.T) {
	l := seedTypedLookup(t, "date", nil, nil, nil)
	l.checkValues(t, "Asia/Kolkata", []valueCase{
		{"a date with spaces", list(" 2026-01-31 "), "range", `{"from":"2026-01-31"}`, true},
		{"UTC evening is the next day", list("2026-01-31T20:00:00Z"), "range", `{"from":"2026-02-01"}`, true},
		{"no zone, T", list("2026-01-31T23:30"), "range", `{"from":"2026-01-31"}`, true},
		{"no zone, space", list("2026-01-31 23:30:00"), "range", `{"from":"2026-01-31"}`, true},
		{"not a date", list("Jan 31"), "range", `{"from":"2026-01-31"}`, false},
	})
	l.checkValues(t, "UTC", []valueCase{
		{"fraction and offset", list("2026-01-31T20:00:00.123+00:00"), "range", `{"from":"2026-01-31"}`, true},
		{"short offset", list("2026-01-31 20:00:00+05"), "range", `{"from":"2026-01-31"}`, true},
	})
}

// The fields offered for a filter: a lookup names what it shows and gets the options of a multi-select, a link names
// the table it points at and the column it shows, and a system field is not offered.
func TestExportLookupFilterFieldInfo(t *testing.T) {
	options := map[string]interface{}{"options": []interface{}{map[string]interface{}{"option": "A"}, "B"}}
	l := seedTypedLookup(t, "multiSelect", options, nil, nil)
	if f := l.field(t); f.LookupOf != "Customers.Source" || f.LookupType != "multiSelect" || strings.Join(f.Options, ",") != "A,B" {
		t.Errorf("a lookup of a multi-select = %+v", f)
	}

	ctx := context.Background()
	fieldOf := func(id string) (dto.ExportFieldInfo, bool) {
		deps, err := l.svc.svc.ExportDependencies(ctx, "s", l.c.baseID, false)
		must(t, err)
		for _, tbl := range deps.Tables {
			for _, f := range tbl.Fields {
				if f.ID == id {
					return f, true
				}
			}
		}
		return dto.ExportFieldInfo{}, false
	}
	cols := l.c.db.columns[l.c.orders]
	link := -1
	for i := range cols {
		if rel, _ := cols[i].Meta["relation"].(map[string]interface{}); cols[i].UIDT == "links" && rel["with"] == l.c.customers {
			link = i
		}
	}
	if link < 0 {
		t.Skip("the test database has no link of Orders to Customers")
	}
	cols[link].Meta["display_column_id"] = "name-column"
	if f, ok := fieldOf(cols[link].ID.String()); !ok || f.LinkedTable != "Customers" || f.LinkedTableID != l.c.customers || f.DisplayColumnID != "name-column" {
		t.Errorf("a link = %+v, %v", f, ok)
	}
	cols[link].Meta["relation"] = map[string]interface{}{"with": "gone"}
	if f, ok := fieldOf(cols[link].ID.String()); !ok || f.LinkedTable != "" {
		t.Errorf("a link to a table that is gone = %+v, %v", f, ok)
	}

	system := true
	cols[link].System = &system
	if f, ok := fieldOf(cols[link].ID.String()); ok {
		t.Errorf("a system field is offered: %+v", f)
	}
}
