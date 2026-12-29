package audit_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeDB struct{ rows [][]any }

func (f *fakeDB) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	f.rows = append(f.rows, args)
	return nil, nil
}

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := &fakeDB{}
	const user, base = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	status, seen := http.StatusOK, ""
	r := gin.New()
	api := r.Group("/api/v1", audit.New(db, "master").Middleware(), func(c *gin.Context) { c.Set("user_id", user) })
	handle := func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		seen = string(b)
		c.Status(status)
	}
	api.PATCH("/base/:id/app-auth/settings", handle)
	api.POST("/row/create", handle)
	call := func(method, path, body string) {
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(httptest.NewRecorder(), req)
	}

	body := `{"redirect_urls":["https://a.example"],"smtp_password":"hunter2","nested":[{"api_token":"abc"}],"text":"` + strings.Repeat("x", 900) + `"}`
	call("PATCH", "/base/"+base+"/app-auth/settings", body)
	assert.Equal(t, body, seen, "the handler still gets the whole body")
	require.Len(t, db.rows, 1)
	row := db.rows[0]
	assert.Equal(t, []any{user, "login_settings.changed", "settings", "base", base}, row[1:6])
	data := row[9].(string)
	assert.Contains(t, data, "https://a.example")
	assert.NotContains(t, data, "hunter2")
	assert.NotContains(t, data, "abc")
	assert.Less(t, len(data), 800, "long texts are shortened")
	assert.True(t, json.Valid([]byte(data)))

	call("POST", "/row/create", `{}`)
	assert.Len(t, db.rows, 1, "records are not audited")
	status = http.StatusBadRequest
	call("PATCH", "/base/"+base+"/app-auth/settings", `{}`)
	assert.Len(t, db.rows, 1, "a refused change changed nothing")

	big := `{"a":"` + strings.Repeat("y", 100<<10) + `"}`
	status = http.StatusOK
	call("PATCH", "/base/"+base+"/app-auth/settings", big)
	assert.Equal(t, big, seen)
	assert.NotContains(t, db.rows[1][9].(string), "request")
}
