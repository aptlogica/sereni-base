package step1a_test

// A base import against Postgres: every imported table keeps its auto-generated uuid id, and links, kanban card order
// and source columns follow the new rows.

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestImportBase_GeneratesUUIDIds(t *testing.T) {
	h := newHarness(t, true)
	ctx := context.Background()
	tables := h.svc.tables.Tables
	bases := services.NewBaseManagementService(h.db, services.NewBaseService(h.db), tables, services.NewModelService(h.db), nil)
	transfer := services.NewBaseTransferService(bases, tables, h.svc.tables.PrimaryKeys, nil, nil, h.svc.tables.Constraints, nil)
	rows := tables.(interface {
		CreateRowsWithValues(ctx context.Context, schemaName, modelID string, rows []map[string]interface{}, createdBy, updatedBy string) ([]dto.RecordResponse, error)
	})

	// one table keyed by the default id, linked to one with a key of its own and one with a key of two fields
	type table struct {
		model dto.ModelResponse
		name  dto.ColumnResponse
		keys  []string
	}
	newTable := func(title string, keyFields int) table {
		created, err := tables.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{BaseID: h.baseID, WorkspaceID: h.workspaceID, Title: title, CreatedBy: h.ownerID}, h.schema)
		require.NoError(t, err)
		name, err := tables.AddColumn(ctx, h.schema, dto.AddColumnRequest{ModelID: created.Model.ID, BaseID: uuid.MustParse(h.baseID), Title: "Name", UIDT: "text", CreatedBy: h.ownerID})
		require.NoError(t, err)
		code, err := tables.AddColumn(ctx, h.schema, dto.AddColumnRequest{ModelID: created.Model.ID, BaseID: uuid.MustParse(h.baseID), Title: "Code", UIDT: "number", CreatedBy: h.ownerID})
		require.NoError(t, err)
		if keyFields > 0 {
			_, err = h.svc.tables.PrimaryKeys.Update(ctx, h.schema, created.Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{name.ID.String(), code.ID.String()}[:keyFields]})
			require.NoError(t, err)
		}
		recs, err := rows.CreateRowsWithValues(ctx, h.schema, created.Model.ID.String(), []map[string]interface{}{
			{name.ID.String(): title + " A", code.ID.String(): 1}, {name.ID.String(): title + " B", code.ID.String(): 2},
		}, h.ownerID, h.ownerID)
		require.NoError(t, err)
		return table{created.Model, name, []string{recs[0].Record["row_key"].(string), recs[1].Record["row_key"].(string)}}
	}
	people, cities, shops := newTable("People", 0), newTable("Cities", 1), newTable("Shops", 2)
	for title, to := range map[string]table{"City": cities, "Shop": shops} {
		link, err := tables.AddColumn(ctx, h.schema, dto.AddColumnRequest{ModelID: people.model.ID, BaseID: uuid.MustParse(h.baseID), Title: title, UIDT: "links", CreatedBy: h.ownerID,
			Meta: map[string]interface{}{"relation": map[string]interface{}{"with": to.model.ID.String(), "type": "many-to-many"}}})
		require.NoError(t, err)
		_, err = tables.UpdateRawDataForLinks(ctx, h.schema, dto.UpdateRowDataLinksRequest{ModelID: people.model.ID.String(), ColumnId: link.ID.String(),
			SourceRowId: people.keys[0], TargetRowId: to.keys[1], Action: "link", UpdatedBy: h.ownerID})
		require.NoError(t, err)
	}
	_, err := tables.CreateView(ctx, h.schema, dto.CreateViewRequest{ModelID: people.model.ID, BaseID: uuid.MustParse(h.baseID), Title: "Board", Type: "kanban",
		Meta: &map[string]interface{}{"view_target_field": people.name.ID.String(), "cardOrder": map[string]interface{}{"S": []interface{}{people.keys[1], people.keys[0]}}}})
	require.NoError(t, err)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	h.exec(fmt.Sprintf(`UPDATE "%s"."%s" SET created_time = $1`, h.schema, people.model.Alias), old)

	exported, err := transfer.ExportBase(ctx, h.schema, h.baseID, dto.ExportBaseOptions{IncludeData: true, IncludeSystemColumns: true})
	require.NoError(t, err)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)

	for _, numericIDs := range []bool{false, true} {
		t.Run(fmt.Sprintf("file with numeric ids %v", numericIDs), func(t *testing.T) {
			var file dto.BaseExportFile
			require.NoError(t, json.Unmarshal(raw, &file))
			if numericIDs {
				// a file exported before ids were uuids
				for _, tbl := range file.Schema.Tables {
					for i := range tbl.Fields {
						if f := &tbl.Fields[i]; f.ColumnName == constant.PrimaryKeyIDColumn {
							f.UIDT, f.DT = "number", "BIGSERIAL"
							for n, row := range file.Data.Tables[tbl.Key].Rows {
								row.Values[f.Key] = float64(n + 1)
							}
						}
					}
				}
			}
			res, err := transfer.ImportBase(ctx, h.schema, h.workspaceID, h.ownerID, &file, dto.ImportBaseOptions{IncludeData: true, IncludeSystemColumns: true})
			require.NoError(t, err)
			require.Empty(t, res.Warnings)

			imported, err := tables.GetModelByBaseID(ctx, h.schema, res.BaseID)
			require.NoError(t, err)
			require.Len(t, imported, 3)
			for _, tbl := range imported {
				cols, err := tables.GetColumnsByModelID(ctx, h.schema, tbl.Model.ID.String())
				require.NoError(t, err)
				ids := 0
				for _, c := range cols {
					if c.Title == "Id" {
						ids++
						cfg, _ := dto.IDGenerationFromMeta(c.Meta)
						require.Equal(t, constant.UIDTUUID, c.UIDT)
						require.Equal(t, constant.IDModeAuto, cfg.Mode)
					}
				}
				require.Equal(t, 1, ids, "one Id field per table")
				var dbType string
				require.NoError(t, h.db.DB.QueryRow(`SELECT data_type FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 AND column_name = 'id'`, h.schema, tbl.Model.Alias).Scan(&dbType))
				require.Equal(t, "uuid", dbType)

				recs, err := tables.GetAllRecords(ctx, h.schema, tbl.Model.ID.String())
				require.NoError(t, err)
				require.Len(t, recs.Records, 2)
				for _, rec := range recs.Records {
					id := fmt.Sprint(rec["id"])
					require.NoError(t, uuid.Validate(id))
					require.NotContains(t, people.keys, id)
				}
				if tbl.Model.Title != "People" {
					continue
				}
				first := recs.Records[0]
				require.Contains(t, fmt.Sprint(first["created_time"]), "2020-01-02T03:04:05")
				for _, c := range cols {
					if c.Title == "City" || c.Title == "Shop" {
						links, _ := first[c.ColumnName].([]interface{})
						require.Len(t, links, 1, c.Title)
						values := []string{}
						for _, v := range links[0].(map[string]interface{}) {
							values = append(values, fmt.Sprint(v))
						}
						require.ElementsMatch(t, map[string][]string{"City": {"Cities B"}, "Shop": {"Shops B", "2"}}[c.Title], values)
					}
				}
				views, err := tables.GetViewsByModelID(ctx, h.schema, tbl.Model.ID.String())
				require.NoError(t, err)
				found := false
				for _, v := range views {
					if v.Title == "Board" {
						found = true
						require.Equal(t, map[string]interface{}{"S": []interface{}{recs.Records[1]["row_key"], first["row_key"]}}, (*v.Meta)["cardOrder"])
					}
				}
				require.True(t, found)
			}
		})
	}
}
