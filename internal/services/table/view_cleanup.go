// Copyright (c) 2026 Aptlogica Technologies Private Limited
// SPDX-License-Identifier: MIT
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"encoding/json"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
)

// viewColumnItemLists are the lists of a view's meta whose items name a column in "column".
// The app saves the column_name there (older data may hold the id or title).
var viewColumnItemLists = []string{"filters", "sorts", "groups", "groupBy"}

// removeColumnFromViews removes a deleted column from the filters, sorts, groups, column widths and
// field config of every view of its table, so no view keeps settings for a field that is gone.
// It is best effort: a failure is logged and does not undo the delete.
func (s tableManagementService) removeColumnFromViews(ctx context.Context, schemaName string, columnData dto.ColumnResponse) {
	lg := logger.Get()
	modelID := columnData.ModelID.String()
	views, err := s.viewService.GetViewsByModelID(ctx, schemaName, modelID)
	if err != nil {
		lg.Warn().Err(err).Str("modelID", modelID).Msg("Could not load views to remove a deleted column from them")
		return
	}
	refs := columnReferences(columnData)
	for _, view := range views {
		meta, changed := stripColumnFromViewMeta(view.Meta, refs)
		if !changed {
			continue
		}
		upd := dto.ViewUpdate{Meta: &meta, UpdatedAt: time.Now().UTC()}
		if _, err := s.viewService.UpdateView(ctx, schemaName, view.ID.String(), upd); err != nil {
			lg.Warn().Err(err).Str("viewID", view.ID.String()).Msg("Could not remove a deleted column from a view")
		}
	}
}

// columnReferences are the values a view may use to name a column: its id, column name and title.
func columnReferences(col dto.ColumnResponse) map[string]struct{} {
	refs := map[string]struct{}{}
	for _, v := range []string{col.ID.String(), col.ColumnName, col.Title} {
		if v != "" {
			refs[v] = struct{}{}
		}
	}
	return refs
}

// stripColumnFromViewMeta returns a copy of a view's meta without the entries that refer to the
// column, and whether anything was removed. The given meta is not changed.
func stripColumnFromViewMeta(meta map[string]interface{}, refs map[string]struct{}) (map[string]interface{}, bool) {
	out, ok := copyViewMeta(meta)
	if !ok {
		return meta, false
	}
	changed := false
	for _, key := range viewColumnItemLists {
		if stripListItems(out, key, "column", refs) {
			changed = true
		}
	}
	if stripListItems(out, "fieldConfig", "id", refs) {
		changed = true
	}
	if stripColumnWidths(out, refs) {
		changed = true
	}
	return out, changed
}

// copyViewMeta returns a deep copy of a view's meta (through JSON), and false when there is nothing to copy
// or it cannot be copied.
func copyViewMeta(meta map[string]interface{}) (map[string]interface{}, bool) {
	if len(meta) == 0 {
		return nil, false
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, false
	}
	out := map[string]interface{}{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return out, true
}

// stripListItems removes from the list meta[key] the items whose field is one of refs, and says whether
// any was removed. A key that is not a list is left as it is.
func stripListItems(meta map[string]interface{}, key, field string, refs map[string]struct{}) bool {
	list, ok := meta[key].([]interface{})
	if !ok {
		return false
	}
	kept := dropItems(list, field, refs)
	if len(kept) == len(list) {
		return false
	}
	meta[key] = kept
	return true
}

// stripColumnWidths removes the widths saved for the column from meta["columnWidths"], and says whether
// any was removed.
func stripColumnWidths(meta map[string]interface{}, refs map[string]struct{}) bool {
	widths, ok := meta["columnWidths"].(map[string]interface{})
	if !ok {
		return false
	}
	changed := false
	for ref := range refs {
		if _, has := widths[ref]; has {
			delete(widths, ref)
			changed = true
		}
	}
	return changed
}

// dropItems returns the items of list whose field is not one of refs.
func dropItems(list []interface{}, field string, refs map[string]struct{}) []interface{} {
	kept := make([]interface{}, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]interface{}); ok {
			if v, isStr := m[field].(string); isStr {
				if _, hit := refs[v]; hit {
					continue
				}
			}
		}
		kept = append(kept, item)
	}
	return kept
}
