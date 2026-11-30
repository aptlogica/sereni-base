package adapter_test

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cleanCSV = "name,city\n Ana ,  New   York \n\n,\nBob,Paris\n Ana ,  New   York \nBob,Paris\n"

func cleanedImport(t *testing.T, settings *dto.ImportSettings) (rows []dto.BaseExportRow, src *dto.ImportSource) {
	t.Helper()
	cfg := columns(
		dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "city", Title: "city", UIDT: "text"},
	)
	cfg.Settings = settings
	res, err := importCSVWithConfig(t, map[string]string{"a.csv": cleanCSV}, tableOf(map[string]dto.CSVTableConfig{"a.csv": cfg}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	return res.File.Data.Tables[tbl.Key].Rows, res.Source
}

func TestCSVImportWithoutSettingsReadsAsBefore(t *testing.T) {
	rows, src := cleanedImport(t, nil)
	assert.Len(t, rows, 4, "blank rows are left out, repeated rows are kept")
	assert.Equal(t, 1, src.EmptyRows)
	assert.Equal(t, 2, src.DuplicateRows)
}

func TestCSVImportWithAllSwitchesOffKeepsEveryRow(t *testing.T) {
	rows, src := cleanedImport(t, &dto.ImportSettings{})
	assert.Len(t, rows, 5, "as the Single import: nothing is cleaned")
	assert.Zero(t, src.EmptyRows)
}

func TestCSVImportTrimsTheCells(t *testing.T) {
	rows, _ := cleanedImport(t, &dto.ImportSettings{TrimSpaces: true})
	require.Len(t, rows, 5)
	var first []string
	for _, v := range rows[0].Values {
		first = append(first, v.(string))
	}
	assert.ElementsMatch(t, []string{"Ana", "New   York"}, first)
}

func TestCSVImportRemovesBlankRows(t *testing.T) {
	rows, src := cleanedImport(t, &dto.ImportSettings{TrimSpaces: true, RemoveEmptyRows: true})
	assert.Len(t, rows, 4)
	assert.Equal(t, 1, src.EmptyRows)
}

func TestCSVImportRemovesRepeatedRowsAndKeepsTheFirst(t *testing.T) {
	rows, src := cleanedImport(t, &dto.ImportSettings{TrimSpaces: true, RemoveEmptyRows: true, RemoveDuplicateRecords: true})
	require.Len(t, rows, 2)
	assert.Equal(t, 2, src.DuplicateRows)
	// the rows kept are the first of each: the line they came from is the earlier one
	assert.Equal(t, 2, src.Rows[rows[0].RID].Line)
	assert.Equal(t, 5, src.Rows[rows[1].RID].Line)
}
