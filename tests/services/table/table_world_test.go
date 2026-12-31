// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package table_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/go-postgres-rest/pkg"
	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	services "github.com/aptlogica/sereni-base/internal/services/table"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tableWorld is a base held in memory, for the tests of split and merge: tables, fields and rows can be read, made and
// deleted. The SQL that copies and deletes rows goes to sqlmock, which checks every statement and its order.
type tableWorld struct {
	svc         interfaces.TableManagementService
	sql         sqlmock.Sqlmock
	rel         *MockRelationshipService
	baseID      uuid.UUID
	models      []tenant.Model
	columns     []tenant.Column
	rows        map[string][]map[string]interface{}
	keys        map[string]string // primary key of a table, by alias, as Postgres gives it
	constraints []map[string]interface{}
	// fail makes a call fail; the key is the service and the method
	fail map[string]error
}

var errWorld = errors.New("database is down")

func newTableWorld(t *testing.T) *tableWorld {
	t.Helper()
	db, sqlMock, err := sqlmock.New()
	require.NoError(t, err)
	w := &tableWorld{sql: sqlMock, rel: &MockRelationshipService{}, baseID: uuid.New(), rows: map[string][]map[string]interface{}{}, keys: map[string]string{}, fail: map[string]error{}}
	t.Cleanup(func() {
		assert.NoError(t, sqlMock.ExpectationsWereMet())
		db.Close()
	})
	repo := &pkg.DatabaseService{TableService: &worldTables{StubTableService: &StubTableService{}, w: w}, BulkService: &StubBulkService{}, DB: db}
	w.svc = services.NewTableManagementService("postgres", repo, &worldModels{w: w}, &worldColumns{w: w}, &worldViews{w: w}, w.rel, &MockAssetManagementService{})
	return w
}

// addTable adds a table with the system fields and the given fields; the fields get their order from their place
func (w *tableWorld) addTable(title, alias string, fields ...tenant.Column) (tenant.Model, []tenant.Column) {
	order, about := float64(len(w.models)+1), "about "+title
	m := tenant.Model{ID: uuid.New(), BaseID: w.baseID, WorkspaceID: uuid.New(), Title: title, Alias: alias, OrderIndex: &order, Description: &about}
	w.models = append(w.models, m)
	for _, name := range []string{"id", "created_time", "last_modified_time", "created_by", "last_modified_by"} {
		c := worldField(name, name, "text", nil)
		c.ModelID, c.BaseID, c.System = m.ID.String(), w.baseID.String(), true
		w.columns = append(w.columns, c)
	}
	out := make([]tenant.Column, len(fields))
	for i, c := range fields {
		at := float64(i + 1)
		c.ModelID, c.BaseID, c.OrderIndex = m.ID.String(), w.baseID.String(), &at
		w.columns = append(w.columns, c)
		out[i] = c
	}
	return m, out
}

func worldField(title, name, uidt string, meta map[string]interface{}) tenant.Column {
	dt := "TEXT"
	return tenant.Column{ID: uuid.New(), Title: title, ColumnName: name, UIDT: uidt, DT: &dt, Meta: meta}
}

func (w *tableWorld) hasTable(title string) bool {
	return slices.ContainsFunc(w.models, func(m tenant.Model) bool { return m.Title == title })
}

// fieldsOf are the titles of the fields of a table that are not system fields
func (w *tableWorld) fieldsOf(modelID string) []string {
	out := []string{}
	for _, c := range w.columns {
		if c.ModelID == modelID && !c.System {
			out = append(out, c.Title)
		}
	}
	return out
}

func (w *tableWorld) countIs(table string, n int) {
	w.sql.ExpectQuery(`^SELECT COUNT\(\*\) FROM ` + table + `$`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(n))
}

func done(n int64) driver.Result { return sqlmock.NewResult(0, n) }

type worldModels struct {
	interfaces.ModelService
	w *tableWorld
}

func (s *worldModels) Create(_ context.Context, in dto.ModelInsertion, _ string) (tenant.Model, error) {
	if err := s.w.fail["model.Create"]; err != nil {
		return tenant.Model{}, err
	}
	order := in.OrderIndex
	m := tenant.Model{ID: uuid.MustParse(in.ID), BaseID: uuid.MustParse(in.BaseID), WorkspaceID: uuid.MustParse(in.WorkspaceID),
		Title: in.Title, Alias: in.Alias, OrderIndex: &order, Description: &in.Description, CreatedBy: in.CreatedBy}
	s.w.models = append(s.w.models, m)
	return m, nil
}

func (s *worldModels) GetModelByID(_ context.Context, _, id string) (tenant.Model, error) {
	for _, m := range s.w.models {
		if m.ID.String() == id {
			return m, nil
		}
	}
	return tenant.Model{}, app_errors.TableNotFound
}

func (s *worldModels) GetModelByBaseID(_ context.Context, _, baseID string) ([]tenant.Model, error) {
	var out []tenant.Model
	for _, m := range s.w.models {
		if m.BaseID.String() == baseID {
			out = append(out, m)
		}
	}
	return out, s.w.fail["model.GetModelByBaseID"]
}

func (s *worldModels) DeleteModel(_ context.Context, _, id string) error {
	if err := s.w.fail["model.DeleteModel"]; err != nil {
		return err
	}
	s.w.models = slices.DeleteFunc(s.w.models, func(m tenant.Model) bool { return m.ID.String() == id })
	return nil
}

type worldColumns struct {
	interfaces.ColumnService
	w *tableWorld
}

func (s *worldColumns) add(in dto.ColumnInsertion) tenant.Column {
	c := tenant.Column{ID: in.ID, ModelID: in.ModelID.String(), BaseID: in.BaseID.String(), Title: in.Title, ColumnName: in.ColumnName,
		UIDT: in.UIDT, DT: in.DT, Description: in.Description, Meta: in.Meta, System: in.System, OrderIndex: in.OrderIndex}
	s.w.columns = append(s.w.columns, c)
	return c
}

func (s *worldColumns) Create(_ context.Context, in dto.ColumnInsertion, _ string) (tenant.Column, error) {
	if err := s.w.fail["column.Create"]; err != nil {
		return tenant.Column{}, err
	}
	return s.add(in), nil
}

func (s *worldColumns) BulkInsert(in []dto.ColumnInsertion, _ string) ([]tenant.Column, error) {
	var out []tenant.Column
	for _, c := range in {
		out = append(out, s.add(c))
	}
	return out, nil
}

func (s *worldColumns) GetColumnByID(_ context.Context, _, id string) (tenant.Column, error) {
	for _, c := range s.w.columns {
		if c.ID.String() == id {
			return c, nil
		}
	}
	return tenant.Column{}, app_errors.ColumnNotFound
}

func (s *worldColumns) GetColumnByModelID(_ context.Context, _, modelID string) ([]tenant.Column, error) {
	var out []tenant.Column
	for _, c := range s.w.columns {
		if c.ModelID == modelID {
			out = append(out, c)
		}
	}
	return out, s.w.fail["column.GetColumnByModelID"]
}

func (s *worldColumns) GetAllColumns(context.Context, string) ([]tenant.Column, error) {
	return s.w.columns, nil
}

func (s *worldColumns) UpdateColumn(_ context.Context, _, id string, req dto.ColumnUpdate) (tenant.Column, error) {
	if err := s.w.fail["column.UpdateColumn"]; err != nil {
		return tenant.Column{}, err
	}
	for i := range s.w.columns {
		if s.w.columns[i].ID.String() == id {
			if req.Meta != nil {
				s.w.columns[i].Meta = *req.Meta
			}
			return s.w.columns[i], nil
		}
	}
	return tenant.Column{}, app_errors.ColumnNotFound
}

func (s *worldColumns) DeleteColumn(_ context.Context, _, id string) error {
	if err := s.w.fail["column.DeleteColumn"]; err != nil {
		return err
	}
	s.w.columns = slices.DeleteFunc(s.w.columns, func(c tenant.Column) bool { return c.ID.String() == id })
	return nil
}

type worldViews struct {
	interfaces.ViewService
	w *tableWorld
}

func (s *worldViews) Create(_ context.Context, in dto.ViewInsertion, _ string) (tenant.View, error) {
	return tenant.View{ID: in.ID, ModelID: in.ModelID.String(), BaseID: in.BaseID.String(), Title: in.Title, Meta: in.Meta}, nil
}

func (s *worldViews) GetViewsByModelID(context.Context, string, string) ([]tenant.View, error) {
	return nil, nil
}

// worldTables answers the reads; the changes of the database structure succeed without doing anything
type worldTables struct {
	*StubTableService
	w *tableWorld
}

func (s *worldTables) GetTableData(table string, _ dbModels.QueryParams) ([]map[string]interface{}, error) {
	if table == guardConstraintsTable {
		return s.w.constraints, s.w.fail["constraints"]
	}
	for _, m := range s.w.models {
		if table == `"schema"."`+m.Alias+`"` {
			return s.w.rows[m.Alias], s.w.fail["rows."+m.Alias]
		}
	}
	return nil, nil
}

func (s *worldTables) GetByFunction(_ context.Context, name string, args map[string]interface{}) ([]map[string]interface{}, error) {
	if name != "public.link_key_columns" {
		return nil, nil
	}
	if err := s.w.fail["keys"]; err != nil {
		return nil, err
	}
	for alias, key := range s.w.keys {
		if args["p_table"] == `"schema"."`+alias+`"` {
			return []map[string]interface{}{{"link_key_columns": key}}, nil
		}
	}
	return []map[string]interface{}{{"link_key_columns": "{id}"}}, nil
}
