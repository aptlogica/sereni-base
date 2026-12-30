// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package table_test

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	mergedTable = `"schema"\."leads__merged_1_\d+_[0-9a-f]{4}"`
	leadsTable  = `"schema"\."leads"`
	dealsTable  = `"schema"\."deals"`
	maxIDQuery  = `^SELECT COALESCE\(MAX\(id\), 0\) FROM ` + leadsTable + `$`
)

// mergeWorld has two tables. Leads: Name, Stage (a select). Deals: Name, Stage (with one more option), Amount.
type mergeWorld struct {
	*tableWorld
	leads, deals                 tenant.Model
	leadName, leadStage          tenant.Column
	dealName, dealStage, dealAmt tenant.Column
}

func newMergeWorld(t *testing.T) *mergeWorld {
	w := &mergeWorld{tableWorld: newTableWorld(t)}
	options := func(o ...interface{}) map[string]interface{} { return map[string]interface{}{"options": o} }
	var f []tenant.Column
	w.leads, f = w.addTable("Leads", "leads", worldField("Name", "name", "text", nil), worldField("Stage", "stage", "select", options("new")))
	w.leadName, w.leadStage = f[0], f[1]
	w.deals, f = w.addTable("Deals", "deals", worldField("Name", "dname", "text", nil),
		worldField("Stage", "dstage", "select", options("new", "won")), worldField("Amount", "amount", "number", nil))
	w.dealName, w.dealStage, w.dealAmt = f[0], f[1], f[2]
	w.rows["leads"] = []map[string]interface{}{{"id": int64(2), "name": "b", "stage": "new"}, {"id": int64(1), "name": "a", "stage": "new"}}
	w.rows["deals"] = []map[string]interface{}{{"id": int64(7), "dname": "a", "dstage": "won", "amount": 5}, {"id": int64(8), "dname": "z", "dstage": "new", "amount": 6}}
	return w
}

func (w *mergeWorld) request(kind string) dto.MergeTablesRequest {
	return dto.MergeTablesRequest{Kind: kind, Tables: []dto.MergeTableInput{{TableID: w.leads.ID.String()}, {TableID: w.deals.ID.String()}}}
}

// byName is a columns merge that brings Amount to the row with the same name
func (w *mergeWorld) byName() dto.MergeTablesRequest {
	req := w.request(dto.MergeKindColumns)
	req.Tables[1].ColumnIDs = []string{w.dealAmt.ID.String()}
	req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: w.leadName.ID.String(), ColumnID: w.dealName.ID.String()}
	return req
}

func (w *mergeWorld) into(req dto.MergeTablesRequest) dto.MergeTablesRequest {
	req.TargetTableID = w.leads.ID.String()
	return req
}

func deleting(req dto.MergeTablesRequest) dto.MergeTablesRequest {
	req.DeleteData = true
	return req
}

func (w *mergeWorld) merge(req dto.MergeTablesRequest) (dto.MergeTablesResponse, error) {
	return w.svc.MergeTables(context.Background(), relSchema, w.leads.ID.String(), "user", req)
}

func (w *mergeWorld) preview(t *testing.T, req dto.MergeTablesRequest) dto.MergePreviewResponse {
	t.Helper()
	out, err := w.svc.PreviewMergeTables(context.Background(), relSchema, w.leads.ID.String(), req)
	require.NoError(t, err)
	return out
}

func (w *mergeWorld) maxIDIs(n int) {
	w.sql.ExpectQuery(maxIDQuery).WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(n))
}

const mergeSystem = `"created_by", "last_modified_by", clock_timestamp\(\), clock_timestamp\(\)`
const mergeSystemTo = `"created_by", "last_modified_by", "created_time", "last_modified_time"`

func (w *mergeWorld) expectRowsIntoNew() {
	w.sql.ExpectExec(`^INSERT INTO ` + mergedTable + ` \(` + mergeSystemTo + `, "name` + suffixPattern + `, "stage` + suffixPattern + `\) SELECT ` + mergeSystem +
		`, "name", "stage" FROM ` + leadsTable + ` WHERE "id" IN \(1,2\) ORDER BY "id"$`).WillReturnResult(done(2))
	w.sql.ExpectExec(`^INSERT INTO ` + mergedTable + ` \(` + mergeSystemTo + `, "name` + suffixPattern + `, "stage` + suffixPattern + `, "amount` + suffixPattern + `\) SELECT ` + mergeSystem +
		`, "dname", "dstage", "amount" FROM ` + dealsTable + ` WHERE "id" IN \(7,8\) ORDER BY "id"$`).WillReturnResult(done(2))
}

const insertIntoLeads = `^INSERT INTO ` + leadsTable + ` \(.*"name", "stage", "amount` + suffixPattern + `\) SELECT .*"dname", "dstage", "amount" FROM ` + dealsTable + ` WHERE "id" IN \(7,8\)`

func TestMergeTables_RowsIntoANewTable(t *testing.T) {
	w := newMergeWorld(t)
	w.expectRowsIntoNew()
	w.countIs(mergedTable, 4)

	out, err := w.merge(w.request(dto.MergeKindRows))

	require.NoError(t, err)
	assert.Equal(t, "Leads – merged 1", out.Table.Model.Title)
	assert.Equal(t, 4, out.RowCount)
	assert.Equal(t, 4, out.AddedRows)
	assert.Equal(t, []string{"Name", "Stage", "Amount"}, w.fieldsOf(out.Table.Model.ID.String()))
	assert.Equal(t, 1.5, *w.models[2].OrderIndex, "the new table comes right after this table")
}

func TestMergeTables_RowsIntoAnExistingTable(t *testing.T) {
	w := newMergeWorld(t)
	w.maxIDIs(2)
	w.sql.ExpectExec(insertIntoLeads).WillReturnResult(done(2))
	w.countIs(leadsTable, 4)
	w.sql.ExpectExec(`^DELETE FROM ` + dealsTable + ` WHERE "id" IN \(7,8\)$`).WillReturnResult(done(2))

	out, err := w.merge(deleting(w.into(w.request(dto.MergeKindRows))))

	require.NoError(t, err)
	assert.Equal(t, w.leads.ID, out.Table.Model.ID)
	assert.Equal(t, 4, out.RowCount)
	assert.Equal(t, 2, out.AddedRows)
	assert.Equal(t, []string{"All data merged from “Deals” will be deleted from it."}, out.Warnings)
	assert.Equal(t, []string{"Name", "Stage", "Amount"}, w.fieldsOf(w.leads.ID.String()))
	stage, err := w.svc.GetColumnById(context.Background(), relSchema, w.leadStage.ID.String())
	require.NoError(t, err)
	assert.Equal(t, []interface{}{"new", "won"}, stage.Meta["options"], "the options that were missing are added")
}

func TestMergeTables_OnlyTheRowsOfTheFilter(t *testing.T) {
	w := newMergeWorld(t)
	req := w.request(dto.MergeKindRows)
	req.Tables[1].Filter = where(w.dealName, "is equal", "z")

	out := w.preview(t, req)
	assert.Empty(t, out.Errors)
	assert.Equal(t, 3, out.Result.RowCount)
	assert.Equal(t, []string{"Leads", "Leads", "Deals"}, out.Result.SampleRowTables)

	req.Tables[1].Filter = where(w.dealName, "is equal", "nobody")
	assert.Equal(t, []string{"No rows of “Deals” are merged."}, w.preview(t, req).Errors)
	req.Tables[1].Filter = where(w.dealName, "resembles", "z")
	assert.NotEmpty(t, w.preview(t, req).Errors)
	req.Tables[1].Filter = nil
	req.Tables[0].Filter = where(w.leadName, "is equal", "nobody")
	assert.Equal(t, []string{"No rows of “Leads” are merged."}, w.preview(t, req).Errors)
}

func TestMergeTables_ColumnsIntoANewTable(t *testing.T) {
	for _, c := range []struct {
		unmatched, lines string
		rows             int
	}{
		{dto.MergeUnmatchedKeep, `\(0,1::bigint,7::bigint\),\(1,2::bigint,NULL::bigint\)`, 2},
		{dto.MergeUnmatchedDrop, `\(0,1::bigint,7::bigint\)`, 1},
		{dto.MergeUnmatchedAll, `\(0,1::bigint,7::bigint\),\(1,2::bigint,NULL::bigint\),\(2,NULL::bigint,8::bigint\)`, 3},
	} {
		t.Run(c.unmatched, func(t *testing.T) {
			w := newMergeWorld(t)
			w.sql.ExpectExec(`^INSERT INTO ` + mergedTable + ` \(` + mergeSystemTo + `, "name` + suffixPattern + `, "stage` + suffixPattern + `, "amount` + suffixPattern + `\) ` +
				`SELECT b\."created_by", b\."last_modified_by", clock_timestamp\(\), clock_timestamp\(\), b\."name", b\."stage", i\."amount" ` +
				`FROM \(VALUES ` + c.lines + `\) AS m\(n, bid, iid\) LEFT JOIN ` + leadsTable + ` b ON b\."id" = m\.bid LEFT JOIN ` + dealsTable + ` i ON i\."id" = m\.iid ORDER BY m\.n$`).WillReturnResult(done(int64(c.rows)))
			w.countIs(mergedTable, c.rows)
			req := w.byName()
			req.Unmatched = c.unmatched

			out, err := w.merge(req)

			require.NoError(t, err)
			assert.Equal(t, c.rows, out.RowCount)
			assert.Equal(t, []string{"Name", "Stage", "Amount"}, w.fieldsOf(out.Table.Model.ID.String()))
		})
	}
}

func TestMergeTables_ColumnsIntoAnExistingTable(t *testing.T) {
	w := newMergeWorld(t)
	w.maxIDIs(2)
	w.sql.ExpectExec(`^UPDATE ` + leadsTable + ` t SET "amount` + suffixPattern + ` = i\."amount" FROM ` + dealsTable + ` i, \(VALUES \(1,7\)\) AS m\(bid, iid\) WHERE t\."id" = m\.bid AND i\."id" = m\.iid$`).WillReturnResult(done(1))
	w.countIs(leadsTable, 2)

	out, err := w.merge(deleting(w.into(w.byName())))

	require.NoError(t, err)
	assert.Zero(t, out.AddedRows)
	assert.Equal(t, []string{"All data of the columns (Amount) will be deleted from “Deals”."}, out.Warnings)
	assert.Equal(t, []string{"Name", "Stage", "Amount"}, w.fieldsOf(w.leads.ID.String()))
	assert.Equal(t, []string{"Name", "Stage"}, w.fieldsOf(w.deals.ID.String()))
}

func TestMergeTables_Problems(t *testing.T) {
	formula := worldField("Double", "double", "formula", map[string]interface{}{"formula": "MULTIPLY({Amount}, 2)"})
	for _, c := range []struct {
		name string
		req  func(w *mergeWorld) dto.MergeTablesRequest
		want string
	}{
		{"one table", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.request(dto.MergeKindRows)
			req.Tables = req.Tables[:1]
			return req
		}, "Merge works with exactly two tables."},
		{"the same table twice", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.request(dto.MergeKindRows)
			req.Tables[1] = req.Tables[0]
			return req
		}, "The same table is chosen twice."},
		{"not this table", func(w *mergeWorld) dto.MergeTablesRequest {
			other, _ := w.addTable("Other", "other", worldField("Name", "name", "text", nil))
			req := w.request(dto.MergeKindRows)
			req.Tables[0].TableID = other.ID.String()
			return req
		}, "This table must be one of the tables to merge."},
		{"another target", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.request(dto.MergeKindRows)
			req.TargetTableID = uuid.NewString()
			return req
		}, "The table to merge into must be one of the tables to merge."},
		{"a name and a target", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.into(w.request(dto.MergeKindRows))
			req.NewTableTitle = "Both"
			return req
		}, "Choose where to merge: into a new table or into one of the tables."},
		{"a join that changes the rows of a table", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.into(w.byName())
			req.Unmatched = dto.MergeUnmatchedDrop
			return req
		}, "Leaving rows out, or adding the rows of the other table, only works when merging into a new table."},
		{"a link table", func(w *mergeWorld) dto.MergeTablesRequest {
			w.models[1].MM = true
			return w.request(dto.MergeKindRows)
		}, "“Deals” only links two other tables and cannot be merged."},
		{"another base", func(w *mergeWorld) dto.MergeTablesRequest {
			w.models[1].BaseID = uuid.New()
			return w.request(dto.MergeKindRows)
		}, "The tables are not in the same base."},
		{"a name in use", func(w *mergeWorld) dto.MergeTablesRequest {
			req := w.request(dto.MergeKindRows)
			req.NewTableTitle = "deals"
			return req
		}, "A table with this name already exists."},
		{"no row left", func(w *mergeWorld) dto.MergeTablesRequest {
			w.rows["deals"] = nil
			req := w.byName()
			req.Unmatched = dto.MergeUnmatchedDrop
			return req
		}, "No rows are left to merge."},
		{"deleting the display column", func(w *mergeWorld) dto.MergeTablesRequest {
			req := deleting(w.byName())
			req.Tables[1].ColumnIDs = []string{w.dealName.ID.String()}
			return req
		}, "“Name” is the display column of “Deals” and cannot be deleted from it. Do not bring it, or keep the data."},
		{"deleting a key column", func(w *mergeWorld) dto.MergeTablesRequest {
			w.keys["deals"] = "{amount}"
			return deleting(w.byName())
		}, "“Amount” is part of the primary key of “Deals”. Remove it from the key first."},
		{"deleting the column of a formula", func(w *mergeWorld) dto.MergeTablesRequest {
			formula.ModelID, formula.BaseID = w.deals.ID.String(), w.baseID.String()
			w.columns = append(w.columns, formula)
			return deleting(w.byName())
		}, "The formula “Double” in “Deals” uses “Amount”, which would be deleted from it. Keep the data, or do not bring “Amount”."},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newMergeWorld(t)
			req := c.req(w)
			tables := len(w.models)
			assert.Contains(t, w.preview(t, req).Errors, c.want)

			_, err := w.merge(req)

			var refused *dto.MergeTablesError
			require.ErrorAs(t, err, &refused)
			assert.Contains(t, refused.Error(), "the tables cannot be merged: ")
			assert.Contains(t, refused.Problems, c.want)
			assert.Len(t, w.models, tables, "a refused merge makes nothing")
		})
	}
	t.Run("deleting every column", func(t *testing.T) {
		w := newMergeWorld(t)
		req := deleting(w.byName())
		req.Tables[1].ColumnIDs = nil
		assert.Contains(t, w.preview(t, req).Errors, "At least one column must stay in “Deals”.")
	})
}

func TestMergeTables_DeletingTheRowsOfBothTables(t *testing.T) {
	w := newMergeWorld(t)
	w.expectRowsIntoNew()
	w.countIs(mergedTable, 4)
	w.sql.ExpectExec(`^DELETE FROM ` + leadsTable + ` WHERE "id" IN \(1,2\)$`).WillReturnResult(done(2))
	w.sql.ExpectExec(`^DELETE FROM ` + dealsTable + ` WHERE "id" IN \(7,8\)$`).WillReturnError(errWorld)

	_, err := w.merge(deleting(w.request(dto.MergeKindRows)))

	assert.ErrorContains(t, err, `the tables were merged into "Leads – merged 1", but deleting the merged data failed`)
	assert.True(t, w.hasTable("Leads – merged 1"), "the merged table has all the data, so it is kept")
}

func TestMergeTables_ReadErrorsStopThePlan(t *testing.T) {
	for _, call := range []string{"column.GetColumnByModelID", "model.GetModelByBaseID", "rows.leads", "rows.deals", "keys"} {
		t.Run(call, func(t *testing.T) {
			w := newMergeWorld(t)
			w.fail[call] = errWorld
			_, err := w.svc.PreviewMergeTables(context.Background(), relSchema, w.leads.ID.String(), deleting(w.byName()))
			require.Error(t, err)
			if call != "keys" { // only a columns merge reads the keys
				_, err = w.merge(w.request(dto.MergeKindRows))
				require.Error(t, err)
			}
			assert.Len(t, w.models, 2)
		})
	}
	t.Run("no such table", func(t *testing.T) {
		w := newMergeWorld(t)
		req := w.request(dto.MergeKindRows)
		req.Tables[1].TableID = uuid.NewString()
		_, err := w.merge(req)
		assert.ErrorIs(t, err, app_errors.TableNotFound)
		_, err = w.svc.PreviewMergeTables(context.Background(), relSchema, uuid.NewString(), dto.MergeTablesRequest{NameOnly: true})
		assert.ErrorIs(t, err, app_errors.TableNotFound)
	})
	t.Run("a row without an id", func(t *testing.T) {
		w := newMergeWorld(t)
		delete(w.rows["deals"][0], "id")
		_, err := w.merge(w.request(dto.MergeKindRows))
		assert.EqualError(t, err, "a row has no id")
	})
}

func TestMergeTables_FailureRemovesTheNewTable(t *testing.T) {
	for _, c := range []struct {
		name  string
		kind  string
		setup func(w *mergeWorld)
		want  string
	}{
		{"a field is not made", dto.MergeKindRows, func(w *mergeWorld) { w.fail["column.Create"] = errWorld }, `create the column "Name": database is down`},
		{"the rows are not copied", dto.MergeKindRows, func(w *mergeWorld) { w.sql.ExpectExec(`^INSERT`).WillReturnError(errWorld) }, ""},
		{"the pairs are not copied", dto.MergeKindColumns, func(w *mergeWorld) { w.sql.ExpectExec(`^INSERT`).WillReturnError(errWorld) }, ""},
		{"the rows are not counted", dto.MergeKindRows, func(w *mergeWorld) {
			w.expectRowsIntoNew()
			w.sql.ExpectQuery(`^SELECT COUNT`).WillReturnError(errWorld)
		}, ""},
		{"a row is missing", dto.MergeKindRows, func(w *mergeWorld) {
			w.expectRowsIntoNew()
			w.countIs(mergedTable, 3)
		}, "merge check failed: 4 rows were planned but the table has 3"},
		{"a value repeats in a unique column", dto.MergeKindRows, func(w *mergeWorld) {
			w.sql.ExpectExec(`^INSERT`).WillReturnError(&pq.Error{Code: "23505", Detail: "Key (name)=(a) already exists."})
		}, "the tables cannot be merged: Rows of “Leads” cannot be added: a value would repeat in a column that must be unique (Key (name)=(a) already exists.)."},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newMergeWorld(t)
			c.setup(w)
			_, err := w.merge(w.request(c.kind))
			require.Error(t, err)
			if c.want != "" {
				assert.EqualError(t, err, c.want)
			}
			assert.False(t, w.hasTable("Leads – merged 1"))
			assert.Len(t, w.models, 2)
		})
	}
	t.Run("the first error is kept when the new table cannot be removed", func(t *testing.T) {
		w := newMergeWorld(t)
		w.fail["column.Create"], w.fail["model.DeleteModel"] = errWorld, app_errors.TableNotFound
		_, err := w.merge(w.request(dto.MergeKindRows))
		assert.ErrorIs(t, err, errWorld)
	})
}

// The table was there before, so only what the merge added is taken out of it
func TestMergeTables_FailureTakesTheAddedDataOutOfAnExistingTable(t *testing.T) {
	const undoRows = `^DELETE FROM ` + leadsTable + ` WHERE "id" > 2$`
	t.Run("rows", func(t *testing.T) {
		w := newMergeWorld(t)
		w.maxIDIs(2)
		w.sql.ExpectExec(insertIntoLeads).WillReturnError(errWorld)
		w.sql.ExpectExec(undoRows).WillReturnResult(done(0))
		_, err := w.merge(w.into(w.request(dto.MergeKindRows)))
		require.Error(t, err)
		assert.Equal(t, []string{"Name", "Stage"}, w.fieldsOf(w.leads.ID.String()))
	})
	t.Run("columns", func(t *testing.T) {
		w := newMergeWorld(t)
		w.maxIDIs(2)
		w.sql.ExpectExec(`^UPDATE`).WillReturnError(errWorld)
		_, err := w.merge(w.into(w.byName()))
		require.Error(t, err)
		assert.Equal(t, []string{"Name", "Stage"}, w.fieldsOf(w.leads.ID.String()))
	})
	t.Run("the undo fails too", func(t *testing.T) {
		w := newMergeWorld(t)
		w.fail["column.DeleteColumn"] = app_errors.ColumnNotFound
		w.maxIDIs(2)
		w.sql.ExpectExec(insertIntoLeads).WillReturnResult(done(2))
		w.countIs(leadsTable, 3)
		w.sql.ExpectExec(undoRows).WillReturnError(errWorld)
		_, err := w.merge(w.into(w.request(dto.MergeKindRows)))
		assert.EqualError(t, err, "merge check failed: 4 rows were planned but the table has 3")
	})
	t.Run("the options are not saved", func(t *testing.T) {
		w := newMergeWorld(t)
		w.fail["column.UpdateColumn"] = errWorld
		w.maxIDIs(2)
		w.sql.ExpectExec(undoRows).WillReturnResult(done(0))
		_, err := w.merge(w.into(w.request(dto.MergeKindRows)))
		assert.EqualError(t, err, `add the new options to "Stage": database is down`)
	})
	t.Run("the merged columns are not deleted", func(t *testing.T) {
		w := newMergeWorld(t)
		w.fail["column.DeleteColumn"] = errWorld
		w.maxIDIs(2)
		w.sql.ExpectExec(`^UPDATE`).WillReturnResult(done(1))
		w.countIs(leadsTable, 2)
		_, err := w.merge(deleting(w.into(w.byName())))
		assert.ErrorContains(t, err, `delete the column "Amount" of "Deals"`)
		assert.Contains(t, w.fieldsOf(w.leads.ID.String()), "Amount")
	})
}
