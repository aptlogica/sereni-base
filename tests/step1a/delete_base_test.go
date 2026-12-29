package step1a_test

// Deleting a base or a workspace also deletes the tables that hold its records (G53), and no others.

import (
	"context"
	"fmt"
	"testing"

	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/aptlogica/sereni-base/internal/dto"
)

func TestDeletingABaseDeletesItsRecords(t *testing.T) {
	h := newHarness(t, true)
	ctx := context.Background()
	tables := h.svc.tables.Tables
	bases := services.NewBaseManagementService(h.db, services.NewBaseService(h.db), tables, services.NewModelService(h.db), nil)
	workspaces := services.NewWorkspaceManagementService(h.db, services.NewWorkspaceService(h.db), nil, bases, tables, nil)

	newBase := func(workspaceID, title string) string {
		id := uuid.NewString()
		h.exec(fmt.Sprintf(`INSERT INTO "%s".bases (id, workspace_id, title, created_by) VALUES ($1, $2, $3, $4)`, h.schema), id, workspaceID, title, h.ownerID)
		return id
	}
	newTable := func(workspaceID, baseID, title string) dto.TableResponse {
		out, err := tables.CreateTableWithDefaults(ctx, dto.CreateTableRequest{BaseID: baseID, WorkspaceID: workspaceID, Title: title, CreatedBy: h.ownerID}, h.schema)
		require.NoError(t, err)
		return out
	}
	exists := func(table dto.TableResponse) bool {
		var found bool
		require.NoError(t, h.db.DB.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, fmt.Sprintf(`"%s"."%s"`, h.schema, table.Model.Alias)).Scan(&found))
		return found
	}
	count := func(what string) (n int) {
		require.NoError(t, h.db.DB.QueryRow(fmt.Sprintf(`SELECT count(*) FROM "%s".%s`, h.schema, what)).Scan(&n))
		return n
	}

	otherWorkspace := uuid.NewString()
	h.exec(fmt.Sprintf(`INSERT INTO "%s".workspaces (id, title, slug) VALUES ($1, 'Other', $2)`, h.schema), otherWorkspace, "other-"+otherWorkspace[:8])
	second, elsewhere := newBase(h.workspaceID, "Second"), newBase(otherWorkspace, "Elsewhere")
	orders, customers := newTable(h.workspaceID, h.baseID, "Orders"), newTable(h.workspaceID, h.baseID, "Customers")
	kept, far := newTable(h.workspaceID, second, "Kept"), newTable(otherWorkspace, elsewhere, "Far")
	_, err := tables.AddColumn(ctx, h.schema, dto.AddColumnRequest{ModelID: orders.Model.ID, BaseID: uuid.MustParse(h.baseID), Title: "Customer", UIDT: "links", CreatedBy: h.ownerID,
		Meta: map[string]interface{}{"relation": map[string]interface{}{"with": customers.Model.ID.String(), "type": "many-to-many"}}})
	require.NoError(t, err)

	require.NoError(t, bases.DeleteBase(ctx, h.schema, h.baseID))
	require.False(t, exists(orders))
	require.False(t, exists(customers))
	require.True(t, exists(kept), "a table of another base")
	require.True(t, exists(far))
	require.Equal(t, 2, count("bases"))
	require.Error(t, bases.DeleteBase(ctx, h.schema, h.baseID), "the base is gone")

	require.NoError(t, workspaces.Delete(ctx, h.schema, h.workspaceID))
	require.False(t, exists(kept))
	require.True(t, exists(far), "a table of another workspace")
	require.Equal(t, 1, count("bases"))
	require.Equal(t, 1, count("models"))

	// Nothing that holds records is left except the table of the other workspace
	var left int
	require.NoError(t, h.db.DB.QueryRow(`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name ~ '_[0-9]{6,}'`, h.schema).Scan(&left))
	require.Equal(t, 1, left)
}
