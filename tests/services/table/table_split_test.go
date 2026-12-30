// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package table_test

import (
	"context"
	"testing"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The names of the new table and of its fields end with the time and random characters
const (
	splitTablePattern = `"schema"\."orders__split_1_\d+_[0-9a-f]{4}"`
	suffixPattern     = `_\d+_[0-9a-f]{4}"`
)

// splitWorld has the table Orders: Name, City, Price, a link and a formula that uses Price
type splitWorld struct {
	*tableWorld
	orders                           tenant.Model
	name, city, price, link, formula tenant.Column
}

func newSplitWorld(t *testing.T) *splitWorld {
	w := &splitWorld{tableWorld: newTableWorld(t)}
	var f []tenant.Column
	w.orders, f = w.addTable("Orders", "orders",
		worldField("Name", "name", "text", nil), worldField("City", "city", "text", nil), worldField("Price", "price", "number", nil),
		worldField("Customer", "customer", "links", nil), worldField("Double", "double", "formula", map[string]interface{}{"formula": "MULTIPLY({Price}, 2)"}))
	w.name, w.city, w.price, w.link, w.formula = f[0], f[1], f[2], f[3], f[4]
	w.rows["orders"] = []map[string]interface{}{
		{"id": int64(1), "name": "a", "city": "Pune", "price": 10},
		{"id": int64(2), "name": "b", "city": "Delhi", "price": 20},
		{"id": int64(3), "name": "c", "city": "Pune", "price": 30},
	}
	return w
}

func where(c tenant.Column, op, value string) *dto.ExportTableFilter {
	return &dto.ExportTableFilter{Conditions: []dto.ExportFilterCondition{{Column: c.ID.String(), Operator: op, Value: value}}}
}

func (w *splitWorld) byCity() dto.SplitTableRequest {
	return dto.SplitTableRequest{Kind: dto.SplitKindRows, Filter: where(w.city, "is equal", "Pune")}
}

func (w *splitWorld) byColumns(columns ...tenant.Column) dto.SplitTableRequest {
	req := dto.SplitTableRequest{Kind: dto.SplitKindColumns}
	for _, c := range columns {
		req.ColumnIDs = append(req.ColumnIDs, c.ID.String())
	}
	return req
}

func (w *splitWorld) split(req dto.SplitTableRequest) (dto.SplitTableResponse, error) {
	return w.svc.SplitTable(context.Background(), relSchema, w.orders.ID.String(), "user", req)
}

func (w *splitWorld) preview(t *testing.T, req dto.SplitTableRequest) dto.SplitPreviewResponse {
	t.Helper()
	out, err := w.svc.PreviewSplitTable(context.Background(), relSchema, w.orders.ID.String(), req)
	require.NoError(t, err)
	return out
}

const splitInsertRows = `^INSERT INTO ` + splitTablePattern + ` \("id", "created_time", "last_modified_time", "created_by", "last_modified_by", "name` + suffixPattern + `, "city` + suffixPattern + `, "price` + suffixPattern + `\) ` +
	`SELECT "id", "created_time", "last_modified_time", "created_by", "last_modified_by", "name", "city", "price" FROM "schema"\."orders" WHERE "id" IN \(1,3\)$`
const splitSetval = `^SELECT setval\(pg_get_serial_sequence\('` + splitTablePattern + `', 'id'\)`

func TestSplitTable_RowsMoveToTheNewTable(t *testing.T) {
	w := newSplitWorld(t)
	w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(2))
	w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
	w.countIs(splitTablePattern, 2)
	w.sql.ExpectExec(`^DELETE FROM "schema"\."orders" WHERE "id" IN \(1,3\)$`).WillReturnResult(done(2))

	out, err := w.split(w.byCity())

	require.NoError(t, err)
	assert.Equal(t, dto.SplitKindRows, out.Kind)
	assert.Equal(t, 2, out.Count)
	assert.Equal(t, "Orders – split 1", out.NewTable.Model.Title)
	assert.Equal(t, "about Orders", *w.models[1].Description)
	assert.Equal(t, 1.5, *w.models[1].OrderIndex, "the new table comes right after its source")
	assert.Equal(t, []string{"Name", "City", "Price"}, w.fieldsOf(out.NewTable.Model.ID.String()))
	assert.Equal(t, []string{"Link, lookup and formula columns (Customer, Double) stay in “Orders” and are not added to the new table."}, out.Warnings)
}

func TestSplitTable_RowsCanStayInTheSource(t *testing.T) {
	w := newSplitWorld(t)
	w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(2))
	w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
	w.countIs(splitTablePattern, 2)
	req, no := w.byCity(), false
	req.RemoveFromSource = &no

	out, err := w.split(req) // sqlmock refuses a DELETE

	require.NoError(t, err)
	assert.Equal(t, 2, out.Count)
}

func TestSplitTable_ManyRowsGoInBatches(t *testing.T) {
	w := newSplitWorld(t)
	w.rows["orders"] = nil
	for i := 1; i <= 1001; i++ {
		w.rows["orders"] = append(w.rows["orders"], map[string]interface{}{"id": int64(i), "city": "Pune"})
	}
	w.sql.ExpectExec(`^INSERT INTO .* IN \(1,2,.*,1000\)$`).WillReturnResult(done(1000))
	w.sql.ExpectExec(`^INSERT INTO .* IN \(1001\)$`).WillReturnResult(done(1))
	w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
	w.countIs(splitTablePattern, 1001)
	w.sql.ExpectExec(`^DELETE FROM .* IN \(1,2,.*,1000\)$`).WillReturnResult(done(1000))
	w.sql.ExpectExec(`^DELETE FROM .* IN \(1001\)$`).WillReturnResult(done(1))

	out, err := w.split(w.byCity())

	require.NoError(t, err)
	assert.Equal(t, 1001, out.Count)
	assert.Len(t, w.preview(t, w.byCity()).NewTable.SampleRows, 100, "a preview shows the first rows only")
}

func TestSplitTable_ColumnsMoveToTheNewTable(t *testing.T) {
	w := newSplitWorld(t)
	w.sql.ExpectExec(`^INSERT INTO ` + splitTablePattern + ` \(.*"city` + suffixPattern + `\) SELECT .*"city" FROM "schema"\."orders" WHERE "id" IN \(1,2,3\)$`).WillReturnResult(done(3))
	w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
	w.countIs(splitTablePattern, 3)

	out, err := w.split(w.byColumns(w.city, w.city)) // chosen twice counts once

	require.NoError(t, err)
	assert.Equal(t, 1, out.Count)
	assert.Equal(t, []string{"City"}, w.fieldsOf(out.NewTable.Model.ID.String()))
	assert.Equal(t, []string{"Name", "Price", "Customer", "Double"}, w.fieldsOf(w.orders.ID.String()))
}

func TestSplitTable_ColumnsWithoutTheirData(t *testing.T) {
	w := newSplitWorld(t)
	req, no := w.byColumns(w.city), false
	req.IncludeData = &no

	out, err := w.split(req) // no SQL is expected: nothing is copied

	require.NoError(t, err)
	assert.Equal(t, []string{"All data of the columns (City) will be lost: the values are deleted from “Orders” and are not added to the new table."}, out.Warnings)
	assert.Equal(t, []string{"Name", "Price", "Customer", "Double"}, w.fieldsOf(w.orders.ID.String()))
}

func TestPreviewSplitTable(t *testing.T) {
	w := newSplitWorld(t)

	out := w.preview(t, w.byCity())

	assert.Empty(t, out.Errors)
	assert.Equal(t, 3, out.TotalRows)
	assert.Equal(t, 2, out.MatchedRows)
	assert.Equal(t, "Orders – split 1", out.NewTable.Title)
	require.Len(t, out.NewTable.SampleRows, 2)
	assert.Equal(t, "c", out.NewTable.SampleRows[1][w.name.ID.String()])
	assert.Len(t, w.models, 1, "a preview makes nothing")
}

func TestPreviewSplitTable_Problems(t *testing.T) {
	for _, c := range []struct {
		name string
		req  func(w *splitWorld) dto.SplitTableRequest
		want string
	}{
		{"no filter", func(*splitWorld) dto.SplitTableRequest { return dto.SplitTableRequest{Kind: dto.SplitKindRows} }, "Add at least one filter to choose the rows."},
		{"filter on a link", func(w *splitWorld) dto.SplitTableRequest {
			return dto.SplitTableRequest{Kind: dto.SplitKindRows, Filter: where(w.link, "is equal", "x")}
		}, "“Customer” is a link, lookup or formula column and cannot be used to choose rows."},
		{"no row matches", func(w *splitWorld) dto.SplitTableRequest {
			return dto.SplitTableRequest{Kind: dto.SplitKindRows, Filter: where(w.city, "is equal", "Oslo")}
		}, "No rows match this filter."},
		{"link table", func(w *splitWorld) dto.SplitTableRequest { w.models[0].MM = true; return w.byCity() }, "a table that only links two other tables cannot be split"},
		{"name in use", func(w *splitWorld) dto.SplitTableRequest {
			req := w.byCity()
			req.NewTableTitle = "orders"
			return req
		}, "A table with this name already exists."},
		{"unknown kind", func(*splitWorld) dto.SplitTableRequest { return dto.SplitTableRequest{Kind: "cells"} }, "choose to split by rows or by columns"},
		{"no column", func(w *splitWorld) dto.SplitTableRequest { return w.byColumns() }, "Choose at least one column."},
		{"unknown column", func(w *splitWorld) dto.SplitTableRequest { return w.byColumns(tenant.Column{ID: uuid.New()}) }, "A chosen column does not exist in this table."},
		{"display column", func(w *splitWorld) dto.SplitTableRequest { return w.byColumns(w.name) }, "“Name” is the display column of this table and cannot be split off."},
		{"link column", func(w *splitWorld) dto.SplitTableRequest { return w.byColumns(w.link) }, "“Customer” is a link field and cannot be split off."},
		{"key column", func(w *splitWorld) dto.SplitTableRequest {
			w.keys["orders"] = "{city}"
			return w.byColumns(w.city)
		}, "“City” is part of the primary key of this table. Remove it from the key first."},
		{"column of a formula", func(w *splitWorld) dto.SplitTableRequest { return w.byColumns(w.price) },
			"The formula “Double” in “Orders” uses “Price”, which is being removed from it. Choose “Double” too, or keep “Price” in the table."},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newSplitWorld(t)
			req := c.req(w)
			assert.Equal(t, []string{c.want}, w.preview(t, req).Errors)

			_, err := w.split(req)

			var refused *dto.SplitTableError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, "the table cannot be split: "+c.want, refused.Error())
			assert.Len(t, w.models, 1, "a refused split makes nothing")
		})
	}
	t.Run("a filter that is not valid", func(t *testing.T) {
		w := newSplitWorld(t)
		out := w.preview(t, dto.SplitTableRequest{Kind: dto.SplitKindRows, Filter: where(w.city, "resembles", "x")})
		assert.NotEmpty(t, out.Errors)
		assert.Zero(t, out.MatchedRows)
	})
	t.Run("every column", func(t *testing.T) {
		w := newTableWorld(t)
		m, f := w.addTable("Tags", "tags", worldField("Tag", "tag", "text", nil))
		out, err := w.svc.PreviewSplitTable(context.Background(), relSchema, m.ID.String(), dto.SplitTableRequest{Kind: dto.SplitKindColumns, ColumnIDs: []string{f[0].ID.String()}})
		require.NoError(t, err)
		assert.Contains(t, out.Errors, "“Tag” is the display column of this table and cannot be split off.")
	})
}

func TestSplitTable_DeletedFieldsAreNotOffered(t *testing.T) {
	w := newSplitWorld(t)
	for i := range w.columns {
		if w.columns[i].ID == w.city.ID {
			w.columns[i].Deleted = true
		}
	}
	assert.Equal(t, []string{"A chosen column does not exist in this table."}, w.preview(t, w.byColumns(w.city)).Errors)
}

func TestSplitTable_ReadErrorsStopThePlan(t *testing.T) {
	for _, c := range []struct {
		call    string
		columns bool
	}{{"column.GetColumnByModelID", false}, {"model.GetModelByBaseID", false}, {"rows.orders", false}, {"rows.orders", true}, {"keys", true}, {"constraints", true}} {
		t.Run(c.call, func(t *testing.T) {
			w := newSplitWorld(t)
			w.fail[c.call] = errWorld
			req := w.byCity()
			if c.columns {
				req = w.byColumns(w.city)
			}
			_, err := w.svc.PreviewSplitTable(context.Background(), relSchema, w.orders.ID.String(), req)
			require.Error(t, err)
			_, err = w.split(req)
			require.Error(t, err)
			assert.Len(t, w.models, 1)
		})
	}
	t.Run("no such table", func(t *testing.T) {
		w := newSplitWorld(t)
		w.orders.ID = uuid.New()
		_, err := w.split(w.byCity())
		assert.ErrorIs(t, err, app_errors.TableNotFound)
		_, err = w.svc.PreviewSplitTable(context.Background(), relSchema, w.orders.ID.String(), dto.SplitTableRequest{NameOnly: true})
		assert.ErrorIs(t, err, app_errors.TableNotFound)
	})
	t.Run("a row without an id", func(t *testing.T) {
		w := newSplitWorld(t)
		delete(w.rows["orders"][0], "id")
		_, err := w.split(w.byCity())
		assert.EqualError(t, err, "a row has no id")
	})
}

// Until every row is in the new table the source is not touched, and a failure takes the new table away again
func TestSplitTable_FailedCopyRemovesTheNewTable(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(w *splitWorld)
		want  string
	}{
		{"a field is not made", func(w *splitWorld) { w.fail["column.Create"] = errWorld }, `create the column "Name" in the new table: database is down`},
		{"the rows are not copied", func(w *splitWorld) { w.sql.ExpectExec(splitInsertRows).WillReturnError(errWorld) }, ""},
		{"the id counter is not moved", func(w *splitWorld) {
			w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(2))
			w.sql.ExpectExec(splitSetval).WillReturnError(errWorld)
		}, ""},
		{"the rows are not counted", func(w *splitWorld) {
			w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(2))
			w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
			w.sql.ExpectQuery(`^SELECT COUNT`).WillReturnError(errWorld)
		}, ""},
		{"a row is missing", func(w *splitWorld) {
			w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(1))
			w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
			w.countIs(splitTablePattern, 1)
		}, "split check failed: 2 rows were planned but 1 reached the new table"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newSplitWorld(t)
			c.setup(w)
			_, err := w.split(w.byCity())
			require.Error(t, err)
			if c.want != "" {
				assert.EqualError(t, err, c.want)
			}
			assert.False(t, w.hasTable("Orders – split 1"))
		})
	}
	t.Run("the first error is kept when the new table cannot be removed", func(t *testing.T) {
		w := newSplitWorld(t)
		w.fail["model.DeleteModel"] = app_errors.TableNotFound
		w.fail["column.Create"] = errWorld
		_, err := w.split(w.byCity())
		assert.ErrorIs(t, err, errWorld)

		delete(w.fail, "column.Create")
		w.sql.ExpectExec(`^INSERT INTO "schema"\."orders__split_2_`).WillReturnError(errWorld)
		_, err = w.split(w.byCity())
		assert.NotErrorIs(t, err, app_errors.TableNotFound)
	})
	t.Run("the new table is not made", func(t *testing.T) {
		w := newSplitWorld(t)
		w.fail["model.Create"] = errWorld
		_, err := w.split(w.byCity())
		assert.ErrorIs(t, err, errWorld)
	})
}

// The new table has a full copy by then, so it is kept
func TestSplitTable_FailedRemovalKeepsTheNewTable(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		w := newSplitWorld(t)
		w.sql.ExpectExec(splitInsertRows).WillReturnResult(done(2))
		w.sql.ExpectExec(splitSetval).WillReturnResult(done(0))
		w.countIs(splitTablePattern, 2)
		w.sql.ExpectExec(`^DELETE FROM`).WillReturnError(errWorld)
		_, err := w.split(w.byCity())
		assert.ErrorContains(t, err, `the new table "Orders – split 1" was created, but removing the data from "Orders" failed`)
		assert.True(t, w.hasTable("Orders – split 1"))
	})
	t.Run("columns", func(t *testing.T) {
		w := newSplitWorld(t)
		w.fail["column.DeleteColumn"] = errWorld
		req, no := w.byColumns(w.city), false
		req.IncludeData = &no
		_, err := w.split(req)
		assert.ErrorContains(t, err, `remove the column "City"`)
		assert.True(t, w.hasTable("Orders – split 1"))
	})
}

// A field added through the API without an order has no later fields to move up when it goes
func TestSplitTable_ColumnWithoutAnOrder(t *testing.T) {
	w := newSplitWorld(t)
	for i := range w.columns {
		if w.columns[i].ID == w.city.ID {
			w.columns[i].OrderIndex = nil
		}
	}
	req, no := w.byColumns(w.city), false
	req.IncludeData = &no

	_, err := w.split(req)

	require.NoError(t, err)
	assert.Equal(t, []string{"Name", "Price", "Customer", "Double"}, w.fieldsOf(w.orders.ID.String()))
}
