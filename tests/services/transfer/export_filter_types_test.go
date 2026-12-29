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
		// time of day: compared by the time it is, as in a table view; an empty time is neither before nor after
		{"At", "is equal", "13:30", "two"},
		{"At", "is equal", "1:30 PM", "two"},
		{"At", "is equal", "13:30:00", "two"},
		{"At", "is not equal", "13:30", "four,one,three"},
		{"At", "before", "13:30", "one"},
		{"At", "after", "13:30", "three"},
		{"At", "after", "9 o'clock", ""},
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

// A link is filtered by whether it has linked rows (is empty / is not empty) and by the text the link shows.
// In the CRM fixture Acme refers Globex (row 2); the self link has no display column set, so it shows the row id.
func TestExportRowFilterByLink(t *testing.T) {
	c := seedCRM(t)
	svc := newService(c.db)
	ctx := context.Background()
	referrals := columnID(t, c, c.customers, "Referrals")

	names := func(op, value string) string {
		file, err := svc.svc.ExportBase(ctx, "s", c.baseID, dto.ExportBaseOptions{IncludeData: true,
			Filters: map[string]dto.ExportTableFilter{"Customers": {Conditions: []dto.ExportFilterCondition{
				{Column: referrals, Operator: op, Value: value}}}}})
		must(t, err)
		var out []string
		for _, tbl := range file.Schema.Tables {
			if tbl.Title != "Customers" {
				continue
			}
			nameKey := ""
			for _, fd := range tbl.Fields {
				if fd.Title == "Name" {
					nameKey = fd.Key
				}
			}
			for _, r := range file.Data.Tables[tbl.Key].Rows {
				out = append(out, r.Values[nameKey].(string))
			}
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}

	cases := []struct{ op, value, want string }{
		{"is not empty", "", "Acme"},
		{"is empty", "", "Globex"},
		{"contains any of", `["2"]`, "Acme"},
		{"contains any of", `["1","2"]`, "Acme"},
		{"contains any of", `["nothing"]`, ""},
		{"does not contain any of", `["2"]`, "Globex"},
		{"does not contain any of", `["1","2"]`, "Globex"},
		{"does not contain any of", `["5"]`, "Acme,Globex"},
		{"is equal", `["2"]`, "Acme"},
		{"is equal", `["2","3"]`, ""},
		{"is not equal", `["2"]`, "Globex"},
		{"does not contains any of", `["2"]`, "Globex"}, // the spelling of the table view's filter builder
	}
	// the numbers in the cases stand for the first and second customer; the app sends their ids
	ids := strings.NewReplacer(`"1"`, `"`+cellText(c.db.rows[c.customers][0]["id"])+`"`, `"2"`, `"`+cellText(c.db.rows[c.customers][1]["id"])+`"`)
	for _, tc := range cases {
		if got := names(tc.op, ids.Replace(tc.value)); got != tc.want {
			t.Errorf("Referrals %s %q: got %q, want %q", tc.op, tc.value, got, tc.want)
		}
	}
}

// A link condition looks at the stored target table: another filter, a table that is not exported, and the csv way of
// exporting links (as text) do not change which rows match.
func TestExportRowFilterByLinkSeesTheStoredTargetTable(t *testing.T) {
	c := seedCRM(t)
	svc := newService(c.db)
	ctx := context.Background()
	orders := columnID(t, c, c.customers, "Orders")
	amount := columnID(t, c, c.orders, "Amount")
	byLink := dto.ExportTableFilter{Conditions: []dto.ExportFilterCondition{{Column: orders, Operator: "contains any of", Value: `["` + cellText(c.db.rows[c.orders][1]["id"]) + `"]`}}}

	customers := func(opts dto.ExportBaseOptions) (string, *dto.BaseExportFile) {
		opts.IncludeData = true
		file, err := svc.svc.ExportBase(ctx, "s", c.baseID, opts)
		must(t, err)
		var out []string
		for _, tbl := range file.Schema.Tables {
			if tbl.Title != "Customers" {
				continue
			}
			for _, fd := range tbl.Fields {
				if fd.Title != "Name" {
					continue
				}
				for _, r := range file.Data.Tables[tbl.Key].Rows {
					out = append(out, r.Values[fd.Key].(string))
				}
			}
		}
		sort.Strings(out)
		return strings.Join(out, ","), file
	}

	// Acme is linked to orders 1 and 2. Orders is filtered to Amount > 100, so order 2 is not in the file; Acme still
	// matches "2" because the condition reads the stored table.
	got, _ := customers(dto.ExportBaseOptions{Filters: map[string]dto.ExportTableFilter{
		"Customers": byLink,
		"Orders":    {Conditions: []dto.ExportFilterCondition{{Column: amount, Operator: "greater than", Value: "100"}}},
	}})
	if got != "Acme" {
		t.Errorf("with the orders filtered: got %q, want Acme", got)
	}

	// Orders is not exported: the link becomes text, and the condition still works
	got, _ = customers(dto.ExportBaseOptions{Tables: []string{"Customers"}, Filters: map[string]dto.ExportTableFilter{"Customers": byLink}})
	if got != "Acme" {
		t.Errorf("with Orders not exported: got %q, want Acme", got)
	}

	// links exported as text (csv)
	got, _ = customers(dto.ExportBaseOptions{LinksAsText: true, Filters: map[string]dto.ExportTableFilter{"Customers": byLink}})
	if got != "Acme" {
		t.Errorf("with links as text: got %q, want Acme", got)
	}
}

// A date is filtered like in a table view: a range of whole days, both ends included, one day when the end is blank.
func TestExportRowFilterByDateRange(t *testing.T) {
	f := seedFilterFixture(t)
	tests := []struct{ value, want string }{
		{`{"from":"2026-01-10","to":""}`, "one"},
		{`{"from":"2026-01-01","to":"2026-02-10"}`, "one,two"}, // the end day counts although the cell has a time
		{`{"from":"2026-02-10","to":"2026-02-10"}`, "two"},
		{`{"from":"2026-03-10","to":""}`, "three"},
		{`{"from":"2026-04-01","to":"2026-04-30"}`, ""},
		{`2026-01-10`, "one"}, // a plain date is one day
	}
	for _, tc := range tests {
		if got := f.names(t, "Due", "range", tc.value); got != tc.want {
			t.Errorf("Due within %s = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestValidateExportFiltersDateRange(t *testing.T) {
	f := seedFilterFixture(t)
	check := func(value string, wantErr bool) {
		err := f.svc.svc.ValidateExportFilters(context.Background(), "s", f.baseID, nil, map[string]dto.ExportTableFilter{
			"Items": {Conditions: []dto.ExportFilterCondition{{Column: f.columns["Due"], Operator: "range", Value: value}}}})
		if (err != nil) != wantErr {
			t.Errorf("range %q: err = %v, wantErr %v", value, err, wantErr)
		}
	}
	check(`{"from":"2026-01-01","to":"2026-01-31"}`, false)
	check(`{"from":"2026-01-01","to":""}`, false)
	check(`{"from":"","to":"2026-01-31"}`, true)
	check(`{"from":"10/01/2026"}`, true)
	check(``, true)
}
