package transfer_test

import (
	"context"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/google/uuid"
)

// typedLookup is the CRM base where the "Customer name" lookup of Orders shows a new field of Customers of one type,
// and each of the two orders holds the given lookup value.
type typedLookup struct {
	c          *crm
	svc        *transferSvc
	lookupID   string
	lookupName string
}

func seedTypedLookup(t *testing.T, uidt string, meta map[string]interface{}, values ...interface{}) *typedLookup {
	t.Helper()
	c := seedCRM(t)
	source, err := c.db.AddColumn(context.Background(), "s", dto.AddColumnRequest{ModelID: uuid.MustParse(c.customers), BaseID: uuid.MustParse(c.baseID),
		Title: "Source", UIDT: uidt, Meta: meta})
	must(t, err)
	cols := c.db.columns[c.orders]
	linkID := ""
	for i := range cols {
		if rel, _ := cols[i].Meta["relation"].(map[string]interface{}); cols[i].UIDT == "links" && rel["with"] == c.customers {
			linkID = cols[i].ID.String()
		}
	}
	if linkID == "" {
		t.Skip("the test database has no link of Orders to Customers")
	}
	lookupName := ""
	for i := range cols {
		if cols[i].Title == "Customer name" {
			cols[i].Meta["lookup_column_id"] = source.ID.String()
			cols[i].Meta["link_column_id"] = linkID
			lookupName = cols[i].ColumnName
		}
	}
	for i, row := range c.db.rows[c.orders] {
		row[lookupName] = values[i]
	}
	return &typedLookup{c: c, svc: newService(c.db), lookupID: columnID(t, c, c.orders, "Customer name"), lookupName: lookupName}
}

// count exports the orders with one condition on the lookup and returns how many stay. tables are the tables exported
// (all when empty).
func (l *typedLookup) count(t *testing.T, op, val string, tables ...string) int {
	t.Helper()
	return l.countIn(t, "", op, val, tables...)
}

// countIn is count with the time zone of the browser
func (l *typedLookup) countIn(t *testing.T, zone, op, val string, tables ...string) int {
	t.Helper()
	f, err := l.svc.svc.ExportBase(context.Background(), "s", l.c.baseID, dto.ExportBaseOptions{IncludeData: true, Tables: tables,
		Filters: map[string]dto.ExportTableFilter{"Orders": {Conditions: []dto.ExportFilterCondition{{Column: l.lookupID, Operator: op, Value: val, TimeZone: zone}}}}})
	must(t, err)
	return f.Data.RowCounts["t_orders"]
}

// set gives each order its lookup value
func (l *typedLookup) set(values ...interface{}) {
	for i, row := range l.c.db.rows[l.c.orders] {
		row[l.lookupName] = values[i]
	}
}

// countWhere exports the orders with the conditions on the lookup (joined with AND) and returns how many stay
func (l *typedLookup) countWhere(t *testing.T, conds ...dto.ExportFilterCondition) int {
	t.Helper()
	for i := range conds {
		conds[i].Column = l.lookupID
	}
	f, err := l.svc.svc.ExportBase(context.Background(), "s", l.c.baseID, dto.ExportBaseOptions{IncludeData: true,
		Filters: map[string]dto.ExportTableFilter{"Orders": {Conditions: conds}}})
	must(t, err)
	return f.Data.RowCounts["t_orders"]
}

// matches gives both orders the value raw and reports whether the condition keeps them, in the time zone zone
func (l *typedLookup) matches(t *testing.T, zone string, raw interface{}, op, val string) bool {
	t.Helper()
	l.set(raw, raw)
	switch n := l.countIn(t, zone, op, val); n {
	case 0:
		return false
	case 2:
		return true
	default:
		t.Fatalf("%v %s %s: %d of 2 orders with the same value stay", raw, op, val, n)
		return false
	}
}

func (l *typedLookup) validate(op, val string) error {
	return l.validateIn("", op, val)
}

func (l *typedLookup) validateIn(zone, op, val string) error {
	return l.svc.svc.ValidateExportFilters(context.Background(), "s", l.c.baseID, nil, map[string]dto.ExportTableFilter{
		"Orders": {Conditions: []dto.ExportFilterCondition{{Column: l.lookupID, Operator: op, Value: val, TimeZone: zone}}}})
}

func (l *typedLookup) field(t *testing.T) dto.ExportFieldInfo {
	t.Helper()
	deps, err := l.svc.svc.ExportDependencies(context.Background(), "s", l.c.baseID, false)
	must(t, err)
	for _, tbl := range deps.Tables {
		for _, f := range tbl.Fields {
			if f.ID == l.lookupID {
				return f
			}
		}
	}
	return dto.ExportFieldInfo{}
}

type lookupCase struct {
	op, val string
	want    int
}

func (l *typedLookup) check(t *testing.T, cases []lookupCase) {
	t.Helper()
	for _, tc := range cases {
		if got := l.count(t, tc.op, tc.val); got != tc.want {
			t.Errorf("%s %s: %d orders, want %d", tc.op, tc.val, got, tc.want)
		}
		if err := l.validate(tc.op, tc.val); err != nil {
			t.Errorf("%s %s is refused: %v", tc.op, tc.val, err)
		}
	}
}

// A lookup of a date is filtered by a range of days, like in a table view: an order matches when one of its dates is in it.
func TestExportRowFilterLookupOfADate(t *testing.T) {
	l := seedTypedLookup(t, "date", nil, []interface{}{"2026-01-10"}, []interface{}{"2026-02-10T08:00:00Z", "2026-03-01"})
	if f := l.field(t); f.LookupType != "date" {
		t.Fatalf("lookup_type = %q, want date", f.LookupType)
	}
	l.check(t, []lookupCase{
		{"range", `{"from":"2026-01-01","to":"2026-01-31"}`, 1},
		{"range", `{"from":"2026-03-01","to":""}`, 1},
		{"range", `{"from":"2026-02-10","to":"2026-02-10"}`, 1}, // the end day counts although the value has a time
		{"range", `{"from":"2026-01-01","to":"2026-03-31"}`, 2},
		{"range", `{"from":"2026-04-01","to":"2026-04-30"}`, 0},
		{"is not empty", "", 2},
	})
	// the table the lookup reads need not be exported
	if got := l.count(t, "range", `{"from":"2026-01-01","to":"2026-01-31"}`, "Orders"); got != 1 {
		t.Errorf("a date lookup of a table that is not exported: %d orders, want 1", got)
	}
	if l.validate("range", "not a date") == nil || l.validate("contains any of", `["2026-01-10"]`) == nil {
		t.Error("a date lookup takes only a range of dates")
	}
}

// A date time falls on the day it is in the browser's time zone, as in a table view; a date time without a zone is a
// time in that zone, and a date alone is that day everywhere.
func TestExportRowFilterLookupOfADateUsesTheBrowserTimeZone(t *testing.T) {
	l := seedTypedLookup(t, "date", nil, []interface{}{"2026-01-31T20:00:00Z"}, []interface{}{"2026-01-31T20:00:00", "2026-03-05"})
	jan31, feb1 := `{"from":"2026-01-31","to":""}`, `{"from":"2026-02-01","to":""}`
	if got := l.countIn(t, "Asia/Kolkata", "range", feb1); got != 1 {
		t.Errorf("20:00 UTC is 1 Feb in Kolkata: %d orders, want 1", got)
	}
	if got := l.countIn(t, "Asia/Kolkata", "range", jan31); got != 1 {
		t.Errorf("a date time without a zone stays on its day: %d orders, want 1", got)
	}
	if got := l.countIn(t, "America/New_York", "range", jan31); got != 2 {
		t.Errorf("20:00 UTC is 31 Jan in New York: %d orders, want 2", got)
	}
	if got := l.countIn(t, "Pacific/Kiritimati", "range", `{"from":"2026-03-05","to":""}`); got != 1 {
		t.Errorf("a date alone is its day in every zone: %d orders, want 1", got)
	}
	if l.validateIn("Asia/Kolkata", "range", feb1) != nil {
		t.Error("a known time zone is refused")
	}
	if l.validateIn("Mars/Olympus", "range", feb1) == nil {
		t.Error("an unknown time zone is not refused")
	}
}

// A lookup of a percent is compared as numbers: an order matches when one value does ("is not equal": when none is equal).
func TestExportRowFilterLookupOfAPercent(t *testing.T) {
	l := seedTypedLookup(t, "percent", nil, []interface{}{10.0}, []interface{}{50.0, 80.0})
	if f := l.field(t); f.LookupType != "percent" {
		t.Fatalf("lookup_type = %q, want percent", f.LookupType)
	}
	l.check(t, []lookupCase{
		{"greater than", "40", 1},
		{"is equal", "50", 1},
		{"is not equal", "50", 1},
		{"less than", "100", 2},
		{"less than or equal", "10", 1},
	})
	if l.validate("greater than", "a lot") == nil {
		t.Error("a percent lookup takes only a number")
	}
}

// A lookup of a time is compared by the time each value is, as in a table view: an order matches when one value
// does ("is not equal": when none is equal).
func TestExportRowFilterLookupOfATime(t *testing.T) {
	l := seedTypedLookup(t, "time", nil, []interface{}{"09:00"}, []interface{}{"13:30", "18:45"})
	if f := l.field(t); f.LookupType != "time" {
		t.Fatalf("lookup_type = %q, want time", f.LookupType)
	}
	l.check(t, []lookupCase{
		{"before", "10:00", 1},
		{"after", "13:00", 1},
		{"after", "08:00", 2},
		{"is equal", "1:30 PM", 1},
		{"is not equal", "09:00", 1},
		{"is not equal", "13:30", 1},
		{"is not empty", "", 2},
	})
	if l.validate("contains", "09") == nil || l.validate("range", `{"from":"2026-01-01"}`) == nil {
		t.Error("a time lookup takes only the operators of a time")
	}
}

// A lookup of a multi-select is one multi-select value of all the options it shows (a list in the list is spread).
// As in a table view, "is equal" needs as many values as options, so an option shown twice is not equal to it once.
func TestExportRowFilterLookupOfAMultiSelect(t *testing.T) {
	options := map[string]interface{}{"options": []interface{}{map[string]interface{}{"option": "x"}, map[string]interface{}{"option": "y"}, map[string]interface{}{"option": "z"}}}
	l := seedTypedLookup(t, "multiSelect", options,
		[]interface{}{[]interface{}{"x", "y"}},
		[]interface{}{[]interface{}{"z"}, []interface{}{"x"}, "x"})
	f := l.field(t)
	if f.LookupType != "multiSelect" || len(f.Options) != 3 {
		t.Fatalf("field = %+v, want lookup_type multiSelect and the options of the field it shows", f)
	}
	l.check(t, []lookupCase{
		{"contains any of", `["y"]`, 1},
		{"contains any of", `["x"]`, 2},
		{"is equal", `["x","y"]`, 1},
		{"is equal", `["x","z"]`, 0}, // z, x, x: three values
		{"is equal", `["z","x","x"]`, 1},
		{"does not contains any of", `["z"]`, 1},
		{"contains any of", `[{"option":"y"}]`, 1}, // a condition option written as an object
		{"contains any of", "x, z", 0},             // text that is not a JSON list is one option: "x, z"
	})
}

// A lookup of a user matches when one of its users is chosen; the users are ids separated by commas.
func TestExportRowFilterLookupOfAUser(t *testing.T) {
	l := seedTypedLookup(t, "user", nil, []interface{}{"u1"}, []interface{}{"u2", "u3"})
	if f := l.field(t); f.LookupType != "user" {
		t.Fatalf("lookup_type = %q, want user", f.LookupType)
	}
	l.check(t, []lookupCase{
		{"is equal", "u2", 1},
		{"is equal", "u1, u3", 2},
		{"is not equal", "u1", 1},
	})
	if l.validate("contains", "u1") == nil {
		t.Error("a user lookup takes only is equal / is not equal")
	}
}

// A JSON value is compared as the text JSON.stringify gives in the browser: keys that are numbers first, then the
// others in order, no spaces, < and > as they are.
func TestExportRowFilterLookupOfJSONIsTheTextOfTheBrowser(t *testing.T) {
	value := map[string]interface{}{"b": 1.0, "a": "x<y", "10": true, "2": nil, "n": 1e21, "s": "line\nbreak"}
	l := seedTypedLookup(t, "json", nil, []interface{}{value}, []interface{}{})
	l.check(t, []lookupCase{
		{"is equal", `{"2":null,"10":true,"a":"x<y","b":1,"n":1e+21,"s":"line\nbreak"}`, 1},
		{"is empty", "", 1},
	})
}

// A lookup of a JSON field is compared by its JSON text, like a text field.
func TestExportRowFilterLookupOfJSON(t *testing.T) {
	l := seedTypedLookup(t, "json", nil, []interface{}{map[string]interface{}{"a": 1.0}}, []interface{}{`{"b":"Hello"}`})
	if f := l.field(t); f.LookupType != "json" {
		t.Fatalf("lookup_type = %q, want json", f.LookupType)
	}
	l.check(t, []lookupCase{
		{"contains", "hello", 1},
		{"contains", `"a"`, 1},
		{"does not contain", "hello", 1},
	})
}

// A lookup of an attachment or a date time cannot be filtered, as in a table view: it is not offered and a condition
// on it is refused.
func TestExportRowFilterLookupThatCannotBeFiltered(t *testing.T) {
	for _, uidt := range []string{"attachment", "datetime"} {
		l := seedTypedLookup(t, uidt, nil, []interface{}{}, []interface{}{})
		if f := l.field(t); f.ID != "" {
			t.Errorf("a lookup of a %s is offered: %+v", uidt, f)
		}
		if l.validate("is not empty", "") == nil {
			t.Errorf("a condition on a lookup of a %s is not refused", uidt)
		}
		if l.validate("range", `{"from":"2026-01-01"}`) == nil {
			t.Errorf("a range on a lookup of a %s is not refused", uidt)
		}
	}
}

// A lookup of any other field is still compared as a list of texts.
func TestExportRowFilterLookupOfTextKeepsTheListOperators(t *testing.T) {
	l := seedTypedLookup(t, "text", nil, []interface{}{"Acme"}, []interface{}{"Globex"})
	if f := l.field(t); f.LookupType != "" {
		t.Fatalf("lookup_type = %q, want none", f.LookupType)
	}
	l.check(t, []lookupCase{{"contains any of", `["acme"]`, 1}})
	if l.validate("range", `{"from":"2026-01-01"}`) == nil {
		t.Error("a text lookup takes no range")
	}
}
