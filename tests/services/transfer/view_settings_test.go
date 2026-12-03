// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package transfer_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// Each kind of view saves its field settings in its own way: by column_name (filters, sorts, groups, column widths), by column
// id (the field a kanban stacks by, a gallery's attachment field, a calendar's date field, a gantt chart's fields) or by
// record id (the order of kanban cards). All of them have to come out of an export and an import pointing at the new base.
func TestViewSettingsOfEveryViewTypeSurviveExportAndImport(t *testing.T) {
	c := seedCRM(t)
	ctx := context.Background()
	cols, err := c.db.GetColumnsByModelID(ctx, "s", c.customers)
	must(t, err)
	var name dto.ColumnResponse
	for _, col := range cols {
		if col.Title == "Name" {
			name = col
		}
	}
	recs, err := c.db.GetAllRecords(ctx, "s", c.customers)
	must(t, err)
	if len(recs.Records) < 2 {
		t.Fatalf("need two rows, have %d", len(recs.Records))
	}
	first, second := cellText(recs.Records[0]["id"]), cellText(recs.Records[1]["id"])

	model, _ := uuid.Parse(c.customers)
	base, _ := uuid.Parse(c.baseID)
	byName := func() map[string]interface{} {
		return map[string]interface{}{
			"filters": []interface{}{map[string]interface{}{"column": name.ColumnName, "operator": "contains", "value": "a"}},
			"sorts":   []interface{}{map[string]interface{}{"column": name.ColumnName, "direction": "asc"}},
		}
	}
	add := func(title, typ string, extra map[string]interface{}) {
		meta := byName()
		for k, v := range extra {
			meta[k] = v
		}
		_, err := c.db.CreateView(ctx, "s", dto.CreateViewRequest{ModelID: model, BaseID: base, Title: title, Type: typ, OrderIndex: ptr(20.0), Meta: &meta})
		must(t, err)
	}
	add("T grid", "grid", map[string]interface{}{
		"groupBy":      []interface{}{map[string]interface{}{"id": "g1", "column": name.ColumnName, "direction": "asc"}},
		"columnWidths": map[string]interface{}{name.ColumnName: 222.0, name.ID.String(): 222.0},
	})
	add("T kanban", "kanban", map[string]interface{}{
		"view_target_field": name.ID.String(),
		"cardOrder":         map[string]interface{}{"Stack": []interface{}{second, first}},
	})
	add("T gallery", "gallery", map[string]interface{}{"attachment_field_id": name.ID.String()})
	add("T calendar", "calendar", map[string]interface{}{"date_field_id": name.ID.String()})
	add("T gantt", "ganttChart", map[string]interface{}{
		"start_date_field_id": name.ID.String(), "title_field_id": name.ID.String(),
		"groupBy": map[string]interface{}{"column": name.ID.String()},
	})
	add("T form", "form", map[string]interface{}{"fieldConfig": []interface{}{map[string]interface{}{"id": name.ID.String(), "position": 1.0, "isHidden": false}}})

	file := exportAutomations(t, c, c.baseID)
	res, err := newService(c.db).svc.ImportBase(ctx, "s", workspace, "u", roundTrip(t, file), dto.ImportBaseOptions{IncludeData: true})
	must(t, err)

	newModel := tableOf(c, res.BaseID, "Customers")
	newCols, err := c.db.GetColumnsByModelID(ctx, "s", newModel)
	must(t, err)
	var nn dto.ColumnResponse
	for _, col := range newCols {
		if col.Title == "Name" {
			nn = col
		}
	}
	newRecs, err := c.db.GetAllRecords(ctx, "s", newModel)
	must(t, err)
	views, err := c.db.GetViewsByModelID(ctx, "s", newModel)
	must(t, err)
	meta := map[string]map[string]interface{}{}
	for _, v := range views {
		if v.Meta != nil {
			meta[v.Title] = *v.Meta
		}
	}
	column := func(view, key string) interface{} {
		list, _ := meta[view][key].([]interface{})
		if len(list) != 1 {
			t.Fatalf("%s: %s = %v", view, key, meta[view][key])
		}
		return list[0].(map[string]interface{})["column"]
	}
	for _, view := range []string{"T grid", "T kanban", "T gallery", "T calendar", "T gantt"} {
		for _, key := range []string{"filters", "sorts"} {
			if got := column(view, key); got != nn.ColumnName {
				t.Errorf("%s %s column = %v, want %q", view, key, got, nn.ColumnName)
			}
		}
	}
	if got := column("T grid", "groupBy"); got != nn.ColumnName {
		t.Errorf("grid groupBy column = %v, want %q", got, nn.ColumnName)
	}
	widths, _ := meta["T grid"]["columnWidths"].(map[string]interface{})
	if widths[nn.ColumnName] != 222.0 || widths[nn.ID.String()] != 222.0 || len(widths) != 2 {
		t.Errorf("columnWidths = %v, want %q and %q", widths, nn.ColumnName, nn.ID)
	}
	id := nn.ID.String()
	for view, key := range map[string]string{"T kanban": "view_target_field", "T gallery": "attachment_field_id", "T calendar": "date_field_id"} {
		if meta[view][key] != id {
			t.Errorf("%s %s = %v, want %s", view, key, meta[view][key], id)
		}
	}
	if meta["T gantt"]["start_date_field_id"] != id || meta["T gantt"]["title_field_id"] != id {
		t.Errorf("gantt fields = %v", meta["T gantt"])
	}
	if g, _ := meta["T gantt"]["groupBy"].(map[string]interface{}); g["column"] != id {
		t.Errorf("gantt groupBy = %v, want %s", meta["T gantt"]["groupBy"], id)
	}
	if list, _ := meta["T form"]["fieldConfig"].([]interface{}); len(list) != 1 || list[0].(map[string]interface{})["id"] != id {
		t.Errorf("form fieldConfig = %v", meta["T form"]["fieldConfig"])
	}

	// the cards keep their order, named by the new row ids
	order, _ := meta["T kanban"]["cardOrder"].(map[string]interface{})
	cards, _ := order["Stack"].([]interface{})
	if len(cards) != 2 {
		t.Fatalf("cardOrder = %v", meta["T kanban"]["cardOrder"])
	}
	newFirst, newSecond := cellText(newRecs.Records[0]["id"]), cellText(newRecs.Records[1]["id"])
	if cards[0] != newSecond || cards[1] != newFirst {
		t.Errorf("cardOrder = %v, want [%s %s]", cards, newSecond, newFirst)
	}
}

func cellText(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}
