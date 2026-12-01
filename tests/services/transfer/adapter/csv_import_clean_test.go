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

func TestCSVImportKeepsTheSpacesWhenTrimIsOff(t *testing.T) {
	rows, _ := cleanedImport(t, &dto.ImportSettings{})
	require.Len(t, rows, 5)
	var first []string
	for _, v := range rows[0].Values {
		first = append(first, v.(string))
	}
	assert.ElementsMatch(t, []string{" Ana ", "  New   York "}, first, "as the Single import: the cell is kept exactly as it is in the file")
}

func TestCSVImportWithoutSettingsStillTrimsTheCells(t *testing.T) {
	rows, _ := cleanedImport(t, nil)
	var first []string
	for _, v := range rows[0].Values {
		first = append(first, v.(string))
	}
	assert.ElementsMatch(t, []string{"Ana", "New   York"}, first)
}

// typedImport imports one csv file with the types chosen in a review and the given switches
func typedImport(t *testing.T, csv string, settings *dto.ImportSettings, cols ...dto.ColumnConfig) ([]dto.BaseExportRow, *dto.ImportSource) {
	t.Helper()
	cfg := columns(cols...)
	cfg.Settings = settings
	res, err := importCSVWithConfig(t, map[string]string{"a.csv": csv}, tableOf(map[string]dto.CSVTableConfig{"a.csv": cfg}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	return res.File.Data.Tables[tbl.Key].Rows, res.Source
}

func TestCSVImportBooleanRejectsWhatTheSingleImportRejects(t *testing.T) {
	col := dto.ColumnConfig{ColumnName: "ok", Title: "ok", UIDT: "boolean"}
	rows, src := typedImport(t, "ok\nyes\nNO\nmaybe\n 1\n", &dto.ImportSettings{}, col)
	require.Len(t, src.Rejected, 2, "'maybe' and ' 1' (spaces kept) are not true/false/yes/no/1/0")
	assert.Contains(t, src.Rejected[0].Reason, "expects true/false/yes/no/1/0, got 'maybe'")
	assert.Len(t, rows, 2)

	rows, src = typedImport(t, "ok\n 1\n", &dto.ImportSettings{TrimSpaces: true}, col)
	assert.Empty(t, src.Rejected, "with Trim extra spaces on, ' 1' is read as 1")
	assert.Len(t, rows, 1)
}

func TestCSVImportEmailNeedsAnAt(t *testing.T) {
	col := dto.ColumnConfig{ColumnName: "mail", Title: "mail", UIDT: "email"}
	rows, src := typedImport(t, "mail\n a@b.com \nnot-an-email\n", &dto.ImportSettings{}, col)
	require.Len(t, src.Rejected, 1)
	assert.Contains(t, src.Rejected[0].Reason, "expects valid email format, got 'not-an-email'")
	require.Len(t, rows, 1)
	for _, v := range rows[0].Values {
		assert.Equal(t, " a@b.com ", v, "the spaces are kept when Trim extra spaces is off")
	}
}

func TestCSVImportYearAndRatingAcceptSpacesAroundTheNumber(t *testing.T) {
	rows, src := typedImport(t, "y,r\n 2020 , 4 \nabc,9\n", &dto.ImportSettings{},
		dto.ColumnConfig{ColumnName: "y", Title: "y", UIDT: "year"},
		dto.ColumnConfig{ColumnName: "r", Title: "r", UIDT: "rating"})
	require.Len(t, rows, 1, "only the row with real numbers is imported")
	require.Len(t, src.Rejected, 1)
	assert.Contains(t, src.Rejected[0].Reason, "Invalid year format 'abc'")
}
