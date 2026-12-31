// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package table_test

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type duplicateService interface {
	DuplicateRow(ctx context.Context, schemaName string, req dto.DuplicateRowRequest) (dto.RecordResponse, error)
}

const duplicateInsert = `INSERT INTO "schema"."people" ("created_by", "last_modified_by", "created_time", "last_modified_time", "name", "tags", "email", "files") ` +
	`SELECT $2::text, $2::text, timezone('UTC', now()), timezone('UTC', now()), "name", "tags", NULL, "files" FROM "schema"."people" WHERE "id" = $1 RETURNING "id"::text`

type duplicateFixture struct {
	*tableWorld
	model tenant.Model
	cols  map[string]tenant.Column
}

func newDuplicateFixture(t *testing.T) *duplicateFixture {
	t.Helper()
	w := newTableWorld(t)
	model, fields := w.addTable("People", "people",
		worldField("Name", "name", "text", nil), worldField("Tags", "tags", "multiSelect", nil),
		worldField("Email", "email", "email", nil), worldField("Files", "files", "attachment", nil),
		worldField("Company", "company", "links", nil), worldField("Company name", "company_name", "lookup", nil),
		worldField("Total", "total", "formula", nil), worldField("Gone", "gone", "text", nil))
	w.rows["people"] = []map[string]interface{}{{"id": int64(3), "name": "bbb"}}
	f := &duplicateFixture{tableWorld: w, model: model, cols: map[string]tenant.Column{}}
	for _, c := range fields {
		f.cols[c.ColumnName] = c
	}
	return f
}

// expectColumns answers what Postgres has: "gone" is known to the app but not in the table
func (f *duplicateFixture) expectColumns() *sqlmock.ExpectedQuery {
	rows := sqlmock.NewRows([]string{"attname", "type", "unique"}).AddRow("id", "bigint", true).AddRow("name", "text", false).
		AddRow("tags", "text[]", false).AddRow("email", "text", true).AddRow("files", "jsonb[]", false).
		AddRow("company", "jsonb", false).AddRow("total", "text", false)
	return f.sql.ExpectQuery("FROM pg_attribute").WithArgs(`"schema"."people"`).WillReturnRows(rows)
}

func (f *duplicateFixture) duplicate(values map[string]interface{}) (dto.RecordResponse, error) {
	return f.svc.(duplicateService).DuplicateRow(context.Background(), relSchema,
		dto.DuplicateRowRequest{ModelID: f.model.ID.String(), RowId: int64(2), Values: values, CreatedBy: "u1"})
}

func newID(id string) *sqlmock.Rows { return sqlmock.NewRows([]string{"id"}).AddRow(id) }

func TestDuplicateRow_CopiesInsideTheDatabase(t *testing.T) {
	f := newDuplicateFixture(t)
	f.expectColumns()
	f.sql.ExpectBegin()
	f.sql.ExpectQuery(regexp.QuoteMeta(duplicateInsert)).WithArgs(2, "u1").WillReturnRows(newID("3"))
	f.sql.ExpectCommit()

	res, err := f.duplicate(nil)

	require.NoError(t, err)
	assert.Equal(t, int64(3), res.Record["id"])
}

func TestDuplicateRow_GivenValuesReplaceTheCopiedOnes(t *testing.T) {
	f := newDuplicateFixture(t)
	f.expectColumns()
	f.sql.ExpectBegin()
	f.sql.ExpectQuery(regexp.QuoteMeta(`"name", $3::text[], $4::text, "files" FROM`)).
		WithArgs(2, "u1", sqlmock.AnyArg(), "new@x.com").WillReturnRows(newID("3"))
	f.sql.ExpectCommit()

	_, err := f.duplicate(map[string]interface{}{
		f.cols["email"].ID.String(): "new@x.com",
		f.cols["tags"].ID.String():  []interface{}{"Red", "Blue"},
	})

	require.NoError(t, err)
}

func TestDuplicateRow_AutoUUIDGetsANewValue(t *testing.T) {
	w := newTableWorld(t)
	model, _ := w.addTable("People", "people",
		worldField("Ref", "ref", "uuid", map[string]interface{}{"idGeneration": map[string]interface{}{"mode": "auto", "version": "v7"}}))
	w.keys["people"] = "{ref}" // an auto uuid key needs no value from the user
	w.rows["people"] = []map[string]interface{}{{"id": int64(3)}}
	// checkKeyValues looks for a record that already has the new key
	w.sql.ExpectQuery(`jsonb_build_object\('ref'`).WillReturnRows(sqlmock.NewRows([]string{"id", "title", "key"}))
	w.sql.ExpectQuery("FROM pg_attribute").WillReturnRows(sqlmock.NewRows([]string{"attname", "type", "unique"}).AddRow("ref", "uuid", true))
	w.sql.ExpectBegin()
	w.sql.ExpectQuery(regexp.QuoteMeta(`$3::uuid FROM`)).WithArgs(2, "u1", sqlmock.AnyArg()).WillReturnRows(newID("3"))
	w.sql.ExpectCommit()

	_, err := w.svc.(duplicateService).DuplicateRow(context.Background(), relSchema,
		dto.DuplicateRowRequest{ModelID: model.ID.String(), RowId: int64(2), CreatedBy: "u1"})

	require.NoError(t, err)
}

func TestDuplicateRow_RefusedValues(t *testing.T) {
	f := newDuplicateFixture(t)
	for _, name := range []string{"files", "company", "company_name", "total"} {
		_, err := f.duplicate(map[string]interface{}{f.cols[name].ID.String(): "x"})
		assert.ErrorIs(t, err, app_errors.UpdateNotAllowed, name)
	}
	_, err := f.duplicate(map[string]interface{}{"column-of-another-table": "x"})
	assert.ErrorIs(t, err, app_errors.ColumnNotFound)
}

func TestDuplicateRow_CustomKeyMustBeGiven(t *testing.T) {
	f := newDuplicateFixture(t)
	f.keys["people"] = "{name}"

	_, err := f.duplicate(nil)

	assert.Equal(t, "PKY_1007", apiError(t, err).Code)
}

func TestDuplicateRow_Failures(t *testing.T) {
	t.Run("unknown table", func(t *testing.T) {
		f := newDuplicateFixture(t)
		_, err := f.svc.(duplicateService).DuplicateRow(context.Background(), relSchema, dto.DuplicateRowRequest{ModelID: "nope", RowId: int64(2)})
		assert.ErrorIs(t, err, app_errors.TableNotFound)
	})
	t.Run("columns can't be read", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.fail["column.GetColumnByModelID"] = errWorld
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, errWorld)
	})
	t.Run("the record doesn't exist", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.rows["people"] = nil
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.RowNotFound)
	})
	t.Run("the table can't be read", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.sql.ExpectQuery("FROM pg_attribute").WillReturnError(errWorld)
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.DatabaseError)
	})
	t.Run("a column of the table can't be read", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.sql.ExpectQuery("FROM pg_attribute").WillReturnRows(sqlmock.NewRows([]string{"attname", "type", "unique"}).AddRow("name", "text", "maybe"))
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.DatabaseError)
	})
	t.Run("reading the columns stops halfway", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.sql.ExpectQuery("FROM pg_attribute").WillReturnRows(sqlmock.NewRows([]string{"attname", "type", "unique"}).
			AddRow("name", "text", false).AddRow("tags", "text[]", false).RowError(1, errWorld))
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.DatabaseError)
	})
	t.Run("an automation stops the new record", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.expectColumns()
		f.sql.ExpectBegin()
		f.sql.ExpectQuery("INSERT INTO").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		f.sql.ExpectRollback()
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.DatabaseError)
		assert.ErrorContains(t, err, "The copy was not saved")
	})
	t.Run("a check constraint refuses the copy", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.expectColumns()
		f.sql.ExpectBegin()
		f.sql.ExpectQuery("INSERT INTO").WillReturnError(&pq.Error{Code: "23514", Constraint: "ck_age", Message: "violates check constraint"})
		f.sql.ExpectRollback()
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.CheckConstraintViolation)
	})
	t.Run("the database is down", func(t *testing.T) {
		f := newDuplicateFixture(t)
		f.expectColumns()
		f.sql.ExpectBegin()
		f.sql.ExpectQuery("INSERT INTO").WillReturnError(errors.New("connection reset"))
		f.sql.ExpectRollback()
		_, err := f.duplicate(nil)
		assert.ErrorIs(t, err, app_errors.DatabaseError)
	})
}

func TestDuplicateRow_TableWithUUIDId(t *testing.T) {
	const source, made = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	for name, meta := range map[string]map[string]interface{}{
		"generated by the app": {"idGeneration": map[string]interface{}{"mode": "auto", "version": "v7"}},
		"without settings":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			w := newTableWorld(t)
			model, _ := w.addTable("People", "people", worldField("Name", "name", "text", nil))
			for i := range w.columns {
				if w.columns[i].ColumnName == "id" {
					w.columns[i].UIDT, w.columns[i].System, w.columns[i].Meta = "uuid", false, meta
				}
			}
			w.rows["people"] = []map[string]interface{}{{"id": made}}
			w.sql.ExpectQuery("FROM pg_attribute").WillReturnRows(sqlmock.NewRows([]string{"attname", "type", "unique"}).
				AddRow("id", "uuid", true).AddRow("name", "text", false))
			w.sql.ExpectBegin()
			w.sql.ExpectQuery(regexp.QuoteMeta(`"last_modified_time", "id", "name") SELECT $2::text, $2::text, timezone('UTC', now()), timezone('UTC', now()), $3::uuid, "name" FROM`)).
				WithArgs(source, "u1", sqlmock.AnyArg()).WillReturnRows(newID(made))
			w.sql.ExpectCommit()

			res, err := w.svc.(duplicateService).DuplicateRow(context.Background(), relSchema,
				dto.DuplicateRowRequest{ModelID: model.ID.String(), RowId: source, CreatedBy: "u1"})

			require.NoError(t, err)
			assert.Equal(t, made, res.Record["id"])
		})
	}
}
