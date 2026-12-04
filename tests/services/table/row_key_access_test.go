package table_test

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Records are found through the table's primary key columns: the org table is keyed by (code, yr), has no id
// column, and a record is named by its row key.

func filterValues(where dbModels.ComplexFilter) map[string]interface{} {
	out := map[string]interface{}{}
	for _, f := range where.Filters {
		out[f.Column] = f.Value
	}
	return out
}

func TestDeleteRow_FindsTheRecordByItsKeyColumns(t *testing.T) {
	t.Run("a composite row key is split into the key columns", func(t *testing.T) {
		w := newWriteFixture(t)
		var read dbModels.QueryParams
		w.table.On("GetTableData", `"schema"."org"`, mock.Anything).
			Run(func(args mock.Arguments) { read = args.Get(1).(dbModels.QueryParams) }).
			Return([]map[string]interface{}{{"code": "HR", "yr": 2026.0}}, nil)
		var deleted dbModels.ComplexFilter
		w.table.On("DeleteByColumns", `"schema"."org"`, mock.Anything).
			Run(func(args mock.Arguments) { deleted = args.Get(1).(dbModels.ComplexFilter) }).
			Return(int64(1), nil)

		err := w.svc.DeleteRow(context.Background(), relSchema, dto.DeleteRowDataRequest{ModelID: w.modelID.String(), RowId: orgRowKey("HR", "2026")})

		require.NoError(t, err)
		assert.Equal(t, map[string]interface{}{"code": "HR", "yr": "2026"}, filterValues(dbModels.ComplexFilter{Filters: read.Filters}))
		assert.Equal(t, map[string]interface{}{"code": "HR", "yr": "2026"}, filterValues(deleted))
		for _, f := range deleted.Filters {
			assert.NotEqual(t, "id", f.Column, "no id column is assumed")
		}
	})

	t.Run("a key that does not fit the table's key columns is refused", func(t *testing.T) {
		w := newWriteFixture(t)

		for _, rowID := range []string{"42", "k1.not-base64!", "0190f1a2-7b3c-7d4e-8f50-123456789abc"} {
			err := w.svc.DeleteRow(context.Background(), relSchema, dto.DeleteRowDataRequest{ModelID: w.modelID.String(), RowId: rowID})
			assert.ErrorIs(t, err, app_errors.RowIDInvalid, rowID)
		}
		w.table.AssertNotCalled(t, "DeleteByColumns", mock.Anything, mock.Anything)
	})

	t.Run("a missing record is not found", func(t *testing.T) {
		w := newWriteFixture(t)
		w.table.On("GetTableData", `"schema"."org"`, mock.Anything).Return([]map[string]interface{}{}, nil)

		err := w.svc.DeleteRow(context.Background(), relSchema, dto.DeleteRowDataRequest{ModelID: w.modelID.String(), RowId: orgRowKey("HR", "2026")})

		assert.ErrorIs(t, err, app_errors.RowNotFound)
	})
}

func TestBulkDeleteRows_CompositeKeys(t *testing.T) {
	w := newWriteFixture(t)
	w.sql.ExpectExec(regexp.QuoteMeta(`DELETE FROM "schema"."org" WHERE ("code"::text, "yr"::text) IN (($1, $2), ($3, $4))`)).
		WithArgs("HR", "2026", "OPS", "2027").
		WillReturnResult(sqlmock.NewResult(0, 2))

	count, err := w.svc.BulkDeleteRows(context.Background(), relSchema, dto.BulkDeleteRowsRequest{
		ModelID: w.modelID.String(), RowIds: []string{orgRowKey("HR", "2026"), orgRowKey("OPS", "2027")},
	})

	require.NoError(t, err)
	assert.Equal(t, 2, count)
}

func TestBulkDeleteRows_InvalidKeyDeletesNothing(t *testing.T) {
	w := newWriteFixture(t)

	_, err := w.svc.BulkDeleteRows(context.Background(), relSchema, dto.BulkDeleteRowsRequest{
		ModelID: w.modelID.String(), RowIds: []string{orgRowKey("HR", "2026"), "plain"},
	})

	assert.ErrorIs(t, err, app_errors.RowIDInvalid)
}

func TestUpdateRowValues_ReturnsTheRowKey(t *testing.T) {
	w := newWriteFixture(t)
	var where dbModels.ComplexFilter
	w.table.On("UpdateByColumns", `"schema"."org"`, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { where = args.Get(1).(dbModels.ComplexFilter) }).
		Return(map[string]interface{}{"code": "HR", "yr": 2026.0, "notes": "n"}, nil)

	out, err := w.svc.(rowValuesService).UpdateRowValues(context.Background(), relSchema, w.modelID.String(), orgRowKey("HR", "2026"),
		map[string]interface{}{w.notes.ID.String(): "n"}, "u1")

	require.NoError(t, err)
	assert.Equal(t, orgRowKey("HR", "2026"), out.Record["row_key"])
	assert.Equal(t, map[string]interface{}{"code": "HR", "yr": "2026"}, filterValues(where))
}

func TestCreatedRecordsCarryTheirRowKey(t *testing.T) {
	w := newWriteFixture(t)
	w.sql.ExpectQuery(insertDuplicateQuery).WillReturnRows(sqlmock.NewRows([]string{"title", "key"}))
	w.table.On("CreateRecord", `"schema"."org"`, mock.Anything).Return(map[string]interface{}{"code": "HR", "yr": 2026.0}, nil)

	rows, err := w.insert(map[string]interface{}{w.code.ID.String(): "HR", w.year.ID.String(): 2026.0})

	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, orgRowKey("HR", "2026"), rows[0].Record["row_key"])
}

func TestGetRecordsWithLookups_AddsRowKeys(t *testing.T) {
	w := newWriteFixture(t)
	w.table.On("GetByFunction", mock.Anything, "public.get_table_data_with_lookups", mock.Anything).
		Return([]map[string]interface{}{{"get_table_data_with_lookups": []interface{}{
			map[string]interface{}{"code": "HR", "yr": float64(2026)},
			map[string]interface{}{"code": "OPS", "yr": float64(2027)},
		}}}, nil)

	out, err := w.svc.GetAllRecords(context.Background(), relSchema, w.modelID.String())

	require.NoError(t, err)
	require.Len(t, out.Records, 2)
	assert.Equal(t, orgRowKey("HR", "2026"), out.Records[0]["row_key"])
	assert.Equal(t, orgRowKey("OPS", "2027"), out.Records[1]["row_key"])
}
