package transfer_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// the service says whether a workspace already has a base with a name, which the handler asks before an import starts
type titleTaken interface {
	BaseTitleTaken(ctx context.Context, schemaName, workspaceID, title string) (bool, error)
}

func TestBaseTitleTakenIgnoresCaseAndSpacesAndLooksOnlyInTheWorkspace(t *testing.T) {
	db := newFakeDB()
	id := uuid.New()
	db.bases[id.String()] = tenant.Base{ID: id, WorkspaceID: "ws-1", Title: "Sales CRM"}
	other := uuid.New()
	db.bases[other.String()] = tenant.Base{ID: other, WorkspaceID: "ws-2", Title: "Elsewhere"}

	checker, ok := newService(db).svc.(titleTaken)
	if !ok {
		t.Fatal("the transfer service must say whether a base name is taken")
	}
	cases := []struct {
		workspace, title string
		want             bool
	}{
		{"ws-1", "Sales CRM", true},
		{"ws-1", "  sales crm ", true},
		{"ws-1", "Sales", false},
		{"ws-1", "Elsewhere", false},
		{"ws-2", "elsewhere", true},
	}
	for _, tc := range cases {
		got, err := checker.BaseTitleTaken(context.Background(), "s", tc.workspace, tc.title)
		if err != nil || got != tc.want {
			t.Fatalf("%s %q: got %v, %v; want %v", tc.workspace, tc.title, got, err, tc.want)
		}
	}
}
