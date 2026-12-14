package services

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
)

func TestSplitCheckTitle(t *testing.T) {
	cases := []struct {
		name     string
		title    string
		existing []string
		wantErr  string
	}{
		{"empty", "   ", nil, "Enter a name for the new table."},
		{"taken, any case", " customers ", []string{"Orders", "Customers"}, "A table with this name already exists."},
		{"free", "Churned", []string{"Customers"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &splitPlan{req: dto.SplitTableRequest{NewTableTitle: c.title}}
			p.checkTitle(c.existing)
			if c.wantErr == "" && len(p.errors) != 0 {
				t.Fatalf("unexpected errors: %v", p.errors)
			}
			if c.wantErr != "" && (len(p.errors) != 1 || p.errors[0] != c.wantErr) {
				t.Fatalf("errors = %v, want [%q]", p.errors, c.wantErr)
			}
		})
	}
}

func TestSplitIDHelpers(t *testing.T) {
	if got := joinIDs([]int64{1, 22, 333}); got != "1,22,333" {
		t.Fatalf("joinIDs = %q", got)
	}
	for _, v := range []interface{}{int64(7), 7, int32(7), float64(7), "7", []byte("7")} {
		if n, ok := toInt64(v); !ok || n != 7 {
			t.Fatalf("toInt64(%T) = %d, %v", v, n, ok)
		}
	}
	if _, ok := toInt64("x"); ok {
		t.Fatal("toInt64 accepted text")
	}
	if _, ok := toInt64(nil); ok {
		t.Fatal("toInt64 accepted nil")
	}
}

func TestSplitPlanPreview(t *testing.T) {
	phone := dto.ColumnResponse{ID: uuid.New(), Title: "Phone", UIDT: "text", ColumnName: "phone_1"}
	rows := []map[string]interface{}{{"phone_1": "111"}, {"phone_1": "222"}, {"phone_1": "333"}, {"phone_1": "444"}, {"phone_1": "555"}}

	withData := &splitPlan{
		req:    dto.SplitTableRequest{Kind: dto.SplitKindColumns, NewTableTitle: " Contacts "},
		chosen: []dto.ColumnResponse{phone}, rows: rows, ids: []int64{1, 2, 3, 4, 5}, totalRows: 5, matchedRows: 5,
	}
	pv := withData.preview()
	if pv.NewTable.Title != "Contacts" || pv.NewTable.ColumnCount != 1 || pv.NewTable.RowCount != 5 {
		t.Fatalf("preview = %+v", pv.NewTable)
	}
	if len(pv.NewTable.SampleRows) != min(len(rows), splitSampleRows) || pv.NewTable.SampleRows[0][phone.ID.String()] != "111" {
		t.Fatalf("sample rows = %v", pv.NewTable.SampleRows)
	}
	if pv.Errors == nil || pv.Warnings == nil {
		t.Fatal("errors and warnings must be lists, not null")
	}

	no := false
	withoutData := &splitPlan{
		req:    dto.SplitTableRequest{Kind: dto.SplitKindColumns, NewTableTitle: "Contacts", IncludeData: &no},
		chosen: []dto.ColumnResponse{phone}, rows: rows, ids: []int64{1, 2, 3, 4, 5}, totalRows: 5,
	}
	pv = withoutData.preview()
	if pv.NewTable.RowCount != 0 || len(pv.NewTable.SampleRows) != 0 {
		t.Fatalf("a split without data must show an empty new table, got %+v", pv.NewTable)
	}
	if got := withoutData.expectedNewRows(); got != 0 {
		t.Fatalf("expectedNewRows = %d", got)
	}
}

func col(title, uidt string, meta map[string]interface{}) dto.ColumnResponse {
	return dto.ColumnResponse{ID: uuid.New(), Title: title, UIDT: uidt, Meta: meta}
}

func TestSplitRowColumnsLeaveLinksLookupsAndFormulasOut(t *testing.T) {
	user := []dto.ColumnResponse{
		col("Name", "text", nil), col("Customer", "links", nil), col("Customer email", "lookup", nil),
		col("Total", "rollup", nil), col("Price", "number", nil), col("Label", "formula", map[string]interface{}{"formula": "CONCAT({Name})"}),
	}
	chosen, left := splitRowColumns(user)
	var got []string
	for _, c := range chosen {
		got = append(got, c.Title)
	}
	if len(got) != 2 || got[0] != "Name" || got[1] != "Price" {
		t.Fatalf("chosen = %v", got)
	}
	if len(left) != 4 || left[0] != "Customer" || left[1] != "Customer email" || left[2] != "Total" || left[3] != "Label" {
		t.Fatalf("left = %v", left)
	}
}

func TestFormulaRefs(t *testing.T) {
	c := col("Sum", "formula", map[string]interface{}{"formula": "ADD({Price}, { Tax }) + {Price}"})
	got := formulaRefs(c)
	if len(got) != 3 || got[0] != "Price" || got[1] != "Tax" {
		t.Fatalf("refs = %v", got)
	}
	if len(formulaRefs(col("X", "formula", nil))) != 0 {
		t.Fatal("a formula without text has no references")
	}
}

func TestSplitCheckFormulasLeftBehind(t *testing.T) {
	price := col("Price", "number", nil)
	total := col("Total", "formula", map[string]interface{}{"formula": "MULTIPLY({Price}, 2)"})
	p := &splitPlan{model: tenantModel("Orders"), user: []dto.ColumnResponse{col("Name", "text", nil), price, total}, chosen: []dto.ColumnResponse{price}}
	p.checkFormulasLeftBehind()
	want := "The formula “Total” in “Orders” uses “Price”, which is being removed from it. Choose “Total” too, or keep “Price” in the table."
	if len(p.errors) != 1 || p.errors[0] != want {
		t.Fatalf("errors = %v", p.errors)
	}
	// the formula goes too: nothing is left behind
	p = &splitPlan{model: tenantModel("Orders"), user: []dto.ColumnResponse{price, total}, chosen: []dto.ColumnResponse{price, total}}
	p.checkFormulasLeftBehind()
	if len(p.errors) != 0 {
		t.Fatalf("errors = %v", p.errors)
	}
}

func tenantModel(title string) tenant.Model { return tenant.Model{Title: title} }
