// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package transfer_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// importCRM exports the seeded base and imports it as a new one with the options of a normal Sereni Base import
func importCRM(t *testing.T, c *crm, opts dto.ImportBaseOptions) (dto.ImportBaseResult, error) {
	t.Helper()
	file, err := newService(c.db).svc.ExportBase(context.Background(), "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)
	opts.IncludeData = true
	return newService(c.db).svc.ImportBase(context.Background(), "s", workspace, "u", roundTrip(t, file), opts)
}

func mustContain(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("the log lacks %q:\n%s", want, text)
		}
	}
}

// A field that cannot be created is left out: the rest is imported, its values are dropped and counted, and a view that
// used it is left out and says which field and which use
func TestAFieldThatFailsIsLeftOutAndTheViewThatUsesItToo(t *testing.T) {
	c := seedCRM(t)
	c.db.failField = map[string]bool{"Status": true}

	res, err := importCRM(t, c, dto.ImportBaseOptions{FileName: "crm.sbase.json"})
	must(t, err)
	if res.Tables != 3 || res.Rows == 0 || res.TimedOut {
		t.Fatalf("the base must be imported without the field: %+v", res)
	}
	mustContain(t, res.ErrorLog,
		"Result: completed with issues",
		"ERRORS (what could not be created, and why):",
		`[1] Field "Status" of table "Orders" was not created.`,
		`Reason: create field "Status" in table "Orders": field refused`,
		`The values of the field "Status" of table "Orders" were not imported because the field was not created (see error [1]); 1 rows are affected.`,
		`View "Board" of table "Orders" was not created because its settings use the field "Status" of table "Orders", which was not created (see error [1]).`,
	)
	if strings.Contains(res.ErrorLog, "NOT IMPORTED") {
		t.Fatalf("no section is called \"not imported\":\n%s", res.ErrorLog)
	}
}

// A table that cannot be created is left out with everything that depends on it: its fields, the link fields to it (both
// sides), its rows one by one, and the other tables are imported
func TestATableThatFailsIsLeftOutWithItsRowsOneByOne(t *testing.T) {
	c := seedCRM(t)
	file, err := newService(c.db).svc.ExportBase(context.Background(), "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)
	tagRows := 0
	for _, tb := range file.Schema.Tables {
		if tb.Title == "Tags" {
			tagRows = len(file.Data.Tables[tb.Key].Rows)
		}
	}
	if tagRows == 0 {
		t.Fatal("the seeded Tags table must have a row")
	}
	c.db.failTable = map[string]bool{"Tags": true}

	res, err := newService(c.db).svc.ImportBase(context.Background(), "s", workspace, "u", roundTrip(t, file), dto.ImportBaseOptions{IncludeData: true, FileName: "crm.sbase.zip"})
	must(t, err)
	if res.Tables != 2 || res.Rows == 0 {
		t.Fatalf("the other tables must be imported: %+v", res)
	}
	mustContain(t, res.ErrorLog,
		`[1] Table "Tags" was not created.`,
		`Reason: create table "Tags": table refused`,
		`Link field "Tags" of table "Orders" was not created because the table "Tags", which it links to, was not created (see error [1]).`,
		`was not created because the table "Tags" was not created (see error [1]).`,
		"ROW ERRORS (rows that could not be imported, and why):",
		`[Row error 1] base.sbase.json, row 1 (table "Tags")`,
		"Row Data: VIP | long text | true | 2026-12-01 | +911234567890",
	)
	if got := strings.Count(res.ErrorLog, `Reason: the table "Tags" was not created (see error [1])`); got != tagRows {
		t.Fatalf("each of the %d rows of the table is a row error, found %d:\n%s", tagRows, got, res.ErrorLog)
	}
	if res.SkippedRows < tagRows {
		t.Fatalf("skipped rows = %d", res.SkippedRows)
	}
}

// Without any table there is no base: the import fails, is rolled back, and the failed log lists what was recorded
func TestWhenNoTableCanBeCreatedTheImportFails(t *testing.T) {
	c := seedCRM(t)
	bases, models := len(c.db.bases), len(c.db.models)
	c.db.failTable = map[string]bool{"Customers": true, "Orders": true, "Tags": true}

	_, err := importCRM(t, c, dto.ImportBaseOptions{})
	if err == nil || !strings.Contains(err.Error(), "no table could be created") {
		t.Fatalf("err = %v", err)
	}
	if len(c.db.bases) != bases || len(c.db.models) != models {
		t.Fatalf("a base without tables must be removed: %d bases (want %d), %d tables (want %d)", len(c.db.bases), bases, len(c.db.models), models)
	}
}

// When the time runs out the base is kept as it was built; the log says which step did not finish and which did not run
func TestATimeoutKeepsWhatWasBuilt(t *testing.T) {
	c := seedCRM(t)
	bases, models := len(c.db.bases), len(c.db.models)
	file, err := newService(c.db).svc.ExportBase(context.Background(), "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	c.db.onRows = func() { <-ctx.Done() } // the time runs out when the rows are reached

	res, err := newService(c.db).svc.ImportBase(ctx, "s", workspace, "u", roundTrip(t, file), dto.ImportBaseOptions{IncludeData: true})
	must(t, err)
	if !res.TimedOut || res.Tables != 3 || res.Rows != 0 {
		t.Fatalf("result = %+v", res)
	}
	if len(c.db.bases) != bases+1 || len(c.db.models) != models+3 {
		t.Fatalf("what was built must stay: %d bases, %d tables", len(c.db.bases), len(c.db.models))
	}
	mustContain(t, res.ErrorLog,
		"Result: completed with issues (the import timed out; the base is partial)",
		`The step "importing the rows" did not finish because the import timed out.`,
		`The step "creating the constraints" did not run because the import timed out.`,
	)
}

// A link to a row that was refused is not made, and the entry points to the row error of that row
func TestALinkToARefusedRowIsLoggedWithThePointer(t *testing.T) {
	c := seedCRM(t)
	c.db.refuseRow = func(values map[string]interface{}) error {
		for id := range values {
			// the rows of the copy: its table is named Orders too, but it is not the table of the original base
			if col, ok := c.db.columnByID(id); ok && c.db.models[col.ModelID.String()].Title == "Orders" && col.ModelID.String() != c.orders {
				return errors.New("order refused")
			}
		}
		return nil
	}
	res, err := importCRM(t, c, dto.ImportBaseOptions{FileName: "crm.sbase.json"})
	must(t, err)
	mustContain(t, res.ErrorLog,
		"[Row error 1] crm.sbase.json, row 1 (table \"Orders\")",
		"Reason: order refused",
		`in field "Orders" of table "Customers" was not created because row 1 was not imported (see row error [1]).`,
	)
}

// A Sereni Base log names a refused row like the CSV, Excel and JSON logs: file and place, the reason, one cell for every
// imported field, and the rows again as CSV
func TestASereniBaseLogReadsLikeTheOthers(t *testing.T) {
	c := seedCRM(t)
	c.db.refuseRow = func(values map[string]interface{}) error {
		for _, v := range values {
			if v == "Globex" {
				return errors.New("customer refused")
			}
		}
		return nil
	}
	res, err := importCRM(t, c, dto.ImportBaseOptions{FileName: "crm.sbase.zip", Format: "sbase"})
	must(t, err)
	mustContain(t, res.ErrorLog,
		"Format: Sereni Base      File: crm.sbase.zip",
		"Total Error Rows: 1",
		`[Row error 1] base.sbase.json, row 2 (table "Customers")`,
		"Reason: customer refused",
		"Row Data: Globex | C-002 |",
		"RAW CSV DATA (the rows that were not imported; link and attachment cells are shown as text",
		"# Customers",
		"Name,Code,",
		"Globex,C-002,",
	)
}

// No cap: every row that was left out is in the log
func TestEveryRefusedRowIsInTheLog(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("No,Note\n")
	const n = 1500
	for i := 1; i <= n; i++ {
		sb.WriteString(fmt.Sprintf("%d,bad\n", i))
	}
	read := readCSV(t, map[string]string{"Orders.csv": sb.String()}, "Shop.csv.zip")
	db := newFakeDB()
	db.refuseRow = refuseBad
	res, err := newService(db).svc.ImportBase(context.Background(), "s", workspace, "user-1", read.File, dto.ImportBaseOptions{IncludeData: true, Format: "csv", Source: read.Source, FileName: "Shop.csv.zip"})
	must(t, err)
	if got := strings.Count(res.ErrorLog, "[Row error "); got != n || res.SkippedRows != n {
		t.Fatalf("row errors in the log: %d, skipped rows: %d, want %d", got, res.SkippedRows, n)
	}
	if strings.Contains(res.ErrorLog, "not listed") || strings.Contains(res.ErrorLog, "was cut") {
		t.Fatal("the log must not be cut")
	}
	mustContain(t, res.ErrorLog, fmt.Sprintf("[Row error %d] Orders.csv, line %d", n, n+1))
}

// A problem found by the check before the import starts is fatal for every format: nothing is created
func TestAProblemOfTheFileCheckCreatesNothing(t *testing.T) {
	c := seedCRM(t)
	file, err := newService(c.db).svc.ExportBase(context.Background(), "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)
	file.Schema.Tables[0].Fields[len(file.Schema.Tables[0].Fields)-1].UIDT = "hologram"
	bases, models := len(c.db.bases), len(c.db.models)

	_, err = newService(c.db).svc.ImportBase(context.Background(), "s", workspace, "u", roundTrip(t, file), dto.ImportBaseOptions{IncludeData: true})
	var invalid *dto.ImportValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v", err)
	}
	if len(c.db.bases) != bases || len(c.db.models) != models {
		t.Fatalf("nothing may be created: %d bases, %d tables", len(c.db.bases), len(c.db.models))
	}
}

// The rows the review's cleaning leaves out are counted in the summary of a Sereni Base log, as the flat readers count them
func TestTheCleaningOfASereniBaseImportIsCountedInTheSummary(t *testing.T) {
	c := seedCRM(t)
	file, err := newService(c.db).svc.ExportBase(context.Background(), "s", c.baseID, dto.ExportBaseOptions{IncludeData: true})
	must(t, err)
	var key string
	for _, tb := range file.Schema.Tables {
		if tb.Title != "Customers" {
			continue
		}
		key = tb.Key
		for _, f := range tb.Fields {
			if !f.System {
				file.Data.Tables[tb.Key].Rows[1].Values[f.Key] = nil // the second customer is an empty row
			}
		}
	}
	cfg := &dto.SbaseImportConfig{Tables: map[string]dto.SbaseTableConfig{key: {Settings: &dto.ImportSettings{RemoveEmptyRows: true}}}}

	res, err := newService(c.db).svc.ImportBase(context.Background(), "s", workspace, "u", roundTrip(t, file), dto.ImportBaseOptions{IncludeData: true, Selection: cfg})
	must(t, err)
	if res.EmptyRows != 1 || res.DuplicateRows != 0 || res.SkippedRows != 0 {
		t.Fatalf("result = %+v", res)
	}
	if strings.Contains(res.ErrorLog, "repeated row(s)") {
		t.Fatalf("the cleaning is counted, not warned about:\n%s", res.ErrorLog)
	}
}
