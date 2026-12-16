// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Parts is a table without an id column, keyed by Code + Year: records are named by their row key, and no query
// may touch a column named id.

const partsURL = "/api/v1/" + mockBS + "/tables/Parts"

// keyWriter is a record service for a table keyed by code + year; it keeps what the API asked for
type keyWriter struct {
	updates []dto.APIRecordUpdate
	deleted [][]string
	created []map[string]interface{}
}

func (w *keyWriter) CreateRecordsForAPI(_ context.Context, _ string, _ tenant.Model, records []map[string]interface{}) ([]map[string]interface{}, error) {
	out := make([]map[string]interface{}, len(records))
	for i, r := range records {
		w.created = append(w.created, r)
		out[i] = map[string]interface{}{"created_time": "2026-11-03T10:15:00", "last_modified_time": "2026-11-03T10:15:00"}
		for k, v := range r {
			out[i][k] = v
		}
	}
	return out, nil
}

func (w *keyWriter) UpdateRecordsForAPI(_ context.Context, _ string, _ tenant.Model, updates []dto.APIRecordUpdate) ([]map[string]interface{}, error) {
	w.updates = append(w.updates, updates...)
	out := make([]map[string]interface{}, len(updates))
	for i, u := range updates {
		out[i] = map[string]interface{}{"code": "C1", "year": json.Number("2026"), "created_time": "2026-11-03T10:15:00", "last_modified_time": "2026-11-04T08:00:00"}
		for k, v := range u.Values {
			out[i][k] = v
		}
	}
	return out, nil
}

func (w *keyWriter) DeleteRecordsForAPI(_ context.Context, _ string, _ tenant.Model, ids []string) ([]string, error) {
	w.deleted = append(w.deleted, ids)
	return nil, nil
}

func (w *keyWriter) UpdateRawDataForLinks(context.Context, string, dto.UpdateRowDataLinksRequest) (dto.RecordResponse, error) {
	return dto.RecordResponse{}, nil
}

func newPartsAPI(t *testing.T) (*mockAPI, *keyWriter) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	writer := &keyWriter{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	r.Use(withSecretKey)
	platform.NewAPI(db, "public", writer, 600).WithAccess(&fakeAccess{}).Register(r.Group("/api/v1"))
	m := &mockAPI{r: r, mock: mock}
	m.mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).WithArgs(mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}).AddRow(mockTableID, mockBaseID, "Parts", "parts_x"))
	cols := sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"})
	cols.AddRow("aaaaaaaa-0000-0000-0000-000000000001", "Code", "code", "text", "", "{}", false, 0)
	cols.AddRow("aaaaaaaa-0000-0000-0000-000000000002", "Year", "year", "number", "", "{}", false, 1)
	cols.AddRow("aaaaaaaa-0000-0000-0000-000000000003", "Qty", "qty", "number", "", "{}", false, 2)
	cols.AddRow("aaaaaaaa-0000-0000-0000-000000000004", "Created Time", "created_time", "datetime", "", "{}", true, 3)
	m.expectCodeYearKey()
	m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTableID).WillReturnRows(cols)
	return m, writer
}

// expectCodeYearKey answers the primary key lookup: code + year
func (m *mockAPI) expectCodeYearKey() {
	m.mock.ExpectQuery(q(`FROM pg_index i`)).WillReturnRows(sqlmock.NewRows([]string{"attname"}).AddRow("code").AddRow("year"))
}

func partsRowKey(t *testing.T, code, year string) string {
	t.Helper()
	rk, err := rowkey.Key{"code", "year"}.Encode([]string{code, year})
	require.NoError(t, err)
	return rk
}

const partRow = `{"code":"C1","year":2026,"qty":7,"created_time":"2026-11-03T10:15:00","last_modified_time":"2026-11-04T08:00:00"}`

// onlyExpectedQueries checks that every expected query ran and no other did: none of them names a column called id
func onlyExpectedQueries(t *testing.T, m *mockAPI) {
	t.Helper()
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestPartsListUsesTheKeyForOrderAndIDs(t *testing.T) {
	m, _ := newPartsAPI(t)
	m.expectCodeYearKey()
	m.mock.ExpectQuery(regexp.QuoteMeta(`SELECT row_to_json(t)::text, json_build_array(t."code", t."year")::text FROM "public"."parts_x" AS t ` +
		`ORDER BY t."code" ASC NULLS LAST, t."year" ASC NULLS LAST LIMIT $1`)).WithArgs(51).
		WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}).AddRow(partRow, `["C1", 2026]`))
	w, res := m.do("GET", partsURL+"/records", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	onlyExpectedQueries(t, m)

	var recs []apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &recs))
	require.Len(t, recs, 1)
	assert.Equal(t, partsRowKey(t, "C1", "2026"), recs[0].ID, "the record is named by its row key, not rec_…")
	assert.Equal(t, map[string]interface{}{"Code": "C1", "Year": float64(2026)}, recs[0].Key)
	assert.Equal(t, float64(7), recs[0].Fields["Qty"])
}

func TestPartsGetUpdateDeleteByRowKey(t *testing.T) {
	rk := partsRowKey(t, "C1", "2026")

	// GET: found through the key columns, read through them
	m, _ := newPartsAPI(t)
	m.expectCodeYearKey()
	m.mock.ExpectQuery(q(`FROM "public"."parts_x" AS t WHERE "t"."code" = $1 AND "t"."year" = $2 LIMIT 2`)).WithArgs("C1", "2026").
		WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(partRow))
	m.mock.ExpectQuery(q(`FROM "public"."parts_x" AS t WHERE "t"."code" = $1 AND "t"."year" = $2`)).WithArgs("C1", "2026").
		WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(partRow))
	w, res := m.do("GET", partsURL+"/records/"+rk, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var rec apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &rec))
	assert.Equal(t, rk, rec.ID)
	onlyExpectedQueries(t, m)

	// A plain value is not a record of a two-column key
	m, _ = newPartsAPI(t)
	m.expectCodeYearKey()
	w, res = m.do("GET", partsURL+"/records/C1", nil)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.NotNil(t, res.Error)
	assert.Contains(t, res.Error.Message, "Code + Year")

	// PATCH: the service gets the row key
	m, writer := newPartsAPI(t)
	m.expectCodeYearKey()
	m.mock.ExpectQuery(q(`WHERE "t"."code" = $1 AND "t"."year" = $2 LIMIT 2`)).WithArgs("C1", "2026").
		WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(partRow))
	w, res = m.do("PATCH", partsURL+"/records/"+rk, map[string]interface{}{"fields": map[string]interface{}{"Qty": 9}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Len(t, writer.updates, 1)
	assert.Equal(t, rk, writer.updates[0].RowID)
	require.NoError(t, json.Unmarshal(res.Data, &rec))
	assert.Equal(t, rk, rec.ID)
	onlyExpectedQueries(t, m)

	// DELETE: the key of the record is read through the key columns, the service gets the row key
	m, writer = newPartsAPI(t)
	m.expectCodeYearKey()
	m.mock.ExpectQuery(q(`WHERE "t"."code" = $1 AND "t"."year" = $2 LIMIT 2`)).WithArgs("C1", "2026").
		WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(partRow))
	m.mock.ExpectQuery(q(`WHERE ("t"."code"::text, "t"."year"::text) IN (($1, $2))`)).WithArgs("C1", "2026").
		WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(partRow))
	w, res = m.do("DELETE", partsURL+"/records/"+rk, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, [][]string{{rk}}, writer.deleted)
	var del struct {
		ID      string                 `json:"id"`
		Key     map[string]interface{} `json:"key"`
		Deleted bool                   `json:"deleted"`
	}
	require.NoError(t, json.Unmarshal(res.Data, &del))
	assert.Equal(t, rk, del.ID)
	assert.True(t, del.Deleted)
	assert.Equal(t, map[string]interface{}{"Code": "C1", "Year": float64(2026)}, del.Key)
	onlyExpectedQueries(t, m)
}

func TestPartsCreateAnswersWithTheRowKey(t *testing.T) {
	m, writer := newPartsAPI(t)
	m.expectCodeYearKey()
	w, res := m.do("POST", partsURL+"/records", map[string]interface{}{"fields": map[string]interface{}{"Code": "C2", "Year": 2027, "Qty": 1}})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Len(t, writer.created, 1)
	var rec apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &rec))
	assert.Equal(t, partsRowKey(t, "C2", "2027"), rec.ID)
	onlyExpectedQueries(t, m)
}

func TestPartsFilterOnIDNeedsAnIDColumn(t *testing.T) {
	m, _ := newPartsAPI(t)
	m.expectCodeYearKey()
	w, res := m.do("GET", partsURL+"/records?filter[id]=rec_1", nil)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.NotNil(t, res.Error)
	assert.Equal(t, "bad_request", res.Error.Code)

	m, _ = newPartsAPI(t)
	m.expectCodeYearKey()
	w, res = m.do("GET", partsURL+"/records?sort=id", nil)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.NotNil(t, res.Error)
}
