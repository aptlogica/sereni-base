package services

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/google/uuid"
)

func TestStripColumnFromViewMeta(t *testing.T) {
	id := uuid.New()
	refs := columnReferences(dto.ColumnResponse{ID: id, ColumnName: "lookup_1", Title: "Lookup 1"})
	meta := map[string]interface{}{
		"filters": []interface{}{
			map[string]interface{}{"column": "lookup_1", "operator": "is equal", "value": "6"},
			map[string]interface{}{"column": "price", "operator": "is equal", "value": "1"},
		},
		"sorts":        []interface{}{map[string]interface{}{"column": "Lookup 1", "direction": "asc"}},
		"groupBy":      []interface{}{map[string]interface{}{"column": id.String()}},
		"columnWidths": map[string]interface{}{"lookup_1": 120, "price": 90},
		"fieldConfig":  []interface{}{map[string]interface{}{"id": id.String()}, map[string]interface{}{"id": "x"}},
	}

	out, changed := stripColumnFromViewMeta(meta, refs)
	if !changed {
		t.Fatal("expected the meta to change")
	}
	if got := len(out["filters"].([]interface{})); got != 1 {
		t.Fatalf("filters = %d, want 1", got)
	}
	if got := len(out["sorts"].([]interface{})); got != 0 {
		t.Fatalf("sorts = %d, want 0", got)
	}
	if got := len(out["groupBy"].([]interface{})); got != 0 {
		t.Fatalf("groupBy = %d, want 0", got)
	}
	if _, has := out["columnWidths"].(map[string]interface{})["lookup_1"]; has {
		t.Fatal("column width should be removed")
	}
	if got := len(out["fieldConfig"].([]interface{})); got != 1 {
		t.Fatalf("fieldConfig = %d, want 1", got)
	}
	if len(meta["filters"].([]interface{})) != 2 {
		t.Fatal("input meta must not be modified")
	}
}

func TestStripColumnFromViewMetaUnchanged(t *testing.T) {
	refs := columnReferences(dto.ColumnResponse{ID: uuid.New(), ColumnName: "gone"})
	meta := map[string]interface{}{"filters": []interface{}{map[string]interface{}{"column": "price"}}}
	if _, changed := stripColumnFromViewMeta(meta, refs); changed {
		t.Fatal("meta without the column must not change")
	}
	if _, changed := stripColumnFromViewMeta(nil, refs); changed {
		t.Fatal("nil meta must not change")
	}
}
