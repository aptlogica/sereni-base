package adapter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter"
	csvformat "github.com/aptlogica/sereni-base/internal/services/transfer/adapter/csv"
	"github.com/aptlogica/sereni-base/internal/services/transfer/formats"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// importCSVWithConfig reads a zip the way a csv import does, with what the review chose
func importCSVWithConfig(t *testing.T, files map[string]string, cfg *dto.CSVImportConfig) (*adapter.ImportResult, error) {
	t.Helper()
	data := zipOf(t, files)
	a, ok := formats.Registry().Get(csvformat.Name)
	require.True(t, ok)
	return a.Import(context.Background(), bytes.NewReader(data), int64(len(data)), adapter.ImportOptions{Filename: "Imported CSV.zip", Config: cfg})
}

func columns(cols ...dto.ColumnConfig) dto.CSVTableConfig { return dto.CSVTableConfig{Columns: cols} }

func tableOf(cfg map[string]dto.CSVTableConfig) *dto.CSVImportConfig {
	return &dto.CSVImportConfig{Tables: cfg}
}

func TestCSVImportConfigImportsOnlyTheListedColumns(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"sources.csv": "id,instructions,method,setting\nscored_1,232,wide,a\nscored_2,248,suffix,b\n"},
		tableOf(map[string]dto.CSVTableConfig{"sources.csv": columns(
			dto.ColumnConfig{ColumnName: "id", Title: "id", UIDT: "text"},
			dto.ColumnConfig{ColumnName: "instructions", Title: "instructions", UIDT: "number"},
			dto.ColumnConfig{ColumnName: "method", Title: "method", UIDT: "text"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	require.Len(t, tbl.Fields, 3)
	for _, f := range tbl.Fields {
		assert.NotEqual(t, "setting", f.Title)
	}
	rows := res.File.Data.Tables[tbl.Key].Rows
	require.Len(t, rows, 2)
	assert.Len(t, rows[0].Values, 3)
}

func TestCSVImportConfigUsesTheChosenTitleAndType(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "code,price\n007,12\n008,15\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "code", Title: "Product code", UIDT: "text"},
			dto.ColumnConfig{ColumnName: "price", Title: "Price", UIDT: "decimal", Meta: map[string]interface{}{"precision": "1.0"}},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	code := fieldByTitle(t, tbl, "Product code")
	price := fieldByTitle(t, tbl, "Price")
	assert.Equal(t, "text", code.UIDT)
	assert.Equal(t, "decimal", price.UIDT)
	assert.Equal(t, map[string]interface{}{"precision": "1.0"}, price.Meta)
	rows := res.File.Data.Tables[tbl.Key].Rows
	assert.Equal(t, "007", rows[0].Values[code.Key])
	assert.Equal(t, 12.0, rows[0].Values[price.Key])
}

func TestCSVImportConfigKeepsTheOrderOfTheFileAndAnUnnamedFileWhole(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "x,y,z\n1,2,3\n", "b.csv": "p,q\n4,5\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "z", Title: "z", UIDT: "number"},
			dto.ColumnConfig{ColumnName: "x", Title: "x", UIDT: "number"},
		)}))
	require.NoError(t, err)
	var a, b dto.BaseExportTable
	for _, tbl := range res.File.Schema.Tables {
		if tbl.Title == "a" {
			a = tbl
		} else {
			b = tbl
		}
	}
	require.Len(t, a.Fields, 2)
	assert.Equal(t, "x", a.Fields[0].Title)
	assert.Equal(t, "z", a.Fields[1].Title)
	// the file that was not named is imported whole, with the detected types
	require.Len(t, b.Fields, 2)
	assert.Equal(t, "number", b.Fields[0].UIDT)
}

func TestCSVImportConfigSupportsEveryTypeOfTheSingleReview(t *testing.T) {
	types := []string{"text", "longText", "number", "decimal", "boolean", "currency", "percent", "year", "email", "phoneNumber", "url", "rating", "json", "date", "datetime", "time"}
	for _, uidt := range types {
		_, err := importCSVWithConfig(t,
			map[string]string{"a.csv": "c\nv\n"},
			tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(dto.ColumnConfig{ColumnName: "c", Title: "c", UIDT: uidt})}))
		assert.NoError(t, err, uidt)
	}
}

func TestCSVImportConfigConvertsCurrencyPercentYearRatingAndCheckbox(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "price,rate,year,stars,done\n\"$1,200.50\",45%,2024,4,yes\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "price", Title: "price", UIDT: "currency"},
			dto.ColumnConfig{ColumnName: "rate", Title: "rate", UIDT: "percent"},
			dto.ColumnConfig{ColumnName: "year", Title: "year", UIDT: "year"},
			dto.ColumnConfig{ColumnName: "stars", Title: "stars", UIDT: "rating"},
			dto.ColumnConfig{ColumnName: "done", Title: "done", UIDT: "boolean"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	vals := res.File.Data.Tables[tbl.Key].Rows[0].Values
	assert.Equal(t, 1200.5, vals[fieldByTitle(t, tbl, "price").Key])
	assert.Equal(t, 45.0, vals[fieldByTitle(t, tbl, "rate").Key])
	assert.Equal(t, 2024.0, vals[fieldByTitle(t, tbl, "year").Key])
	assert.Equal(t, 4.0, vals[fieldByTitle(t, tbl, "stars").Key])
	assert.Equal(t, true, vals[fieldByTitle(t, tbl, "done").Key])
}

func TestCSVImportConfigLeavesOutARowWithACellThatDoesNotFitItsTypeAndSaysWhy(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "n,r,t\n12,5,ok\n12.5,2,ok\nabc,9,ok\n7,3,ok\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "n", Title: "Quantity", UIDT: "number"},
			dto.ColumnConfig{ColumnName: "r", Title: "r", UIDT: "rating"},
			dto.ColumnConfig{ColumnName: "t", Title: "t", UIDT: "text"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]

	// only the rows whose cells fit are imported: the rows of 12.5 (a decimal in a number), abc and rating 9 are not
	rows := res.File.Data.Tables[tbl.Key].Rows
	require.Len(t, rows, 2)
	n := fieldByTitle(t, tbl, "Quantity").Key
	assert.Equal(t, 12.0, rows[0].Values[n])
	assert.Equal(t, 7.0, rows[1].Values[n])

	// the others are in the report of the source, with the file, the line, the cells and the reason in the words of the
	// Single CSV import
	rejected := res.Source.Rejected
	require.Len(t, rejected, 2)
	assert.Equal(t, "a.csv", rejected[0].File)
	assert.Equal(t, 3, rejected[0].Line)
	assert.Equal(t, []string{"12.5", "2", "ok"}, rejected[0].Cells)
	assert.Equal(t, "Column 'Quantity' [number]: Invalid number format '12.5' - integer field cannot contain decimal point", rejected[0].Reason)
	assert.Equal(t, 4, rejected[1].Line)
	assert.Contains(t, rejected[1].Reason, "Column 'Quantity' [number]: Invalid number format 'abc' - cannot parse as integer")
	assert.Contains(t, rejected[1].Reason, "Column 'r' [rating]: Invalid rating '9' - must be a whole number from 0 to 5")
}

func TestCSVImportConfigNumberIsAnIntegerThatFitsTheDatabase(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "n\n2147483647\n2147483648\n-5\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(dto.ColumnConfig{ColumnName: "n", Title: "n", UIDT: "number"})}))
	require.NoError(t, err)
	require.Len(t, res.File.Data.Tables[res.File.Schema.Tables[0].Key].Rows, 2)
	require.Len(t, res.Source.Rejected, 1)
	assert.Contains(t, res.Source.Rejected[0].Reason, "out of range for integer type")
}

func TestCSVImportConfigDecimalAndSymbolNumbersReportWhatTheyCannotRead(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "d,c,y\nx,1,2024\n1.5,abc,20\n2.5,$3,2025\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "d", Title: "d", UIDT: "decimal"},
			dto.ColumnConfig{ColumnName: "c", Title: "c", UIDT: "currency"},
			dto.ColumnConfig{ColumnName: "y", Title: "y", UIDT: "year"},
		)}))
	require.NoError(t, err)
	require.Len(t, res.File.Data.Tables[res.File.Schema.Tables[0].Key].Rows, 1)
	require.Len(t, res.Source.Rejected, 2)
	assert.Contains(t, res.Source.Rejected[0].Reason, "Column 'd' [decimal]: Invalid decimal format 'x' - must be a valid floating point number")
	assert.Contains(t, res.Source.Rejected[1].Reason, "Column 'c' [currency]: Invalid number format 'abc'")
	assert.Contains(t, res.Source.Rejected[1].Reason, "Column 'y' [year]: Invalid year format '20' - must be a four digit year")
}

func TestCSVImportWithoutConfigNeverRejectsARow(t *testing.T) {
	res, err := importCSVWithConfig(t, map[string]string{"a.csv": "n\n1\n1.5\nabc\n"}, nil)
	require.NoError(t, err)
	assert.Empty(t, res.Source.Rejected)
	assert.Len(t, res.File.Data.Tables[res.File.Schema.Tables[0].Key].Rows, 3)
}

func TestCSVImportConfigRefusesWhatItCannotApply(t *testing.T) {
	files := map[string]string{"a.csv": "x,y\n1,2\n"}
	cases := []struct {
		name string
		cfg  map[string]dto.CSVTableConfig
		want string
	}{
		{"a file that is not uploaded", map[string]dto.CSVTableConfig{"zzz.csv": columns(dto.ColumnConfig{ColumnName: "x", UIDT: "text"})}, "zzz.csv"},
		{"no column", map[string]dto.CSVTableConfig{"a.csv": columns()}, "choose at least one column"},
		{"a column that is not in the file", map[string]dto.CSVTableConfig{"a.csv": columns(dto.ColumnConfig{ColumnName: "nope", UIDT: "text"})}, `no column "nope"`},
		{"a type that is not supported", map[string]dto.CSVTableConfig{"a.csv": columns(dto.ColumnConfig{ColumnName: "x", UIDT: "select"})}, "not supported"},
		{"the same column twice", map[string]dto.CSVTableConfig{"a.csv": columns(dto.ColumnConfig{ColumnName: "x", UIDT: "text"}, dto.ColumnConfig{ColumnName: "x", UIDT: "text"})}, `no column "x"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := importCSVWithConfig(t, files, tableOf(tc.cfg))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestCSVImportWithoutConfigIsUnchanged(t *testing.T) {
	res, err := importCSVWithConfig(t, map[string]string{"a.csv": "x,y\n1,2\n"}, nil)
	require.NoError(t, err)
	assert.Len(t, res.File.Schema.Tables[0].Fields, 2)
	res, err = importCSVWithConfig(t, map[string]string{"a.csv": "x,y\n1,2\n"}, &dto.CSVImportConfig{})
	require.NoError(t, err)
	assert.Len(t, res.File.Schema.Tables[0].Fields, 2)
}

func TestCSVImportConfigAttachmentTypeImportsTheFilesOfTheZip(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{
			"a.csv":                "name,file\nAna,attachments/a1_x.pdf\nBob,attachments/a2_y.png|attachments/a1_x.pdf\n",
			"attachments/a1_x.pdf": "PDF",
			"attachments/a2_y.png": "PNG",
		},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
			dto.ColumnConfig{ColumnName: "file", Title: "file", UIDT: "attachment"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	assert.Equal(t, "attachment", fieldByTitle(t, tbl, "file").UIDT)
	rows := res.File.Data.Tables[tbl.Key].Rows
	require.Len(t, rows, 2)
	list, ok := rows[1].Values[fieldByTitle(t, tbl, "file").Key].([]interface{})
	require.True(t, ok)
	assert.Len(t, list, 2)
	assert.Len(t, res.File.Data.Attachments, 2, "each file is listed once")
	assert.Empty(t, res.Source.Rejected)
}

func TestCSVImportConfigAttachmentCellWithAFileThatIsNotInTheZipLeavesOutTheRowAndSaysWhy(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{
			"a.csv":                "name,file\nAna,attachments/a1_x.pdf\nBob,attachments/missing.png\n",
			"attachments/a1_x.pdf": "PDF",
		},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
			dto.ColumnConfig{ColumnName: "file", Title: "file", UIDT: "attachment"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	require.Len(t, res.File.Data.Tables[tbl.Key].Rows, 1)
	require.Len(t, res.Source.Rejected, 1)
	assert.Equal(t, 3, res.Source.Rejected[0].Line)
	assert.Contains(t, res.Source.Rejected[0].Reason, "Column 'file' [attachment]: 'attachments/missing.png' is not a file in the attachments folder of the zip")
}

func TestCSVImportConfigReadsDatesDateTimesAndTimes(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "d,dt,tm\n02/01/2026,2026-12-31 18:30,6:30 PM\n2026-03-04,2026-12-31T18:30:00+05:30,08:05\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "d", Title: "d", UIDT: "date"},
			dto.ColumnConfig{ColumnName: "dt", Title: "dt", UIDT: "datetime"},
			dto.ColumnConfig{ColumnName: "tm", Title: "tm", UIDT: "time"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	assert.Equal(t, "date", fieldByTitle(t, tbl, "d").UIDT)
	rows := res.File.Data.Tables[tbl.Key].Rows
	require.Len(t, rows, 2)
	d, dt, tm := fieldByTitle(t, tbl, "d").Key, fieldByTitle(t, tbl, "dt").Key, fieldByTitle(t, tbl, "tm").Key
	assert.Equal(t, "2026-01-02", rows[0].Values[d])
	assert.Equal(t, "2026-12-31T18:30:00Z", rows[0].Values[dt])
	assert.Equal(t, "18:30:00", rows[0].Values[tm])
	assert.Equal(t, "2026-03-04", rows[1].Values[d])
	assert.Equal(t, "2026-12-31T13:00:00Z", rows[1].Values[dt])
	assert.Equal(t, "08:05:00", rows[1].Values[tm])
}

func TestCSVImportConfigLeavesOutARowWithADateThatCannotBeRead(t *testing.T) {
	res, err := importCSVWithConfig(t,
		map[string]string{"a.csv": "d,tm\n2026-02-30,10:00\n2026-02-28,25:00\n2026-02-28,10:00\n"},
		tableOf(map[string]dto.CSVTableConfig{"a.csv": columns(
			dto.ColumnConfig{ColumnName: "d", Title: "Day", UIDT: "date"},
			dto.ColumnConfig{ColumnName: "tm", Title: "tm", UIDT: "time"},
		)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	require.Len(t, res.File.Data.Tables[tbl.Key].Rows, 1)
	require.Len(t, res.Source.Rejected, 2)
	assert.Equal(t, "Column 'Day' [date]: Column type 'date' expects a date like 2026-12-31, got '2026-02-30'", res.Source.Rejected[0].Reason)
	assert.Contains(t, res.Source.Rejected[1].Reason, "Column 'tm' [time]: Column type 'time' expects a time like 18:30 or 18:30:00, got '25:00'")
}
