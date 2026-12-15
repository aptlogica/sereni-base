package adapter_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/xlsx"
	"github.com/aptlogica/sereni-base/internal/services/transfer/formats"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

// twoSheetBook is a workbook of a sheet of students and a sheet of sources, as bytes
func twoSheetBook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	require.NoError(t, f.SetSheetName("Sheet1", "Students"))
	require.NoError(t, f.SetSheetRow("Students", "A1", &[]interface{}{"name", "age", "city"}))
	require.NoError(t, f.SetSheetRow("Students", "A2", &[]interface{}{"Ana", 31, "Pune"}))
	require.NoError(t, f.SetSheetRow("Students", "A3", &[]interface{}{"Bob", "12.5", "Delhi"}))
	require.NoError(t, f.SetSheetRow("Students", "A4", &[]interface{}{"Ana", 31, "Pune"}))
	_, err := f.NewSheet("Sources")
	require.NoError(t, err)
	require.NoError(t, f.SetSheetRow("Sources", "A1", &[]interface{}{"id", "note"}))
	require.NoError(t, f.SetSheetRow("Sources", "A2", &[]interface{}{"s1", "x"}))
	var buf bytes.Buffer
	require.NoError(t, f.Write(&buf))
	return buf.Bytes()
}

func importXLSXWithConfig(t *testing.T, data []byte, cfg *dto.CSVImportConfig) (*adapter.ImportResult, error) {
	t.Helper()
	a, ok := formats.Registry().Get(xlsx.Name)
	require.True(t, ok)
	return a.Import(context.Background(), bytes.NewReader(data), int64(len(data)), adapter.ImportOptions{Filename: "book.xlsx", Config: cfg})
}

func TestXLSXImportConfigImportsTheListedColumnsOfASheetByItsName(t *testing.T) {
	res, err := importXLSXWithConfig(t, twoSheetBook(t), tableOf(map[string]dto.CSVTableConfig{"Students": columns(
		dto.ColumnConfig{ColumnName: "name", Title: "Student", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "city", Title: "city", UIDT: "text"},
	)}))
	require.NoError(t, err)
	require.Len(t, res.File.Schema.Tables, 2)
	students := res.File.Schema.Tables[0]
	require.Len(t, students.Fields, 2)
	assert.Equal(t, "Student", students.Fields[0].Title)
	// the sheet that is not named is imported whole
	assert.Len(t, res.File.Schema.Tables[1].Fields, 2)
}

func TestXLSXImportConfigRejectsARowWhoseCellDoesNotFitItsType(t *testing.T) {
	res, err := importXLSXWithConfig(t, twoSheetBook(t), tableOf(map[string]dto.CSVTableConfig{"Students": columns(
		dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "age", Title: "age", UIDT: "number"},
	)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	assert.Len(t, res.File.Data.Tables[tbl.Key].Rows, 2, "the row with 12.5 in a number column is left out")
	require.Len(t, res.Source.Rejected, 1)
	assert.Equal(t, "Students", res.Source.Rejected[0].File)
	assert.Equal(t, 3, res.Source.Rejected[0].Line)
	assert.Contains(t, res.Source.Rejected[0].Reason, "integer field cannot contain decimal point")
}

func TestXLSXImportConfigCleansTheRowsOfASheet(t *testing.T) {
	cfg := columns(
		dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "city", Title: "city", UIDT: "text"},
	)
	cfg.Settings = &dto.ImportSettings{RemoveDuplicateRecords: true}
	res, err := importXLSXWithConfig(t, twoSheetBook(t), tableOf(map[string]dto.CSVTableConfig{"Students": cfg}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	// the third row repeats the first on the chosen columns
	assert.Len(t, res.File.Data.Tables[tbl.Key].Rows, 2)
	assert.Equal(t, 1, res.Source.DuplicateRows)
}

func TestXLSXImportConfigIgnoresASheetTheWorkbookDoesNotHave(t *testing.T) {
	// a review can list a sheet the import leaves out (a hidden sheet), so a name that is not a sheet is not an error
	res, err := importXLSXWithConfig(t, twoSheetBook(t), tableOf(map[string]dto.CSVTableConfig{"Hidden": columns(
		dto.ColumnConfig{ColumnName: "x", Title: "x", UIDT: "text"},
	)}))
	require.NoError(t, err)
	assert.Len(t, res.File.Schema.Tables, 2)
}

func TestXLSXImportConfigNamesTheSheetWhenAColumnIsMissing(t *testing.T) {
	_, err := importXLSXWithConfig(t, twoSheetBook(t), tableOf(map[string]dto.CSVTableConfig{"Students": columns(
		dto.ColumnConfig{ColumnName: "nope", Title: "nope", UIDT: "text"},
	)}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Students has no column")
}
