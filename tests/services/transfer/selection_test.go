package transfer_test

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
)

// The cases of sbaseSelectionJSON (sbase_shared_cases_test.go) are shared with the review of the web app (sbaseSelection), which must
// give the same result.
type selectionCase struct {
	Name      string                         `json:"name"`
	Config    dto.SbaseImportConfig          `json:"config"`
	Tables    map[string][]string            `json:"tables"`
	Rows      map[string]int                 `json:"rows"`
	RowValues map[string][]string            `json:"rowValues"`
	Titles    map[string]string              `json:"titles"`
	Views     map[string]map[string][]string `json:"views"`
	NoViews   []string                       `json:"noViews"`
	Cells     map[string]interface{}         `json:"cells"`
	Notes     []string                       `json:"notes"`
	Error     string                         `json:"error"`
}

func loadSelectionCases(t *testing.T) (dto.BaseExportFile, []selectionCase) {
	t.Helper()
	raw := []byte(sbaseSelectionJSON)
	var doc struct {
		File  dto.BaseExportFile `json:"file"`
		Cases []selectionCase    `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.File, doc.Cases
}

func TestApplySelectionSharedCases(t *testing.T) {
	file, cases := loadSelectionCases(t)
	if problems := transfer.ValidateBaseFile(&file); len(problems) > 0 {
		t.Fatalf("the shared file is not valid: %v", problems)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			txRunSelectionCase(t, &file, tc)
		})
	}
}

func txRunSelectionCase(t *testing.T, file *dto.BaseExportFile, tc selectionCase) {
	t.Helper()
	cfg := tc.Config
	got, notes, err := transfer.ApplySelection(file, &cfg)
	if tc.Error != "" {
		if err == nil || !strings.Contains(err.Error(), tc.Error) {
			t.Fatalf("error = %v, want one with %q", err, tc.Error)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if problems := transfer.ValidateBaseFile(got); len(problems) > 0 {
		t.Fatalf("the result is not valid: %v", problems)
	}
	checkTables(t, got, tc)
	for _, want := range tc.Notes {
		if !strings.Contains(strings.Join(notes, " | "), want) {
			t.Errorf("notes %v do not say %q", notes, want)
		}
	}
}

func checkTables(t *testing.T, got *dto.BaseExportFile, tc selectionCase) {
	t.Helper()
	fieldsOf := map[string][]string{}
	for _, tb := range got.Schema.Tables {
		for _, f := range tb.Fields {
			fieldsOf[tb.Key] = append(fieldsOf[tb.Key], f.Key)
		}
		txCheckTitles(t, tb, tc)
		for _, v := range tb.Views {
			txCheckView(t, v, tc)
		}
	}
	txCheckExpectedTables(t, fieldsOf, tc)
	txCheckRowCounts(t, got, tc)
	for path, want := range tc.Cells {
		txCheckCell(t, got, path, want)
	}
	for key, want := range tc.RowValues {
		txCheckRowValueKeys(t, got, key, want)
	}
}

func txCheckExpectedTables(t *testing.T, fieldsOf map[string][]string, tc selectionCase) {
	t.Helper()
	if tc.Tables == nil {
		return
	}
	if len(fieldsOf) != len(tc.Tables) {
		t.Errorf("tables = %v, want %v", selKeys(fieldsOf), selKeys(tc.Tables))
	}
	for key, want := range tc.Tables {
		if strings.Join(fieldsOf[key], ",") != strings.Join(want, ",") {
			t.Errorf("fields of %s = %v, want %v", key, fieldsOf[key], want)
		}
	}
}

func txCheckRowCounts(t *testing.T, got *dto.BaseExportFile, tc selectionCase) {
	t.Helper()
	for key, n := range tc.Rows {
		if have := len(got.Data.Tables[key].Rows); have != n || got.Data.RowCounts[key] != n {
			t.Errorf("rows of %s = %d (count %d), want %d", key, have, got.Data.RowCounts[key], n)
		}
	}
}

func txCheckTitles(t *testing.T, tb dto.BaseExportTable, tc selectionCase) {
	t.Helper()
	if title, ok := tc.Titles[tb.Key]; ok && tb.Title != title {
		t.Errorf("title of %s = %q, want %q", tb.Key, tb.Title, title)
	}
	for _, f := range tb.Fields {
		if title, ok := tc.Titles[f.Key]; ok && f.Title != title {
			t.Errorf("title of %s = %q, want %q", f.Key, f.Title, title)
		}
	}
}

func txCheckView(t *testing.T, v dto.BaseExportView, tc selectionCase) {
	t.Helper()
	for _, gone := range tc.NoViews {
		if v.Key == gone {
			t.Errorf("view %s was imported, but it uses a column that is not imported", gone)
		}
	}
	for list, want := range tc.Views[v.Key] {
		if have := viewRefs(v.Meta[list]); strings.Join(have, ",") != strings.Join(want, ",") {
			t.Errorf("view %s %s = %v, want %v", v.Key, list, have, want)
		}
	}
}

func txCheckCell(t *testing.T, got *dto.BaseExportFile, path string, want interface{}) {
	t.Helper()
	parts := strings.Split(path, ".")
	var have interface{}
	for _, row := range got.Data.Tables[parts[0]].Rows {
		if row.RID == parts[1] {
			have = row.Values[parts[2]]
		}
	}
	if a, _ := json.Marshal(have); string(a) != mustJSON(want) {
		t.Errorf("%s = %s, want %s", path, a, mustJSON(want))
	}
}

func txCheckRowValueKeys(t *testing.T, got *dto.BaseExportFile, key string, want []string) {
	t.Helper()
	var have []string
	for k := range got.Data.Tables[key].Rows[0].Values {
		have = append(have, k)
	}
	sort.Strings(have)
	sort.Strings(want)
	if strings.Join(have, ",") != strings.Join(want, ",") {
		t.Errorf("values of the first row of %s = %v, want %v", key, have, want)
	}
}

func viewRefs(v interface{}) []string {
	var out []string
	list, _ := v.([]interface{})
	for _, item := range list {
		m, _ := item.(map[string]interface{})
		for _, k := range []string{"id", "column"} {
			if s, ok := m[k].(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func selKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestApplySelectionLeavesTheGivenFileAlone(t *testing.T) {
	file, _ := loadSelectionCases(t)
	cfg := dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{"t_customers": {Include: boolPtr(false)}}}
	if _, _, err := transfer.ApplySelection(&file, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(file.Schema.Tables) != 2 || len(file.Data.Tables) != 2 || len(file.Schema.Tables[1].Fields) != 5 {
		t.Fatal("the file given was changed")
	}
}

func TestApplySelectionWithoutConfigReturnsTheFile(t *testing.T) {
	file, _ := loadSelectionCases(t)
	got, notes, err := transfer.ApplySelection(&file, nil)
	if err != nil || got != &file || len(notes) != 0 {
		t.Fatalf("got %p notes %v err %v", got, notes, err)
	}
}

func TestApplySelectionRemovesTheTriggersAndFunctionsThatUseWhatIsGone(t *testing.T) {
	file, _ := loadSelectionCases(t)
	file.Schema.Tables[1].Functions = []dto.BaseExportFunction{{Key: "fn_stamp", Title: "stamp", Context: "UPDATE {t_customers} SET x = 1"}}
	file.Schema.Tables[1].Triggers = []dto.BaseExportTrigger{{Title: "on_insert", Event: "AFTER INSERT", Context: "EXECUTE FUNCTION {fn_stamp}()"}}
	cfg := dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{"t_customers": {Include: boolPtr(false)}}}
	got, notes, err := transfer.ApplySelection(&file, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	orders := got.Schema.Tables[0]
	if len(orders.Functions) != 0 || len(orders.Triggers) != 0 {
		t.Fatalf("functions %v triggers %v", orders.Functions, orders.Triggers)
	}
	if joined := strings.Join(notes, " | "); !strings.Contains(joined, "function") || !strings.Contains(joined, "trigger") {
		t.Errorf("notes = %v", notes)
	}
	// they are also items of their own, with the reason, for the error log
	var kinds []string
	for _, it := range got.NotImported {
		if it.Reason == "" || it.Table == "" {
			t.Errorf("item without reason or table: %+v", it)
		}
		kinds = append(kinds, it.Kind)
	}
	if joined := strings.Join(kinds, ","); !strings.Contains(joined, "Trigger function") || !strings.Contains(joined, "Trigger") {
		t.Errorf("items = %v", kinds)
	}
}

func boolPtr(b bool) *bool { return &b }

func TestImportFollowsTheSelectionOfTheReview(t *testing.T) {
	c := seedCRM(t)
	svc := newService(c.db)
	ctx := context.Background()
	file, err := svc.svc.ExportBase(ctx, "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)
	file = roundTrip(t, file)
	if len(file.Schema.Tables) < 2 {
		t.Fatal("the example needs two tables")
	}
	left := file.Schema.Tables[len(file.Schema.Tables)-1]
	cfg := &dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{left.Key: {Include: boolPtr(false)}}}

	res, err := svc.svc.ImportBase(ctx, "s", workspace, "u", file, dto.ImportBaseOptions{IncludeData: true, Title: "Part", Selection: cfg})
	must(t, err)
	if res.Tables != len(file.Schema.Tables)-1 {
		t.Fatalf("tables = %d, want %d", res.Tables, len(file.Schema.Tables)-1)
	}
	for _, m := range c.db.models {
		if m.BaseID.String() == res.BaseID && m.Title == left.Title {
			t.Fatalf("table %s was imported although it was left out", left.Title)
		}
	}

	// a choice that cannot be done is a validation error, and nothing is created
	bad := &dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{"t_nope": {Include: boolPtr(false)}}}
	_, err = svc.svc.ImportBase(ctx, "s", workspace, "u", file, dto.ImportBaseOptions{Selection: bad})
	var invalid *dto.ImportValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v, want a validation error", err)
	}
}

func mustJSON(v interface{}) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
