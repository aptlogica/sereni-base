package step1a_test

// The default id is generated, so an empty row can be saved. Once people set it to manual it is a key like any other:
// a record without it is refused instead of getting an id from the database default.

import (
	"context"
	"errors"
	"testing"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestManualID_IsRequired(t *testing.T) {
	h := newHarness(t, true)
	ctx := context.Background()
	tables := h.svc.tables.Tables
	upserter := tables.(interface {
		UpsertRowValues(ctx context.Context, schemaName, modelID, rowID string, values map[string]interface{}, user string) (dto.RecordResponse, error)
	})
	table, err := tables.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{BaseID: h.baseID, WorkspaceID: h.workspaceID, Title: "Items", CreatedBy: h.ownerID}, h.schema)
	require.NoError(t, err)
	model := table.Model.ID.String()
	var idColumn string
	for _, c := range table.Columns {
		if c.ColumnName == constant.PrimaryKeyIDColumn {
			idColumn = c.ID.String()
		}
	}
	addEmpty := func() error {
		_, err := tables.CreateRow(ctx, h.schema, dto.CreateRowRequest{ModelID: model, CreatedBy: h.ownerID})
		return err
	}
	code := func(err error) string {
		t.Helper()
		var apiErr *app_errors.APIError
		require.True(t, errors.As(err, &apiErr), "want APIError, got %v", err)
		return apiErr.Code
	}

	require.NoError(t, addEmpty(), "an auto id is generated")

	meta := map[string]interface{}{constant.MetaIDGenerationKey: map[string]interface{}{"mode": constant.IDModeManual}}
	_, err = tables.UpdateColumn(ctx, h.schema, idColumn, dto.ColumnUpdate{Meta: &meta, UpdatedBy: h.ownerID})
	require.NoError(t, err)

	require.Equal(t, "PKY_1007", code(addEmpty()))
	_, err = upserter.UpsertRowValues(ctx, h.schema, model, "", map[string]interface{}{}, h.ownerID)
	require.Equal(t, "PKY_1007", code(err))

	id := uuid.NewString()
	saved, err := upserter.UpsertRowValues(ctx, h.schema, model, "", map[string]interface{}{idColumn: id}, h.ownerID)
	require.NoError(t, err)
	require.Equal(t, id, saved.Record["row_key"])
	_, err = upserter.UpsertRowValues(ctx, h.schema, model, "", map[string]interface{}{idColumn: id}, h.ownerID)
	require.Equal(t, "PKY_1008", code(err))
}
