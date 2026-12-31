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
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// linkFixture is a table "people" to duplicate a record of, with link fields added by link and selfLink
type linkFixture struct {
	*tableWorld
	people tenant.Model
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	w := newTableWorld(t)
	f := &linkFixture{tableWorld: w}
	f.people, _ = w.addTable("People", "people")
	w.rows["people"] = []map[string]interface{}{{"id": int64(3)}}
	return f
}

func (f *linkFixture) addColumn(c tenant.Column) tenant.Column {
	f.columns = append(f.columns, c)
	return c
}

// link adds a link field to people and its other side to a new table; role is the role of the field in people
func (f *linkFixture) link(name, table, role, relType string) tenant.Relation {
	other, _ := f.addTable(table, table)
	people, otherID, opposite := f.people.ID.String(), other.ID.String(), "target"
	if role == "target" {
		opposite = "source"
	}
	id := uuid.New()
	mine := f.addColumn(linkCol(uuid.New(), people, id.String(), role, otherID, relType, name, "JSONB"))
	theirs := f.addColumn(linkCol(uuid.New(), otherID, id.String(), opposite, people, relType, name+"_back", "JSONB"))
	relation := tenant.Relation{ID: id, RelationType: relType, SourceModelID: people, SourceColumnID: mine.ID.String(), TargetModelID: otherID, TargetColumnID: theirs.ID.String()}
	if role == "target" {
		relation.SourceModelID, relation.SourceColumnID, relation.TargetModelID, relation.TargetColumnID = otherID, theirs.ID.String(), people, mine.ID.String()
	}
	f.rel.On("GetRelationByID", mock.Anything, id.String(), relSchema).Return(relation, nil).Maybe()
	return relation
}

func (f *linkFixture) selfLink(name, relType string) {
	id, people := uuid.New(), f.people.ID.String()
	c := f.addColumn(linkCol(uuid.New(), people, id.String(), "source", people, relType, name, "JSONB"))
	f.rel.On("GetRelationByID", mock.Anything, id.String(), relSchema).Return(tenant.Relation{ID: id, RelationType: relType,
		SourceModelID: people, SourceColumnID: c.ID.String(), TargetModelID: people, TargetColumnID: c.ID.String()}, nil).Maybe()
}

// expectTable answers what Postgres has for a table: its Id type and its link columns
func (f *linkFixture) expectTable(table, idType string, links ...string) {
	rows := sqlmock.NewRows([]string{"attname", "type", "unique"}).AddRow("id", idType, true)
	for _, l := range links {
		rows.AddRow(l, "jsonb", false)
	}
	f.sql.ExpectQuery("FROM pg_attribute").WithArgs(`"schema"."` + table + `"`).WillReturnRows(rows)
}

func (f *linkFixture) expectInsert() {
	f.sql.ExpectBegin()
	f.sql.ExpectQuery("INSERT INTO").WillReturnRows(newID("3"))
}

func (f *linkFixture) expectCopy(column, table string, back interface{}) *sqlmock.ExpectedExec {
	return f.sql.ExpectExec("SELECT public.link_copy_row").
		WithArgs(`"schema"."people"`, column, `"schema"."`+table+`"`, back, 2, "3", "u1").WillReturnResult(done(1))
}

func (f *linkFixture) duplicate() error {
	_, err := f.svc.(duplicateService).DuplicateRow(context.Background(), relSchema,
		dto.DuplicateRowRequest{ModelID: f.people.ID.String(), RowId: int64(2), CreatedBy: "u1"})
	return err
}

func TestDuplicateRow_WhichLinksAreCopied(t *testing.T) {
	for _, tc := range []struct {
		name, role, relType string
		copied              bool
	}{
		{"many-to-many, source side", "source", "many-to-many", true},
		{"many-to-many, target side", "target", "many-to-many", true},
		{"one-to-many, from the one side", "target", "has-many", true},
		{"one-to-many, from the many side", "source", "has-many", false},
		{"one-to-one, source side", "source", "one-to-one", false},
		{"one-to-one, target side", "target", "one-to-one", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLinkFixture(t)
			f.link("dept", "depts", tc.role, tc.relType)
			f.expectTable("people", "bigint", "dept")
			if tc.copied {
				f.expectTable("depts", "bigint", "dept_back")
			}
			f.expectInsert()
			if tc.copied {
				f.expectCopy("dept", "depts", "dept_back")
			}
			f.sql.ExpectCommit()
			require.NoError(t, f.duplicate())
		})
	}
}

func TestDuplicateRow_LinksInsideOneTable(t *testing.T) {
	f := newLinkFixture(t)
	f.selfLink("related", "many-to-many")
	f.selfLink("subtasks", "has-many")
	f.selfLink("mentor", "one-to-one")
	f.expectTable("people", "bigint", "related", "subtasks", "mentor")
	f.expectInsert()
	f.expectCopy("related", "people", nil) // one-way: the linked records don't store the link
	f.sql.ExpectCommit()
	require.NoError(t, f.duplicate())
}

func TestDuplicateRow_LinkedTablesAreLockedInOrder(t *testing.T) {
	f := newLinkFixture(t)
	f.link("z", "zebras", "source", "many-to-many")
	f.link("a", "apples", "source", "many-to-many")
	f.expectTable("people", "integer", "z", "a")
	f.expectTable("zebras", "bigint", "z_back")
	f.expectTable("apples", "bigint", "a_back")
	f.expectInsert()
	f.expectCopy("a", "apples", "a_back")
	f.expectCopy("z", "zebras", "z_back")
	f.sql.ExpectCommit()
	require.NoError(t, f.duplicate())
}

func TestDuplicateRow_LinksLeftEmpty(t *testing.T) {
	t.Run("the table has a uuid id", func(t *testing.T) {
		f := newLinkFixture(t)
		f.link("dept", "depts", "target", "has-many")
		f.expectTable("people", "uuid", "dept")
		f.expectInsert()
		f.sql.ExpectCommit()
		require.NoError(t, f.duplicate())
	})
	t.Run("the linked table has a uuid id", func(t *testing.T) {
		f := newLinkFixture(t)
		f.link("dept", "depts", "target", "has-many")
		f.expectTable("people", "bigint", "dept")
		f.expectTable("depts", "uuid", "dept_back")
		f.expectInsert()
		f.sql.ExpectCommit()
		require.NoError(t, f.duplicate())
	})
	t.Run("the relation no longer exists", func(t *testing.T) {
		f := newLinkFixture(t)
		f.addColumn(linkCol(uuid.New(), f.people.ID.String(), "gone", "source", "x", "many-to-many", "dept", "JSONB"))
		f.rel.On("GetRelationByID", mock.Anything, "gone", relSchema).Return(tenant.Relation{}, app_errors.InvalidPayload)
		f.expectTable("people", "bigint", "dept")
		f.expectInsert()
		f.sql.ExpectCommit()
		require.NoError(t, f.duplicate())
	})
	t.Run("the other side no longer exists", func(t *testing.T) {
		f := newLinkFixture(t)
		relation := f.link("dept", "depts", "source", "many-to-many")
		for i, c := range f.columns {
			if c.ID.String() == relation.TargetColumnID {
				f.columns = append(f.columns[:i], f.columns[i+1:]...)
				break
			}
		}
		f.expectTable("people", "bigint", "dept")
		f.expectInsert()
		f.sql.ExpectCommit()
		require.NoError(t, f.duplicate())
	})
}

func TestDuplicateRow_LinkFailuresSaveNothing(t *testing.T) {
	t.Run("the relation can't be read", func(t *testing.T) {
		f := newLinkFixture(t)
		f.addColumn(linkCol(uuid.New(), f.people.ID.String(), "r", "source", "x", "many-to-many", "dept", "JSONB"))
		f.rel.On("GetRelationByID", mock.Anything, "r", relSchema).Return(tenant.Relation{}, app_errors.DatabaseError)
		f.expectTable("people", "bigint", "dept")
		assert.ErrorIs(t, f.duplicate(), app_errors.DatabaseError)
	})
	t.Run("the linked table can't be read", func(t *testing.T) {
		f := newLinkFixture(t)
		f.link("dept", "depts", "source", "many-to-many")
		f.expectTable("people", "bigint", "dept")
		f.sql.ExpectQuery("FROM pg_attribute").WillReturnError(errWorld)
		assert.ErrorIs(t, f.duplicate(), app_errors.DatabaseError)
	})
	t.Run("a link can't be saved", func(t *testing.T) {
		f := newLinkFixture(t)
		f.link("dept", "depts", "source", "many-to-many")
		f.expectTable("people", "bigint", "dept")
		f.expectTable("depts", "bigint", "dept_back")
		f.expectInsert()
		f.sql.ExpectExec("link_copy_row").WillReturnError(&pq.Error{Code: "P0001", Message: "HR is closed"})
		f.sql.ExpectRollback()
		err := f.duplicate()
		assert.ErrorIs(t, err, app_errors.DatabaseError)
		assert.ErrorContains(t, err, "HR is closed")
	})
	t.Run("the transaction can't start", func(t *testing.T) {
		f := newLinkFixture(t)
		f.expectTable("people", "bigint")
		f.sql.ExpectBegin().WillReturnError(errWorld)
		assert.ErrorIs(t, f.duplicate(), app_errors.DatabaseError)
	})
	t.Run("the commit fails", func(t *testing.T) {
		f := newLinkFixture(t)
		f.expectTable("people", "bigint")
		f.expectInsert()
		f.sql.ExpectCommit().WillReturnError(errWorld)
		assert.ErrorIs(t, f.duplicate(), app_errors.DatabaseError)
	})
}
