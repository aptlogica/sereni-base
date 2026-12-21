package transfer_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
)

func strPtr(s string) *string { return &s }

func typeConfig(table string, fields map[string]dto.SbaseFieldConfig) *dto.SbaseImportConfig {
	return &dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{table: {Fields: fields}}}
}

func fieldOf(t *testing.T, f *dto.BaseExportFile, table, key string) dto.BaseExportField {
	t.Helper()
	for _, tb := range f.Schema.Tables {
		if tb.Key != table {
			continue
		}
		for _, fl := range tb.Fields {
			if fl.Key == key {
				return fl
			}
		}
	}
	t.Fatalf("field %s of %s is not in the result", key, table)
	return dto.BaseExportField{}
}

func rowValue(t *testing.T, f *dto.BaseExportFile, table, rid, key string) interface{} {
	t.Helper()
	for _, r := range f.Data.Tables[table].Rows {
		if r.RID == rid {
			return r.Values[key]
		}
	}
	t.Fatalf("row %s of %s is not in the result", rid, table)
	return nil
}

func valid(t *testing.T, f *dto.BaseExportFile) {
	t.Helper()
	if problems := transfer.ValidateBaseFile(f); len(problems) > 0 {
		t.Fatalf("the result is not valid: %v", problems)
	}
}

func TestApplySelectionChangesTheTypeOfAPlainField(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, notes, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{
		"f_total": {UIDT: strPtr("text")},
		"f_notes": {DefaultValue: strPtr("none")},
	}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	total := fieldOf(t, got, "t_orders", "f_total")
	if total.UIDT != "text" {
		t.Fatalf("uidt = %q", total.UIDT)
	}
	if _, has := total.Meta["showThousands"]; has {
		t.Fatalf("the meta of the old type is kept: %v", total.Meta)
	}
	if v := rowValue(t, got, "t_orders", "r2", "f_total"); v != "10" {
		t.Fatalf("the number is written as %v (%T)", v, v)
	}
	// a change of type alone is not a note
	if joined := strings.Join(notes, "|"); strings.Contains(joined, "changes type from") {
		t.Fatalf("notes: %v", joined)
	}
	if notes2 := fieldOf(t, got, "t_orders", "f_notes"); notes2.UIDT != "text" || notes2.Meta["defaultValue"] != "none" {
		t.Fatalf("default not kept: %+v", notes2)
	}
	// the file given is not changed
	if fieldOf(t, &file, "t_orders", "f_total").UIDT != "number" {
		t.Fatal("the given file was changed")
	}
}

func TestApplySelectionAValueThatDoesNotFitIsListedPerRow(t *testing.T) {
	file, _ := loadSelectionCases(t)
	// the titles ("A-1", "B-1") are not whole numbers
	got, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_title": {UIDT: strPtr("number")}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	msg := got.ConvertErrors["t_orders"]["r2"]
	if !strings.Contains(msg, `"A-1"`) || !strings.Contains(msg, "Number") {
		t.Fatalf("row r2: %q", msg)
	}
	if v := rowValue(t, got, "t_orders", "r2", "f_title"); v != nil {
		t.Fatalf("the cell must be empty, got %v", v)
	}
	// an empty cell does not misfit
	if _, bad := got.ConvertErrors["t_orders"]["r4"]; bad {
		t.Fatal("an empty value was reported")
	}
}

func TestApplySelectionALinkThatChangesTakesItsOtherEndAndTheLookups(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, notes, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_customer": {UIDT: strPtr("text")}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	for _, f := range [][2]string{{"t_orders", "f_customer"}, {"t_customers", "f_orders"}, {"t_orders", "f_cust_email"}} {
		if u := fieldOf(t, got, f[0], f[1]).UIDT; u != "text" && u != "longText" {
			t.Fatalf("%s is still a %s", f[1], u)
		}
	}
	// the link cell is what the linked row shows: the customer's display field
	if v := rowValue(t, got, "t_orders", "r2", "f_customer"); v == nil || v == "" {
		t.Fatalf("the link text is empty")
	}
	if len(notes) == 0 || !strings.Contains(strings.Join(notes, "|"), "becomes text") {
		t.Fatalf("notes: %v", notes)
	}
	// nothing is removed: all the rows and tables are there
	if len(got.Schema.Tables) != 2 || len(got.Data.Tables["t_orders"].Rows) != 4 {
		t.Fatal("something was removed")
	}
}

func TestApplySelectionRefusesATypeThatIsNotOffered(t *testing.T) {
	file, _ := loadSelectionCases(t)
	for _, want := range []string{"select", "banana"} {
		_, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_total": {UIDT: strPtr(want)}}))
		if err == nil || !strings.Contains(err.Error(), "cannot become") {
			t.Fatalf("%s: error = %v", want, err)
		}
	}
	// the type of the file is always allowed
	if _, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_total": {UIDT: strPtr("number")}})); err != nil {
		t.Fatal(err)
	}
}

// The cases of sbaseFieldTypesJSON (sbase_shared_cases_test.go) are shared with the review of the web app (sbaseFieldType), which must give the
// same result: a one-field table is imported with the field given another type.
type txFieldTypeCase struct {
	Name  string      `json:"name"`
	From  string      `json:"from"`
	To    string      `json:"to"`
	Value interface{} `json:"value"`
	Want  interface{} `json:"want"`
	Error string      `json:"error"`
}

func TestFieldTypeSharedCases(t *testing.T) {
	raw := []byte(sbaseFieldTypesJSON)
	var doc struct {
		Cases []txFieldTypeCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, tc := range doc.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			txRunFieldTypeCase(t, tc)
		})
	}
}

func txRunFieldTypeCase(t *testing.T, tc txFieldTypeCase) {
	t.Helper()
	file := dto.BaseExportFile{
		Base: dto.BaseExportBase{Title: "b"},
		Schema: dto.BaseExportSchema{Tables: []dto.BaseExportTable{{Key: "t_a", Title: "A", Fields: []dto.BaseExportField{
			{Key: "f_name", Title: "Name", UIDT: "text"},
			{Key: "f_v", Title: "V", UIDT: tc.From},
		}}}},
		Data: &dto.BaseExportData{
			RowCounts: map[string]int{"t_a": 1},
			Tables:    map[string]dto.BaseExportTableRow{"t_a": {Rows: []dto.BaseExportRow{{RID: "r1", Values: map[string]interface{}{"f_name": "x", "f_v": tc.Value}}}}},
		},
	}
	got, _, err := transfer.ApplySelection(&file, typeConfig("t_a", map[string]dto.SbaseFieldConfig{"f_v": {UIDT: strPtr(tc.To)}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	if tc.Error != "" {
		if msg := got.ConvertErrors["t_a"]["r1"]; !strings.Contains(msg, tc.Error) {
			t.Fatalf("error %q does not say %q", msg, tc.Error)
		}
		return
	}
	if msg := got.ConvertErrors["t_a"]["r1"]; msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	gotValue := rowValue(t, got, "t_a", "r1", "f_v")
	// compare as JSON, so 12 and 12.0 are the same
	if a, b := mustJSON(gotValue), mustJSON(tc.Want); a != b {
		t.Fatalf("got %s, want %s", a, b)
	}
}

func viewTitles(f *dto.BaseExportFile, table string) []string {
	var out []string
	for _, tb := range f.Schema.Tables {
		if tb.Key == table {
			for _, v := range tb.Views {
				out = append(out, v.Title)
			}
		}
	}
	return out
}

// A view that filters on a field whose type changed inside its family (number to decimal) is kept untouched
func TestApplySelectionAViewSurvivesATypeChangeInsideItsFamily(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, notes, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_total": {UIDT: strPtr("decimal")}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	if titles := viewTitles(got, "t_orders"); len(titles) != 1 || titles[0] != "Big orders" {
		t.Fatalf("the view must stay: %v", titles)
	}
	if len(got.NotImported) != 0 || strings.Contains(strings.Join(notes, "|"), "Big orders") {
		t.Fatalf("nothing is left out or told about the view: %v, notes %v", got.NotImported, notes)
	}
}

// A view that filters on a field whose type changed to another family is left out and listed with the field and the two types
func TestApplySelectionAViewThatATypeChangeBreaksIsLeftOut(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_total": {UIDT: strPtr("text")}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	if titles := viewTitles(got, "t_orders"); len(titles) != 0 {
		t.Fatalf("the view must be left out: %v", titles)
	}
	if len(got.NotImported) != 1 || got.NotImported[0].Kind != "View" || got.NotImported[0].Name != "Big orders" ||
		!strings.Contains(got.NotImported[0].Reason, `the column "Total"`) || !strings.Contains(got.NotImported[0].Reason, "type changed from Number to Single line text") {
		t.Fatalf("not imported: %+v", got.NotImported)
	}
}

// A field that is only in the layout of a view (shown, order, width) can change to any type: the layout cannot break
func TestApplySelectionATypeChangeOfAFieldOnlyInTheLayoutKeepsTheView(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{"f_notes": {UIDT: strPtr("number")}}))
	if err != nil {
		t.Fatal(err)
	}
	valid(t, got)
	if titles := viewTitles(got, "t_orders"); len(titles) != 1 || len(got.NotImported) != 0 {
		t.Fatalf("views %v, not imported %+v", titles, got.NotImported)
	}
}

func TestApplySelectionLeavesOutTheTableOfAKeyFieldLeftOut(t *testing.T) {
	file, _ := loadSelectionCases(t)
	off := false
	cfg := dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{
		"t_customers": {Fields: map[string]dto.SbaseFieldConfig{"f_name": {Include: &off}}},
	}}
	got, notes, err := transfer.ApplySelection(&file, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range got.Schema.Tables {
		if tb.Key == "t_customers" {
			t.Error("Customers was imported, but its primary key column is not")
		}
	}
	found := false
	for _, it := range got.NotImported {
		found = found || (it.Kind == "Table" && it.Name == "Customers" && strings.Contains(it.Reason, "primary key"))
	}
	if !found {
		t.Errorf("the table is not in the list the import logs as an error: %v", got.NotImported)
	}
	if !strings.Contains(strings.Join(notes, " | "), `table "Customers" was not imported`) {
		t.Errorf("notes %v do not tell the table was left out", notes)
	}
}
