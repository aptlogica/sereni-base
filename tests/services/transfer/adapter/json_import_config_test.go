package adapter_test

import (
	"archive/zip"
	"bytes"
	"context"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/jsonfmt"
	"github.com/aptlogica/sereni-base/internal/services/transfer/formats"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const studentsJSON = `[{"name":"Ana","age":31,"city":"Pune"},{"name":"Bob","age":"12.5","city":"Delhi"},{"name":"Ana","age":31,"city":"Pune"}]`

func importJSONWithConfig(t *testing.T, filename string, data []byte, cfg *dto.CSVImportConfig) (*adapter.ImportResult, error) {
	t.Helper()
	a, ok := formats.Registry().Get(jsonfmt.Name)
	require.True(t, ok)
	return a.Import(context.Background(), bytes.NewReader(data), int64(len(data)), adapter.ImportOptions{Filename: filename, Config: cfg})
}

func zipOfJSON(t *testing.T, files map[string]string, order ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range order {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(files[name]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestJSONImportConfigAppliesToASingleFileByItsNameWithoutExtension(t *testing.T) {
	cfg := columns(
		dto.ColumnConfig{ColumnName: "name", Title: "Student", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "city", Title: "city", UIDT: "text"},
	)
	cfg.Settings = &dto.ImportSettings{RemoveDuplicateRecords: true}
	res, err := importJSONWithConfig(t, "students.json", []byte(studentsJSON), tableOf(map[string]dto.CSVTableConfig{"students": cfg}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	require.Len(t, tbl.Fields, 2)
	assert.Equal(t, "Student", tbl.Fields[0].Title)
	assert.Len(t, res.File.Data.Tables[tbl.Key].Rows, 2, "the third row repeats the first")
	assert.Equal(t, 1, res.Source.DuplicateRows)
}

func TestJSONImportConfigAppliesPerTableInAZipAndLeavesOtherTablesWhole(t *testing.T) {
	data := zipOfJSON(t, map[string]string{"students.json": studentsJSON, "classes.json": `[{"title":"Maths","room":"A1"}]`}, "students.json", "classes.json")
	res, err := importJSONWithConfig(t, "Imported JSON.zip", data, tableOf(map[string]dto.CSVTableConfig{"students": columns(
		dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
	)}))
	require.NoError(t, err)
	require.Len(t, res.File.Schema.Tables, 2)
	assert.Len(t, res.File.Schema.Tables[0].Fields, 1)
	assert.Len(t, res.File.Schema.Tables[1].Fields, 2)
}

func TestJSONImportConfigRejectsARowWhoseCellDoesNotFitItsType(t *testing.T) {
	res, err := importJSONWithConfig(t, "students.json", []byte(studentsJSON), tableOf(map[string]dto.CSVTableConfig{"students": columns(
		dto.ColumnConfig{ColumnName: "name", Title: "name", UIDT: "text"},
		dto.ColumnConfig{ColumnName: "age", Title: "age", UIDT: "number"},
	)}))
	require.NoError(t, err)
	tbl := res.File.Schema.Tables[0]
	assert.Len(t, res.File.Data.Tables[tbl.Key].Rows, 2)
	require.Len(t, res.Source.Rejected, 1)
	assert.Equal(t, "students", res.Source.Rejected[0].File)
	assert.Equal(t, 3, res.Source.Rejected[0].Line)
}

func TestJSONImportConfigIgnoresATableThatIsNotThere(t *testing.T) {
	res, err := importJSONWithConfig(t, "students.json", []byte(studentsJSON), tableOf(map[string]dto.CSVTableConfig{"other": columns(
		dto.ColumnConfig{ColumnName: "x", Title: "x", UIDT: "text"},
	)}))
	require.NoError(t, err)
	assert.Len(t, res.File.Schema.Tables[0].Fields, 3)
}

func TestJSONImportConfigNamesTheTableWhenAColumnIsMissing(t *testing.T) {
	_, err := importJSONWithConfig(t, "students.json", []byte(studentsJSON), tableOf(map[string]dto.CSVTableConfig{"students": columns(
		dto.ColumnConfig{ColumnName: "nope", Title: "nope", UIDT: "text"},
	)}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "students has no column")
}
