package transfer_test

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// filterFixture is one table with a field of each type a row filter treats differently, and four rows.
type filterFixture struct {
	svc     *transferSvc
	baseID  string
	columns map[string]string // field title -> column id
}

func seedFilterFixture(t *testing.T) *filterFixture {
	t.Helper()
	ctx := context.Background()
	db := newFakeDB()
	base, _ := db.CreateBaseWithoutTable(ctx, dto.CreateBaseRequest{Title: "Filters", WorkspaceID: workspace}, "s", "u")
	tbl, _ := db.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{BaseID: base.ID.String(), Title: "Items", OrderIndex: 1}, "s")
	opts := func(names ...string) map[string]interface{} {
		list := []interface{}{}
		for _, n := range names {
			list = append(list, map[string]interface{}{"option": n})
		}
		return map[string]interface{}{"options": list}
	}
	cols := map[string]string{}
	for i, c := range []dto.AddColumnRequest{
		{Title: "Name", UIDT: "text"}, {Title: "Qty", UIDT: "number"}, {Title: "Done", UIDT: "boolean"},
		{Title: "Due", UIDT: "date"}, {Title: "At", UIDT: "time"},
		{Title: "Kind", UIDT: "select", Meta: opts("A", "B", "C")}, {Title: "Tags", UIDT: "multiSelect", Meta: opts("x", "y", "z")},
	} {
		c.ModelID, c.BaseID, c.OrderIndex = tbl.Model.ID, base.ID, ptr(float64(i+1))
		col, err := db.AddColumn(ctx, "s", c)
		must(t, err)
		cols[c.Title] = col.ID.String()
	}
	m := tbl.Model.ID.String()
	db.addRow(m, "", map[string]interface{}{"Name": "one", "Qty": 10.0, "Done": true, "Due": "2026-01-10", "At": "09:00", "Kind": "A", "Tags": []interface{}{"x", "y"}})
	db.addRow(m, "", map[string]interface{}{"Name": "two", "Qty": 20.0, "Done": false, "Due": "2026-02-10T08:00:00Z", "At": "13:30", "Kind": "B", "Tags": `["z"]`})
	db.addRow(m, "", map[string]interface{}{"Name": "three", "Qty": 30.0, "Done": "true", "Due": "2026-03-10 10:00:00", "At": "18:45", "Kind": "C", "Tags": "x, z"})
	db.addRow(m, "", map[string]interface{}{"Name": "four", "Qty": "oops", "Done": nil, "Due": "not a date", "At": "", "Kind": nil, "Tags": []interface{}{}})
	return &filterFixture{svc: newService(db), baseID: base.ID.String(), columns: cols}
}

// names exports the table with one condition and returns the names of the rows that stay.
func (f *filterFixture) names(t *testing.T, field, op, value string) string {
	t.Helper()
	got := f.namesOf(t, dto.ExportFilterCondition{Column: f.columns[field], Operator: op, Value: value})
	return got
}

func (f *filterFixture) namesOf(t *testing.T, conds ...dto.ExportFilterCondition) string {
	t.Helper()
	file, err := f.svc.svc.ExportBase(context.Background(), "s", f.baseID, dto.ExportBaseOptions{IncludeData: true,
		Filters: map[string]dto.ExportTableFilter{"Items": {Conditions: conds}}})
	must(t, err)
	tbl := file.Schema.Tables[0]
	nameKey := ""
	for _, fd := range tbl.Fields {
		if fd.Title == "Name" {
			nameKey = fd.Key
		}
	}
	var out []string
	for _, r := range file.Data.Tables[tbl.Key].Rows {
		out = append(out, r.Values[nameKey].(string))
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// Every field type is compared the way the filter builder of a table view compares it.
func TestExportRowFilterByFieldType(t *testing.T) {
	f := seedFilterFixture(t)
	for _, tc := range []struct{ field, op, value, want string }{
		// empty and not empty, for text, a list, and a missing value
		{"Kind", "is empty", "", "four"},
		{"Tags", "is empty", "", "four"},
		{"At", "is not empty", "", "one,three,two"},
		// number: a value that is not a number never matches
		{"Qty", "is equal", "20", "two"},
		{"Qty", "is not equal", "20", "one,three"},
		{"Qty", "less than", "20", "one"},
		{"Qty", "less than or equal", "20", "one,two"},
		{"Qty", "greater than", "20", "three"},
		{"Qty", "greater than or equal", "20", "three,two"},
		{"Qty", "is equal", "abc", ""},
		// boolean: true, "true" and 1 count as checked
		{"Done", "is checked", "", "one,three"},
		{"Done", "is not checked", "", "four,two"},
		// date: several layouts, an unreadable date never matches
		{"Due", "is equal", "2026-01-10", "one"},
		{"Due", "is not equal", "2026-01-10", "three,two"},
		{"Due", "before", "2026-02-20", "one,two"},
		{"Due", "after", "2026-02-20", "three"},
		{"Due", "before", "nope", ""},
		// time of day: the text order is the time order
		{"At", "is equal", "13:30", "two"},
		{"At", "is not equal", "13:30", "four,one,three"},
		{"At", "before", "13:30", "four,one"},
		{"At", "after", "13:30", "three"},
		// select
		{"Kind", "is equal", "B", "two"},
		{"Kind", "is not equal", "B", "four,one,three"},
		{"Kind", "contains any of", "A, C", "one,three"},
		{"Kind", "does not contain any of", "A, C", "four,two"},
		// multi select: a list, a JSON list in text, and plain text with commas
		{"Tags", "is equal", "z, x", "three"},
		{"Tags", "is not equal", "z, x", "four,one,two"},
		{"Tags", "contains any of", "z", "three,two"},
		{"Tags", "does not contain any of", "z", "four,one"},
		// text: an operator the type does not offer does not filter
		{"Name", "contains", "T", "three,two"},
		{"Name", "does not contain", "T", "four,one"},
		{"Name", "greater than", "x", "four,one,three,two"},
		{"Kind", "before", "x", "four,one,three,two"},
		{"Tags", "contains", "x", "four,one,three,two"},
	} {
		if got := f.names(t, tc.field, tc.op, tc.value); got != tc.want {
			t.Errorf("%s %s %q keeps %q, want %q", tc.field, tc.op, tc.value, got, tc.want)
		}
	}
}

// A condition on a field that is gone does not filter, and the logic of the first condition is ignored.
func TestExportRowFilterIgnoresAGoneFieldAndTheFirstLogic(t *testing.T) {
	f := seedFilterFixture(t)
	if got := f.namesOf(t, dto.ExportFilterCondition{Column: "00000000-0000-0000-0000-000000000000", Operator: "is equal", Value: "x"}); got != "four,one,three,two" {
		t.Fatalf("a gone field must not filter, got %q", got)
	}
	got := f.namesOf(t,
		dto.ExportFilterCondition{Column: f.columns["Qty"], Operator: "greater than", Value: "15", Logic: "OR"},
		dto.ExportFilterCondition{Column: f.columns["Kind"], Operator: "is equal", Value: "C", Logic: "and"})
	if got != "three" {
		t.Fatalf("got %q", got)
	}
}
