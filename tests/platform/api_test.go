package platform_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	mockBS       = "bs_abcdefghij"
	mockWSID     = "11111111-1111-1111-1111-111111111111"
	mockBaseID   = "22222222-2222-2222-2222-222222222222"
	mockTableID  = "33333333-3333-3333-3333-333333333333"
	mockTargetID = "44444444-4444-4444-4444-444444444444"
	mockAlias    = "orders_1762164900_ab12"
)

// fakeWriter records the writes the API asks for and returns rows built from them
type fakeWriter struct {
	created [][]map[string]interface{}
	err     error
}

func (f *fakeWriter) CreateRecordsForAPI(_ context.Context, _ string, _ tenant.Model, records []map[string]interface{}, _ [][]dto.APILinkWrite) ([]map[string]interface{}, error) {
	f.created = append(f.created, records)
	if f.err != nil {
		return nil, f.err
	}
	out := make([]map[string]interface{}, len(records))
	for i := range records {
		out[i] = map[string]interface{}{"id": json.Number("7"), "created_time": "2026-11-03T10:15:00", "last_modified_time": "2026-11-03T10:15:00"}
		for k, v := range records[i] {
			out[i][k] = v
		}
	}
	return out, nil
}

func (f *fakeWriter) UpdateRecordsForAPI(context.Context, string, tenant.Model, []dto.APIRecordUpdate) ([]map[string]interface{}, error) {
	return nil, f.err
}

func (f *fakeWriter) DeleteRecordsForAPI(context.Context, string, tenant.Model, []string) ([]string, error) {
	return nil, f.err
}

type mockAPI struct {
	settings string // of the base; empty: none
	r        *gin.Engine
	mock     sqlmock.Sqlmock
	writer   *fakeWriter
	access   *fakeAccess
	// noBase stops do from expecting the base lookup, for tests that expect it themselves
	noBase bool
}

func newMockAPI(t *testing.T, rateLimit int) *mockAPI {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	// Every request reads the base first (do expects it), so the base lookup comes after the queries a
	// test expects up front; other queries still match in the order they were expected
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	writer := &fakeWriter{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	r.Use(withSecretKey)
	access := &fakeAccess{}
	platform.NewAPI(db, "public", writer, rateLimit).WithAccess(access).Register(r.Group("/api/v1"))
	return &mockAPI{r: r, mock: mock, writer: writer, access: access}
}

func q(s string) string { return regexp.QuoteMeta(s) }

// expectBase expects the base lookup every request makes: found, at schema version 1
func (m *mockAPI) expectBase() {
	m.mock.ExpectQuery(q(`FROM "public".base_api a JOIN "public".bases b ON b.id = a.base_id`)).WithArgs(mockBS).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "schema_version", "settings", "owner"}).AddRow(mockBaseID, mockWSID, 1, cmp.Or(m.settings, "{}"), ""))
}

// expectSchema expects the reads of the base, the table and its fields; extra
// columns are added after the table's own
func (m *mockAPI) expectSchema(extra ...[3]string) {
	m.mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).WithArgs(mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}).AddRow(mockTableID, mockBaseID, "Orders", mockAlias))
	cols := sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"})
	add := func(id, title, column, uidt, meta string, system bool) {
		cols.AddRow(id, title, column, uidt, "", meta, system, 0)
	}
	add("aaaaaaaa-0000-0000-0000-000000000001", "Id", "id", "number", "{}", true)
	add("aaaaaaaa-0000-0000-0000-000000000002", "Created Time", "created_time", "datetime", "{}", true)
	add("aaaaaaaa-0000-0000-0000-000000000003", "Title", "title_x", "text", "{}", false)
	add("aaaaaaaa-0000-0000-0000-000000000004", "Price", "price_x", "decimal", "{}", false)
	add("aaaaaaaa-0000-0000-0000-000000000005", "Status", "status_x", "select", `{"options":[{"option":"Open"},{"option":"Done"}]}`, false)
	add("aaaaaaaa-0000-0000-0000-000000000006", "Tags", "tags_x", "multiSelect", `{"options":["red","blue"]}`, false)
	add("aaaaaaaa-0000-0000-0000-000000000007", "At", "at_x", "datetime", "{}", false)
	add("aaaaaaaa-0000-0000-0000-000000000008", "Took", "took_x", "duration", "{}", false)
	add("aaaaaaaa-0000-0000-0000-000000000009", "Extra", "extra_x", "json", "{}", false)
	add("aaaaaaaa-0000-0000-0000-00000000000a", "Owners", "owners_x", "user", `{"allowMultiple":true}`, false)
	add("aaaaaaaa-0000-0000-0000-00000000000b", "Files", "files_x", "attachment", "{}", false)
	add("aaaaaaaa-0000-0000-0000-00000000000c", "Customer", "customer_x", "links",
		`{"entity_role":"source","relation":{"with":"`+mockTargetID+`","type":"has-many"}}`, false)
	add("aaaaaaaa-0000-0000-0000-00000000000d", "Dup", "dup_1", "text", "{}", false)
	add("aaaaaaaa-0000-0000-0000-00000000000e", "Dup", "dup_2", "text", "{}", false)
	add("aaaaaaaa-0000-0000-0000-00000000000f", "Go", "button_x", "button", "{}", false)
	add("aaaaaaaa-0000-0000-0000-000000000010", "Total", "total_x", "formula", "{}", false)
	for _, c := range extra {
		add(c[0], c[1], "", "lookup", c[2], false)
	}
	m.expectDefaultKey()
	m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTableID).WillReturnRows(cols)
}

func (m *mockAPI) expectLinkTarget() {
	m.mock.ExpectQuery(q(`FROM "public".models WHERE id = $1 AND base_id = $2`)).WithArgs(mockTargetID, mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}).AddRow(mockTargetID, mockBaseID, "Customers", "customers_x"))
	// The linked table's primary key names its records in link objects and filters
	m.expectDefaultKey()
}

// expectDefaultKey answers the primary key lookup of a record ID or key: the default key, id
func (m *mockAPI) expectDefaultKey() {
	m.mock.ExpectQuery(q(`FROM pg_index i`)).WillReturnRows(sqlmock.NewRows([]string{"attname"}).AddRow("id"))
}

func (m *mockAPI) do(method, path string, body interface{}) (*httptest.ResponseRecorder, apiEnvelope) {
	if !m.noBase && strings.HasPrefix(path, "/api/v1/"+mockBS+"/") {
		m.expectBase()
	}
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	w := httptest.NewRecorder()
	m.r.ServeHTTP(w, httptest.NewRequest(method, path, reader))
	var out apiEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

const ordersURL = "/api/v1/" + mockBS + "/tables/Orders"

func TestAPIUnknownBaseIsCachedAsMiss(t *testing.T) {
	m := newMockAPI(t, 600)
	m.noBase = true
	m.mock.ExpectQuery(q(`FROM "public".base_api a JOIN`)).WithArgs(mockBS).WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "schema_version"}))

	for i := 0; i < 2; i++ {
		w, res := m.do("GET", "/api/v1/"+mockBS+"/tables", nil)
		assert.Equal(t, http.StatusNotFound, w.Code)
		require.NotNil(t, res.Error)
		assert.Equal(t, "not_found", res.Error.Code)
		assert.Equal(t, "null", string(res.Data), "errors have data: null")
		assert.Equal(t, w.Header().Get("X-Request-Id"), res.Meta["request_id"])
	}
	assert.NoError(t, m.mock.ExpectationsWereMet(), "the second request is answered from the cache")

	// Not a public ID at all: no query
	w, res := m.do("GET", "/api/v1/base-x/tables", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "not_found", res.Error.Code)
}

func TestAPIListRecordsConvertsValuesAndPages(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	row := `{"id":5,"created_time":"2026-11-03T10:15:00.5","last_modified_time":"2026-11-04T08:00:00",` +
		`"title_x":"Hello","price_x":12.50,"status_x":"Open","tags_x":["red"],"at_x":"2026-11-03T04:45:00",` +
		`"took_x":"90","extra_x":"{\"a\":1}","owners_x":"u1, u2","files_x":[{"id":"f1","title":"a.png","url":"http://x/a.png","size":10,"mime_type":"image/png","width":3}],` +
		`"customer_x":[{"id":12},{"id":13}],"dup_1":"one","dup_2":"two","button_x":"ignored","total_x":"stale"}`
	m.mock.ExpectQuery(q(`SELECT row_to_json(t)::text, json_build_array(t."price_x", t."id")::text FROM "public"."`+mockAlias+`" AS t `+
		`WHERE ("status_x" = $1) ORDER BY t."price_x" DESC NULLS FIRST, t."id" ASC NULLS LAST LIMIT $2`)).
		WithArgs("Open", 2).
		WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}).AddRow(row, `[12.50, 5]`).
			AddRow(strings.Replace(row, `"id":5`, `"id":6`, 1), `[12.50, 6]`))
	m.expectDefaultKey()
	m.expectLinkTarget()

	w, res := m.do("GET", ordersURL+"/records?limit=1&filter[Status]=Open&sort=-Price", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, m.mock.ExpectationsWereMet())

	var recs []apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &recs))
	require.Len(t, recs, 1, "limit+1 rows are read to know there is another page")
	rec := recs[0]
	assert.Equal(t, "rec_5", rec.ID)
	assert.Equal(t, "2026-11-03T10:15:00.5Z", rec.CreatedAt)
	assert.Equal(t, "2026-11-04T08:00:00Z", rec.UpdatedAt)
	f := rec.Fields
	assert.Equal(t, "Hello", f["Title"])
	assert.Equal(t, 12.5, f["Price"])
	assert.Equal(t, []interface{}{"red"}, f["Tags"])
	assert.Equal(t, "2026-11-03T04:45:00Z", f["At"])
	assert.Equal(t, float64(90), f["Took"], "duration minutes are a number")
	assert.NotContains(t, f, "Total", "formula fields aren't in the API: the stored value can be out of date")
	assert.Equal(t, map[string]interface{}{"a": float64(1)}, f["Extra"], "json text is returned as JSON")
	assert.Equal(t, []interface{}{
		map[string]interface{}{"id": "u1", "type": "serenibase_user", "name": nil},
		map[string]interface{}{"id": "u2", "type": "serenibase_user", "name": nil},
	}, f["Owners"], "users are objects; without a name when they can't be found")
	assert.Equal(t, []interface{}{map[string]interface{}{"id": "f1", "url": "http://x/a.png", "name": "a.png", "size": float64(10), "type": "image/png"}}, f["Files"])
	assert.Equal(t, []interface{}{map[string]interface{}{"id": "rec_12"}, map[string]interface{}{"id": "rec_13"}}, f["Customer"],
		"links are objects with the record's id")
	assert.Equal(t, "one", f["fld_aaaaaaaa00000000000000000000000d"], "fields sharing a name are keyed by ID")
	assert.Equal(t, "two", f["fld_aaaaaaaa00000000000000000000000e"])
	assert.NotContains(t, f, "Go", "buttons are not data")
	assert.NotContains(t, f, "Id")

	assert.Equal(t, true, res.Meta["has_more"])
	assert.Equal(t, float64(1), res.Meta["limit"])
	next, _ := res.Meta["next_cursor"].(string)
	require.NotEmpty(t, next)

	// Field order in "fields" follows the table
	raw := string(res.Data)
	assert.Less(t, strings.Index(raw, `"Title"`), strings.Index(raw, `"Price"`))

	// The next page starts after the last record (Price 12.50, id 5), with the exact values from the cursor;
	// the schema comes from the cache
	m.mock.ExpectQuery(q(`WHERE (("status_x" = $1)) AND ((t."price_x" < $2) OR (t."price_x" = $2 AND t."id" > $3)) `+
		`ORDER BY t."price_x" DESC NULLS FIRST, t."id" ASC NULLS LAST LIMIT $4`)).WithArgs("Open", "12.50", "5", 2).
		WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
	m.expectDefaultKey()
	w, res = m.do("GET", ordersURL+"/records?limit=1&filter[Status]=Open&sort=-Price&cursor="+url.QueryEscape(next), nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, false, res.Meta["has_more"])
	assert.Nil(t, res.Meta["next_cursor"])
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestAPIQueryRecordsTakesPostAndQueryMethods(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	body := map[string]interface{}{
		"where": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"field": "Status", "value": "Open"}}},
		"sort":  "-Price", "limit": 1,
	}
	row := `{"id":5,"created_time":"2026-11-03T10:15:00","last_modified_time":"2026-11-03T10:15:00","status_x":"Open"}`
	pageRows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"row", "keys"}).AddRow(row, `[null, 5]`).AddRow(strings.Replace(row, `"id":5`, `"id":6`, 1), `[null, 6]`)
	}

	m.mock.ExpectQuery(q(`"status_x" = $1`)).WithArgs("Open", 2).WillReturnRows(pageRows())
	m.expectDefaultKey()
	m.expectLinkTarget()
	w, res := m.do("POST", ordersURL+"/records/query", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	next, _ := res.Meta["next_cursor"].(string)
	require.NotEmpty(t, next)

	// QUERY runs the same handler; a cursor from POST carries on with QUERY
	m.mock.ExpectQuery(q(`"status_x" = $1`)).WithArgs("Open", 2).WillReturnRows(pageRows())
	m.expectDefaultKey() // the table's key and the linked table's key
	m.expectDefaultKey()
	w, res2 := m.do("QUERY", ordersURL+"/records/query", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, string(res.Data), string(res2.Data), "POST and QUERY return the same records")

	body["cursor"] = next
	// The last record had no Price; sorted descending, empty values come first, so every priced record and
	// the empty ones with a higher id come after it
	m.mock.ExpectQuery(q(`AND ((t."price_x" IS NOT NULL) OR (t."price_x" IS NULL AND t."id" > $2))`)).WithArgs("Open", "5", 2).
		WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
	m.expectDefaultKey()
	w, _ = m.do("QUERY", ordersURL+"/records/query", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

// Formula fields aren't in the API; naming one says so, instead of claiming the field doesn't exist
func TestAPIFormulaFieldsAreHidden(t *testing.T) {
	for _, query := range []string{"filter[Total]=1", "sort=Total", "select=Total", "filter[fld_aaaaaaaa000000000000000000000010]=1"} {
		m := newMockAPI(t, 600)
		m.expectSchema()
		w, res := m.do("GET", ordersURL+"/records?"+query, nil)
		require.Equal(t, http.StatusBadRequest, w.Code, query)
		require.NotNil(t, res.Error, query)
		assert.Contains(t, res.Error.Message, `"Total" is a formula field. Formula fields aren't in the API yet`, query)
		assert.NotContains(t, res.Error.Message, "Did you mean", query)
		assert.NoError(t, m.mock.ExpectationsWereMet(), query)
	}
}

// Options in the URL of /records/query used to be ignored, so ?filter[Status]=Open returned every record
func TestAPIQueryRecordsRejectsURLOptions(t *testing.T) {
	cases := []struct{ method, query, want string }{
		{"POST", "?filter[Status]=Open", `Move filter[Status] into where, e.g. {"where": {"field":"Status","op":"eq","value":"Open"}}`},
		{"POST", "?filter[Price][gt]=5", `{"field":"Price","op":"gt","value":"5"}`},
		{"QUERY", "?keys=id", `QUERY /records/query reads its options from the body, not the URL. Send "keys" in the body instead.`},
		{"POST", "?filter=x", `Move filter into where`},
		// G11: every wrong option in one answer; filter[...] options become one where
		{"POST", "?filter[Status]=Open&filter[Price][gt]=5&keys=id&limit=5",
			`POST /records/query reads its options from the body, not the URL. Move filter[Price][gt] and filter[Status] into where, e.g. ` +
				`{"where": {"match": "all", "conditions": [{"field":"Price","op":"gt","value":"5"}, {"field":"Status","op":"eq","value":"Open"}]}}. ` +
				`Send "keys" and "limit" in the body instead.`},
	}
	for _, tc := range cases {
		m := newMockAPI(t, 600)
		m.expectSchema()
		w, res := m.do(tc.method, ordersURL+"/records/query"+tc.query, map[string]interface{}{})
		require.Equal(t, http.StatusBadRequest, w.Code, tc.query)
		require.NotNil(t, res.Error, tc.query)
		assert.Equal(t, "bad_request", string(res.Error.Code), tc.query)
		assert.Contains(t, res.Error.Message, tc.want, tc.query)
		assert.NoError(t, m.mock.ExpectationsWereMet(), "no records query runs: %s", tc.query)
	}

	// Parameters that aren't options (cache busters, tracking tags) are ignored
	m := newMockAPI(t, 600)
	m.expectSchema()
	m.mock.ExpectQuery(q(`SELECT row_to_json(t)::text, json_build_array(t."id")::text FROM`)).WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
	m.expectDefaultKey()
	w, _ := m.do("POST", ordersURL+"/records/query?_=1699999999&utm_source=x", map[string]interface{}{})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestAPIListRecordsBadQueries(t *testing.T) {
	cases := map[string]string{
		"limit too large":        "limit=201",
		"unknown select field":   "select=Nope",
		"ambiguous select name":  "select=Dup",
		"unknown operator":       "filter[Price][like]=1",
		"not a number":           "filter[Price][gt]=abc",
		"json can't be filtered": "filter[Extra]=1",
		"bad link id":            "filter[Customer][contains]=12",
		"unsortable field":       "sort=Tags",
		"malformed filter key":   "filter[Price=1",
		"bad keys value":         "keys=title",
		"garbage cursor":         "cursor=abc",
	}
	for name, query := range cases {
		t.Run(name, func(t *testing.T) {
			m := newMockAPI(t, 600)
			m.expectSchema()
			if strings.Contains(query, "Customer") {
				// The linked table and its primary key: the value is read against it
				m.expectLinkTarget()
			}
			if strings.Contains(query, "cursor") {
				m.expectDefaultKey() // the sort, which the cursor is read against, ends with the primary key
			}
			w, res := m.do("GET", ordersURL+"/records?"+query, nil)
			require.NotNil(t, res.Error, w.Body.String())
			if name == "ambiguous select name" {
				assert.Equal(t, http.StatusConflict, w.Code)
				assert.Equal(t, "ambiguous_name", res.Error.Code)
				assert.Len(t, res.Error.Details, 2)
				return
			}
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "bad_request", res.Error.Code)
		})
	}
}

func TestAPICreateValidatesBeforeWriting(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	w, res := m.do("POST", ordersURL+"/records", map[string]interface{}{"fields": map[string]interface{}{
		"Status": "Maybe", "Tags": []string{"green"}, "At": "yesterday", "Took": -5, "Files": "a.png", "Nope": 1, "Dup": "x",
	}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Equal(t, "validation_failed", res.Error.Code)
	issues := map[string]string{}
	for _, d := range res.Error.Details {
		issues[d.Field] = d.Issue
		assert.Nil(t, d.Index, "single-record errors have no index")
	}
	assert.Contains(t, issues["Status"], "not one of the field's options")
	assert.Contains(t, issues["Tags"], "not one of the field's options")
	assert.Contains(t, issues["At"], "date and time")
	assert.Contains(t, issues["Took"], "minutes")
	assert.Contains(t, issues["Files"], "must be a list of uploaded files")
	assert.Equal(t, "unknown field", issues["Nope"])
	assert.Contains(t, issues["Dup"], "use the field ID")
	assert.Empty(t, m.writer.created, "nothing is written")
}

func TestAPICreateManyConvertsValues(t *testing.T) {
	m := newMockAPI(t, 600)
	m.access.people = map[string]platform.Person{
		"u1": {ID: "u1", Type: platform.PersonSereniBase, Name: "Asha"},
		"u2": {ID: "u2", Type: platform.PersonSereniBase, Name: "Ben"},
	}
	m.expectSchema()
	m.expectDefaultKey()
	m.expectLinkTarget()
	w, res := m.do("POST", ordersURL+"/records", map[string]interface{}{"records": []interface{}{
		map[string]interface{}{"fields": map[string]interface{}{
			"Title": "A", "Price": 10.25, "Tags": []string{"red", "blue"}, "Took": 45, "Extra": []int{1, 2},
			"At": "2026-11-03T10:15:00+05:30", "fld_aaaaaaaa00000000000000000000000d": "by id",
			"Owners": []string{"u1", "u2"}}},
	}})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Len(t, m.writer.created, 1)
	values := m.writer.created[0][0]
	assert.Equal(t, "A", values["title_x"])
	assert.Equal(t, "10.25", values["price_x"], "decimals keep their exact digits")
	assert.Equal(t, "45", values["took_x"], "duration is stored as text minutes")
	assert.Equal(t, "[1,2]", values["extra_x"], "json is stored as text")
	assert.Equal(t, "2026-11-03 04:45:00 +0000 UTC", values["at_x"].(interface{ String() string }).String())
	assert.Equal(t, "by id", values["dup_1"])
	assert.Equal(t, "u1,u2", values["owners_x"], "user IDs are stored joined with commas")

	var recs []apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &recs))
	assert.Equal(t, "rec_7", recs[0].ID)
}

func TestAPIBulkRules(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()

	// The detail carries the record's index
	w, res := m.do("POST", ordersURL+"/records", map[string]interface{}{"records": []interface{}{
		map[string]interface{}{"fields": map[string]interface{}{}},
		map[string]interface{}{"fields": map[string]interface{}{"Customer": "rec_1"}},
	}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	require.NotNil(t, res.Error.Details[0].Index)
	assert.Equal(t, 1, *res.Error.Details[0].Index)

	// Over 100 records
	many := make([]interface{}, 101)
	for i := range many {
		many[i] = map[string]interface{}{"fields": map[string]interface{}{}}
	}
	w, res = m.do("POST", ordersURL+"/records", map[string]interface{}{"records": many})
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Equal(t, "payload_too_large", res.Error.Code)

	// Typos in the body are rejected, not ignored
	w, res = m.do("POST", ordersURL+"/records", map[string]interface{}{"field": map[string]interface{}{}})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "bad_request", res.Error.Code)

	// The same ID twice in a bulk delete
	m.expectDefaultKey()
	w, res = m.do("POST", ordersURL+"/records/delete", map[string]interface{}{"ids": []string{"rec_1", "rec_1"}})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, res.Error.Message, "are the same record")

	// Not JSON
	w, res = m.do("PATCH", ordersURL+"/records", "not an object")
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "bad_request", res.Error.Code)
}

func TestAPIWriteErrorsKeepTheAppMessage(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	m.writer.err = &app_errors.RecordWriteError{Index: 0, Err: app_errors.WithMessage(app_errors.UniqueKeyViolation, "Duplicate value not allowed. Two records can't have the same Code.")}
	w, res := m.do("POST", ordersURL+"/records", map[string]interface{}{"fields": map[string]interface{}{"Title": "A"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Equal(t, "Duplicate value not allowed. Two records can't have the same Code.", res.Error.Details[0].Issue)

	m.writer.err = &app_errors.RecordWriteError{Index: 0, Err: app_errors.DatabaseError}
	w, res = m.do("POST", ordersURL+"/records", map[string]interface{}{"fields": map[string]interface{}{"Title": "A"}})
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal_error", res.Error.Code)
	assert.NotContains(t, w.Body.String(), "database", "database errors are not shown")
}

// A column that no longer exists is schema_changed (409, try again) when the base's schema_version moved
// on during the request, and internal_error (500) when it didn't: then the SQL is wrong, a bug to fix
func TestAPIMissingColumnIsSchemaChangedOnlyAfterAChange(t *testing.T) {
	cases := []struct {
		versionAfter int
		status       int
		code         string
	}{
		{versionAfter: 2, status: http.StatusConflict, code: "schema_changed"},
		{versionAfter: 1, status: http.StatusInternalServerError, code: "internal_error"},
	}
	for _, tc := range cases {
		m := newMockAPI(t, 600)
		m.noBase = true
		m.expectBase() // the request starts at schema version 1
		m.expectSchema()
		m.expectDefaultKey() // the list's sort ends with the primary key
		m.mock.ExpectQuery(q(`SELECT row_to_json(t)::text`)).
			WillReturnError(&pq.Error{Code: "42703", Message: `column "price_x" does not exist`})
		// The check: the base read again
		m.mock.ExpectQuery(q(`FROM "public".base_api a JOIN "public".bases b ON b.id = a.base_id`)).WithArgs(mockBS).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "schema_version", "settings", "owner"}).AddRow(mockBaseID, mockWSID, tc.versionAfter, "{}", ""))

		w, res := m.do("GET", ordersURL+"/records", nil)
		assert.Equal(t, tc.status, w.Code, tc.code)
		require.NotNil(t, res.Error)
		assert.Equal(t, tc.code, res.Error.Code)
		assert.NotContains(t, w.Body.String(), "price_x", "database messages are not shown")
		require.NoError(t, m.mock.ExpectationsWereMet())
	}
}

func TestAPIRateLimitPerBase(t *testing.T) {
	m := newMockAPI(t, 2)
	m.mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}))

	for i := 0; i < 2; i++ {
		w, _ := m.do("GET", "/api/v1/"+mockBS+"/tables", nil)
		require.Equal(t, http.StatusOK, w.Code)
	}
	w, res := m.do("GET", "/api/v1/"+mockBS+"/tables", nil)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, "rate_limited", res.Error.Code)
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
}

func TestAPISchemaEndpoints(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	w, res := m.do("GET", ordersURL, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := string(res.Data)
	assert.Contains(t, body, `"id":"tbl_33333333333333333333333333333333"`)
	assert.Contains(t, body, `"base_id":"bse_22222222222222222222222222222222"`)
	assert.Contains(t, body, `{"id":"fld_aaaaaaaa000000000000000000000005","name":"Status","type":"single_select","read_only":false,"options":["Open","Done"]}`)
	assert.Contains(t, body, `"name":"Customer","type":"links","read_only":false,"linked_table_id":"tbl_44444444444444444444444444444444","multiple":true`)
	assert.Contains(t, body, `"name":"Files","type":"attachment","read_only":false`)
	assert.NotContains(t, body, `"name":"Created Time"`)

	// By ID, and an ID that doesn't exist
	w, _ = m.do("GET", "/api/v1/"+mockBS+"/tables/tbl_33333333333333333333333333333333", nil)
	assert.Equal(t, http.StatusOK, w.Code)
	w, res = m.do("GET", "/api/v1/"+mockBS+"/tables/tbl_99999999999999999999999999999999", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "not_found", res.Error.Code)
}

func TestAPIColumnsEndpoint(t *testing.T) {
	m := newMockAPI(t, 600)
	m.mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).WithArgs(mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}).AddRow(mockTableID, mockBaseID, "Orders", mockAlias))
	cols := sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "description", "meta", "system", "virtual", "order_index"}).
		AddRow("aaaaaaaa-0000-0000-0000-000000000001", "Id", "id", "number", "integer", "", "{}", true, false, 0).
		AddRow("aaaaaaaa-0000-0000-0000-000000000003", "SKU", "sku_x", "text", "varchar", "Stock code", `{"max":20}`, false, false, 1).
		AddRow("aaaaaaaa-0000-0000-0000-000000000004", "Region", "region_x", "select", "", "", `{"options":["EU"]}`, false, false, 2).
		AddRow("aaaaaaaa-0000-0000-0000-000000000005", "Note", "note_x", "text", "", "", "{}", false, false, 3).
		AddRow("aaaaaaaa-0000-0000-0000-000000000006", "Total", "total_x", "formula", "", "", "{}", false, true, 4).
		AddRow("aaaaaaaa-0000-0000-0000-000000000007", "Email", "", "lookup", "", "", "{}", false, true, 5)
	m.mock.ExpectQuery(q(`COALESCE(virtual, false)`)).WithArgs(mockTableID).WillReturnRows(cols)
	m.mock.ExpectQuery(q(`FROM pg_attribute a`)).WithArgs(`"public"."` + mockAlias + `"`).
		WillReturnRows(sqlmock.NewRows([]string{"attname", "type", "notnull", "default", "identity"}).
			AddRow("id", "integer", true, "nextval('orders_id_seq'::regclass)", false).
			AddRow("sku_x", "character varying(255)", true, "", false).
			AddRow("region_x", "text", true, "", false).
			AddRow("note_x", "text", false, "", false).
			AddRow("total_x", "text", false, "", false))
	m.mock.ExpectQuery(q(`FROM pg_constraint c`)).WithArgs(`"public"."` + mockAlias + `"`).
		WillReturnRows(sqlmock.NewRows([]string{"conname", "contype", "def", "cols"}).
			AddRow("orders_pkey", "p", "PRIMARY KEY (sku_x, region_x)", "{sku_x,region_x}").
			AddRow("uq_orders_1", "u", "UNIQUE (note_x)", "{note_x}").
			AddRow("uq_orders_id", "u", "UNIQUE (id)", "{id}"))
	m.mock.ExpectQuery(q(`FROM "public".table_constraints WHERE model_id = $1`)).WithArgs(mockTableID).
		WillReturnRows(sqlmock.NewRows([]string{"constraint_name", "title"}).AddRow("uq_orders_1", "One per note"))

	w, res := m.do("GET", ordersURL+"/columns", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out struct {
		TableID    string `json:"table_id"`
		PrimaryKey []struct {
			ID, Name, ColumnName string
		} `json:"primary_key"`
		Constraints []struct {
			Name, Type, Title, Definition string
		} `json:"constraints"`
		Columns []map[string]interface{} `json:"columns"`
	}
	require.NoError(t, json.Unmarshal(res.Data, &out))
	assert.Equal(t, "tbl_33333333333333333333333333333333", out.TableID)
	require.Len(t, out.PrimaryKey, 2)
	assert.Equal(t, "SKU", out.PrimaryKey[0].Name)
	assert.Equal(t, "Region", out.PrimaryKey[1].Name)
	require.Len(t, out.Constraints, 3)
	assert.Equal(t, "primary_key", out.Constraints[0].Type)
	assert.Equal(t, "One per note", out.Constraints[1].Title)
	assert.Empty(t, out.Constraints[0].Title, "constraints not made in the app have no title")

	byName := map[string]map[string]interface{}{}
	for _, c := range out.Columns {
		byName[c["name"].(string)] = c
	}
	require.Len(t, out.Columns, 6, "system columns, formulas and lookups are all listed")

	id := byName["Id"]
	assert.Equal(t, true, id["system"])
	assert.Equal(t, false, id["primary_key"])
	assert.Equal(t, true, id["unique"])
	assert.Equal(t, false, id["record_field"])
	assert.Equal(t, "nextval('orders_id_seq'::regclass)", id["db_default"])

	sku := byName["SKU"]
	assert.Equal(t, "fld_aaaaaaaa000000000000000000000003", sku["id"])
	assert.Equal(t, "text", sku["type"])
	assert.Equal(t, "character varying(255)", sku["db_type"])
	assert.Equal(t, false, sku["db_nullable"])
	assert.Equal(t, true, sku["primary_key"])
	assert.Equal(t, float64(1), sku["primary_key_position"])
	assert.Equal(t, false, sku["unique"], "part of a two-column key is not unique alone")
	assert.Equal(t, []interface{}{"orders_pkey"}, sku["constraints"])
	assert.Equal(t, "Stock code", sku["description"])
	assert.Equal(t, map[string]interface{}{"max": float64(20)}, sku["meta"])
	assert.Equal(t, float64(2), byName["Region"]["primary_key_position"])
	assert.Equal(t, "single_select", byName["Region"]["type"])

	note := byName["Note"]
	assert.Equal(t, true, note["unique"])
	assert.Equal(t, true, note["db_nullable"])
	assert.Nil(t, note["db_default"])
	assert.Nil(t, note["primary_key_position"])

	total := byName["Total"]
	assert.Equal(t, "formula", total["type"])
	assert.Equal(t, true, total["read_only"])
	assert.Equal(t, false, total["record_field"])

	email := byName["Email"]
	assert.Equal(t, "lookup", email["type"])
	assert.Nil(t, email["db_type"], "lookups have no physical column")
	assert.Equal(t, []interface{}{}, email["constraints"])
	require.NoError(t, m.mock.ExpectationsWereMet())

	// Unknown table
	m2 := newMockAPI(t, 600)
	m2.mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).WithArgs(mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}))
	w, res = m2.do("GET", "/api/v1/"+mockBS+"/tables/Nope/columns", nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "not_found", res.Error.Code)
}

// lookupColumn is an extra column for expectSchema: a lookup through Customer of a Customers field
func lookupColumn(id, title, targetColumnID string) [3]string {
	return [3]string{id, title, `{"link_column_id":"aaaaaaaa-0000-0000-0000-00000000000c","lookup_column_id":"` + targetColumnID + `"}`}
}

func TestAPILinkObjectsCarryLookups(t *testing.T) {
	const (
		targetName  = "bbbbbbbb-0000-0000-0000-000000000002"
		targetEmail = "bbbbbbbb-0000-0000-0000-000000000003"
	)
	m := newMockAPI(t, 600)
	m.expectSchema(
		lookupColumn("aaaaaaaa-0000-0000-0000-000000000010", "Customer name", targetName),
		lookupColumn("aaaaaaaa-0000-0000-0000-000000000011", "Customer email", targetEmail),
		lookupColumn("aaaaaaaa-0000-0000-0000-000000000012", "Name again", targetName),
	)
	listRows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"row", "keys"}).
			AddRow(`{"id":5,"customer_x":[{"id":12},{"id":13}]}`, `[5]`).
			AddRow(`{"id":6,"customer_x":null}`, `[6]`)
	}
	values := func(id12, id13 interface{}) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"k", "v"}).AddRow(`{"id": 12}`, id12).AddRow(`{"id": 13}`, id13)
	}
	m.mock.ExpectQuery(q(`FROM "public"."` + mockAlias + `" AS t ORDER BY t."id" ASC NULLS LAST`)).WillReturnRows(listRows())
	m.expectDefaultKey()
	m.expectLinkTarget()
	m.expectDefaultKey()
	m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTargetID).WillReturnRows(
		sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"}).
			AddRow("bbbbbbbb-0000-0000-0000-000000000001", "Id", "id", "number", "", "{}", true, 0).
			AddRow(targetName, "Name", "name_x", "text", "", "{}", false, 1).
			AddRow(targetEmail, "Email", "email_x", "email", "", "{}", false, 2))
	m.mock.ExpectQuery(q(`SELECT jsonb_build_object('id', "x"."id")::text, (to_jsonb(x) -> $1)::text FROM "public"."customers_x"`)).
		WithArgs("name_x", sqlmock.AnyArg()).WillReturnRows(values(`"Asha"`, `"Ravi"`))
	m.mock.ExpectQuery(q(`SELECT jsonb_build_object('id', "x"."id")::text, (to_jsonb(x) -> $1)::text FROM "public"."customers_x"`)).
		WithArgs("email_x", sqlmock.AnyArg()).WillReturnRows(values(`"asha@example.com"`, nil))

	w, res := m.do("GET", ordersURL+"/records?select=Title,Customer", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, m.mock.ExpectationsWereMet())
	var recs []apiRecord
	require.NoError(t, json.Unmarshal(res.Data, &recs))
	require.Len(t, recs, 2)
	assert.Equal(t, []interface{}{
		map[string]interface{}{"id": "rec_12", "Name": "Asha", "Email": "asha@example.com"},
		map[string]interface{}{"id": "rec_13", "Name": "Ravi", "Email": nil},
	}, recs[0].Fields["Customer"], "a selected link carries all its lookups, each looked-up field once")
	assert.Equal(t, []interface{}{}, recs[1].Fields["Customer"])
	assert.NotContains(t, recs[0].Fields, "Customer name", "lookups are not keys of their own")
	assert.Contains(t, string(res.Data), `{"id":"rec_12","Name":"Asha","Email":"asha@example.com"}`, "id first, then the lookups in order")

	// A selected lookup brings its link with only that lookup, keyed by ID with keys=id
	m.mock.ExpectQuery(q(`FROM "public"."` + mockAlias + `" AS t ORDER BY t."id" ASC NULLS LAST`)).WillReturnRows(listRows())
	m.expectDefaultKey() // the table's key and the linked table's key
	m.expectDefaultKey()
	m.mock.ExpectQuery(q(`SELECT jsonb_build_object('id', "x"."id")::text, (to_jsonb(x) -> $1)::text FROM "public"."customers_x"`)).
		WithArgs("email_x", sqlmock.AnyArg()).WillReturnRows(values(`"asha@example.com"`, nil))
	w, res = m.do("GET", ordersURL+"/records?select=Customer%20email&keys=id", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, m.mock.ExpectationsWereMet())
	recs = nil
	require.NoError(t, json.Unmarshal(res.Data, &recs))
	assert.Equal(t, map[string]interface{}{
		"fld_aaaaaaaa00000000000000000000000c": []interface{}{
			map[string]interface{}{"id": "rec_12", "fld_bbbbbbbb000000000000000000000003": "asha@example.com"},
			map[string]interface{}{"id": "rec_13", "fld_bbbbbbbb000000000000000000000003": nil},
		},
	}, recs[0].Fields)

	// The table lists the lookups under the link field, not as fields
	w, res = m.do("GET", ordersURL, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := string(res.Data)
	assert.Contains(t, body, `"lookups":[{"key":"Name","id":"fld_bbbbbbbb000000000000000000000002","name":"Name","type":"text"},`+
		`{"key":"Email","id":"fld_bbbbbbbb000000000000000000000003","name":"Email","type":"email"}]`)
	assert.NotContains(t, body, `"name":"Customer name"`)

	// Lookups stay read-only, and link values may be objects with an id
	w, res = m.do("POST", ordersURL+"/records", map[string]interface{}{"fields": map[string]interface{}{
		"Customer name": "x", "Customer": []interface{}{map[string]interface{}{"name": "no id"}}}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	issues := map[string]string{}
	for _, d := range res.Error.Details {
		issues[d.Field] = d.Issue
	}
	assert.Equal(t, "is read-only", issues["Customer name"])
	assert.Equal(t, "must be an array of the linked records' IDs, or of objects with an id", issues["Customer"])
}

// An empty body, an empty where or a bare filter= lists every record, as no filter does
func TestAPIEmptyFiltersListEverything(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema()
	unfiltered := func() {
		// No WHERE between the table and the order
		m.mock.ExpectQuery(q(`FROM "public"."` + mockAlias + `" AS t ORDER BY t."id" ASC NULLS LAST`)).
			WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
		m.expectDefaultKey()
	}
	for _, body := range []interface{}{nil, map[string]interface{}{}, map[string]interface{}{"where": map[string]interface{}{}},
		map[string]interface{}{"where": nil}, map[string]interface{}{"where": map[string]interface{}{"match": "all", "conditions": []interface{}{}}}} {
		unfiltered()
		w, _ := m.do("POST", ordersURL+"/records/query", body)
		assert.Equal(t, http.StatusOK, w.Code, "%v: %s", body, w.Body.String())
	}
	for _, query := range []string{"where=", "where=%7B%7D", "filter=", "filter=%7B%7D"} {
		unfiltered()
		w, _ := m.do("GET", ordersURL+"/records?"+query, nil)
		assert.Equal(t, http.StatusOK, w.Code, "%s: %s", query, w.Body.String())
	}
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

// A link to a table of another base is not resolved: the target is looked up within the request's base only,
// so the field is listed without lookups instead of failing the request
func TestAPILinkToTableInAnotherBaseIsNotResolved(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema(lookupColumn("aaaaaaaa-0000-0000-0000-000000000020", "Customer email", "bbbbbbbb-0000-0000-0000-000000000001"))
	// The base-scoped lookup finds nothing for a table that belongs to another base
	m.mock.ExpectQuery(q(`FROM "public".models WHERE id = $1 AND base_id = $2`)).WithArgs(mockTargetID, mockBaseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}))

	w, res := m.do("GET", ordersURL, nil)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, string(res.Data), `"name":"Customer","type":"links"`)
	assert.Contains(t, string(res.Data), `"lookups":[]`)
	require.NoError(t, m.mock.ExpectationsWereMet())
}
