package platform_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Own rows: a rule for own rows lets the user's requests through, narrowed to the rows they own

const ownUser = "user-1"

var ownRecords = "/tables/" + mockAlias + "/records"

// ownAPI is the API with an app user (Bearer jwt) whose rules give own rows for the given calls
func ownAPI(t *testing.T, own ...string) (*mockAPI, *fakeAccess) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	access := &fakeAccess{own: map[string]string{}}
	for _, call := range own {
		access.own["jwt "+call] = ownUser
	}
	writer := &fakeWriter{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	platform.NewAPI(db, "public", writer, 600).WithAccess(access).Register(r.Group("/api/v1"))
	m := &mockAPI{r: r, mock: mock, writer: writer}
	m.expectSchema()
	return m, access
}

// expectOwnerColumn expects the check that the table has the owner column: it has
func (m *mockAPI) expectOwnerColumn() {
	m.expectDefaultKey() // the request reads the table's primary key
	m.mock.ExpectQuery(q(`FROM information_schema.columns`)).WithArgs("public", mockAlias, platform.OwnerColumn).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
}

func (m *mockAPI) sendAsUser(method, path, body string) (int, string) {
	m.expectBase()
	req := httptest.NewRequest(method, "/api/v1/"+mockBS+path, strings.NewReader(body))
	req.Header.Set("X-Api-Key", publicKey)
	req.Header.Set("Authorization", "Bearer jwt")
	w := httptest.NewRecorder()
	m.r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestOwnRowsListAndQueryKeepTheUsersRows(t *testing.T) {
	for _, call := range []struct{ method, path, body, rule string }{
		{"GET", "/tables/Orders/records?limit=1", "", "GET " + ownRecords},
		{"POST", "/tables/Orders/records/query", `{"limit":1}`, "POST " + ownRecords + "/query"},
		{"QUERY", "/tables/Orders/records/query", `{"limit":1}`, "POST " + ownRecords + "/query"},
	} {
		t.Run(call.method+" "+call.path, func(t *testing.T) {
			m, _ := ownAPI(t, call.rule)
			m.expectOwnerColumn()
			m.mock.ExpectQuery(q(`FROM "public"."`+mockAlias+`" AS t WHERE ("created_by_app_user" = $1) ORDER BY`)).
				WithArgs(ownUser, 2).WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
			code, body := m.sendAsUser(call.method, call.path, call.body)
			assert.Equal(t, http.StatusOK, code, body)
			assert.NoError(t, m.mock.ExpectationsWereMet())
		})
	}
}

func TestOwnRowsUserFiltersAreAddedToTheOwnerFilter(t *testing.T) {
	m, _ := ownAPI(t, "GET "+ownRecords)
	m.expectOwnerColumn()
	m.mock.ExpectQuery(q(`WHERE ("status_x" = $1) AND ("created_by_app_user" = $2) ORDER BY`)).
		WithArgs("Open", ownUser, 2).WillReturnRows(sqlmock.NewRows([]string{"row", "keys"}))
	code, body := m.sendAsUser("GET", "/tables/Orders/records?limit=1&filter[Status]=Open", "")
	assert.Equal(t, http.StatusOK, code, body)
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestOwnRowsAggregateKeepsTheUsersRows(t *testing.T) {
	m, _ := ownAPI(t, "POST "+ownRecords+"/aggregate")
	m.expectOwnerColumn()
	m.mock.ExpectQuery(q(`"created_by_app_user" = $1`)).WithArgs(ownUser).WillReturnError(errors.New("stop here"))
	_, _ = m.sendAsUser("POST", "/tables/Orders/records/aggregate", `{"metrics":[{"op":"count"}]}`)
	assert.NoError(t, m.mock.ExpectationsWereMet(), "the aggregate is narrowed to the user's rows")
}

func TestOwnRowsGetOfSomeoneElsesRowIsNotFound(t *testing.T) {
	m, _ := ownAPI(t, "GET "+ownRecords+"/record")
	m.expectOwnerColumn()
	m.mock.ExpectQuery(q(`AS t WHERE ("t"."id" = $1) AND t."created_by_app_user" = $2`)).WithArgs(sqlmock.AnyArg(), ownUser).
		WillReturnRows(sqlmock.NewRows([]string{"row"}))
	code, body := m.sendAsUser("GET", "/tables/Orders/records/rec_9", "")
	assert.Equal(t, http.StatusNotFound, code, body)
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestOwnRowsCreateMakesTheUserTheOwner(t *testing.T) {
	m, _ := ownAPI(t, "POST "+ownRecords)
	m.expectOwnerColumn()
	_, _ = m.sendAsUser("POST", "/tables/Orders/records", `{"fields":{"Title":"Mine"}}`)
	require.Len(t, m.writer.created, 1)
	assert.Equal(t, ownUser, m.writer.created[0][0][platform.OwnerColumn])
	assert.Equal(t, "Mine", m.writer.created[0][0]["title_x"])
}

func TestOwnRowsDeleteOfSomeoneElsesRowIsNotFound(t *testing.T) {
	m, _ := ownAPI(t, "DELETE "+ownRecords+"/record")
	m.expectOwnerColumn()
	m.mock.ExpectQuery(q(`AND t."created_by_app_user" = $2`)).WithArgs(sqlmock.AnyArg(), ownUser).
		WillReturnRows(sqlmock.NewRows([]string{"row"}))
	code, body := m.sendAsUser("DELETE", "/tables/Orders/records/rec_9", "")
	assert.Equal(t, http.StatusNotFound, code, body)
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestOwnRowsUpdateOfSomeoneElsesRowIsNotFound(t *testing.T) {
	m, _ := ownAPI(t, "PATCH "+ownRecords+"/record")
	m.expectOwnerColumn()
	m.mock.ExpectQuery(q(`AND t."created_by_app_user" = $2`)).WithArgs(sqlmock.AnyArg(), ownUser).
		WillReturnRows(sqlmock.NewRows([]string{"row"}))
	code, body := m.sendAsUser("PATCH", "/tables/Orders/records/rec_9", `{"fields":{"Title":"Theirs"}}`)
	assert.Equal(t, http.StatusNotFound, code, body)
	assert.NoError(t, m.mock.ExpectationsWereMet())
}

func TestOwnRowsOfALinkedTableCantBeReachedThroughTheLink(t *testing.T) {
	m, _ := ownAPI(t, "GET "+ownRecords, "GET /tables/customers_x/records")
	m.expectOwnerColumn()
	m.expectLinkTarget()
	m.expectDefaultKey()
	m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTargetID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"}).
			AddRow("bbbbbbbb-0000-0000-0000-000000000001", "Country", "country_x", "text", "", "{}", false, 0))
	code, body := m.sendAsUser("GET", "/tables/Orders/records?expand=Customer", "")
	assert.Equal(t, http.StatusForbidden, code, body)
	assert.Contains(t, body, "only own rows")
}
