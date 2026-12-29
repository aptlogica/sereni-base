package platform_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The audit log and the limits of a base, in a real database
func TestAuditAndLimitsAgainstPostgres(t *testing.T) {
	host := os.Getenv("PLATFORM_TEST_PG_HOST")
	if host == "" {
		t.Skip("PLATFORM_TEST_PG_HOST not set")
	}
	port, _ := strconv.Atoi(os.Getenv("PLATFORM_TEST_PG_PORT"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: host, Driver: "postgres", Port: port, Username: os.Getenv("PLATFORM_TEST_PG_USER"),
		Password: os.Getenv("PLATFORM_TEST_PG_PASSWORD"), DatabaseName: os.Getenv("PLATFORM_TEST_PG_DB"),
		SSLMode: "disable", MaxOpenConns: 5, MaxIdleConns: 2,
	}})
	require.NoError(t, err)
	ctx, s := context.Background(), "audit_e2e_"+uuid.NewString()[:8]
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.DB.Exec(query, args...)
		require.NoError(t, err, query)
	}
	exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, s))
	t.Cleanup(func() { _, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA "%s" CASCADE`, s)) })
	userID, wsID, baseID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(fmt.Sprintf(`CREATE TABLE "%s".users (id uuid PRIMARY KEY)`, s))
	exec(fmt.Sprintf(`INSERT INTO "%s".users VALUES ($1)`, s), userID)
	require.NoError(t, db.TableService.CreateTable(tenant.GlobalAuditLog{}.TableSchema(s)))

	log := audit.New(db.DB, s)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.RequestID())
	api := r.Group("/api/v1", log.Middleware(), func(c *gin.Context) {
		if c.GetHeader("X-Api-Key") == "" {
			c.Set("user_id", userID)
			return
		}
		c.Set(audit.KeyID, "key-1")
		c.Set(audit.BaseID, baseID)
	})
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	api.POST("/base/:id/api-keys/:keyId/revoke", ok)
	api.POST("/:bs/tables", ok)
	call := func(path, key string) {
		req := httptest.NewRequest("POST", "/api/v1"+path, strings.NewReader(`{"name":"Orders"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", key)
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	keyID := uuid.NewString()
	call("/base/"+baseID+"/api-keys/"+keyID+"/revoke", "")
	call("/bs_abcdefghij/tables", "sk")
	read := func(event string) (user, resource, data string) {
		t.Helper()
		require.NoError(t, db.DB.QueryRow(fmt.Sprintf(
			`SELECT COALESCE(user_id::text, ''), COALESCE(resource_id::text, ''), event_data FROM "%s".global_audit_logs WHERE event_type = $1
			 AND created_time BETWEEN (now() AT TIME ZONE 'UTC') - interval '1 minute' AND (now() AT TIME ZONE 'UTC') + interval '1 minute'`, s), event).
			Scan(&user, &resource, &data))
		return
	}
	user, resource, _ := read("api_key.revoked")
	assert.Equal(t, [2]string{userID, keyID}, [2]string{user, resource})
	user, _, data := read("table.created")
	assert.Empty(t, user, "made with a secret key, not by a user")
	assert.Contains(t, data, `"api_key_id":"key-1"`)
	assert.Contains(t, data, baseID)

	// Older than 90 days: deleted
	exec(fmt.Sprintf(`UPDATE "%s".global_audit_logs SET created_time = now() - interval '91 days' WHERE event_type = 'table.created'`, s))
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	log.StartCleanup(stop)
	assert.Eventually(t, func() bool {
		var n int
		return db.DB.QueryRow(fmt.Sprintf(`SELECT count(*) FROM "%s".global_audit_logs`, s)).Scan(&n) == nil && n == 1
	}, 5*time.Second, 50*time.Millisecond)

	// A full table and a full base take nothing more
	for _, schema := range []error{
		db.TableService.CreateTable(tenant.Workspace{}.TableSchema(s)), db.TableService.CreateTable(tenant.Base{}.TableSchema(s)),
		db.TableService.CreateTable(tenant.Model{}.TableSchema(s)), db.TableService.CreateTable(tenant.Column{}.TableSchema(s)),
		db.TableService.CreateTable(tenant.View{}.TableSchema(s)),
	} {
		require.NoError(t, schema)
	}
	exec(fmt.Sprintf(`INSERT INTO "%s".workspaces (id, title, slug) VALUES ($1, 'W', 'w')`, s), wsID)
	exec(fmt.Sprintf(`INSERT INTO "%s".bases (id, workspace_id, title) VALUES ($1, $2, 'B')`, s), baseID, wsID)
	tables := services.NewTableManagementService("postgres", db, services.NewModelService(db), services.NewColumnService(db),
		services.NewViewService(db), services.NewRelationshipService(db), nil)
	first, err := tables.CreateTableWithDefaults(ctx, dto.CreateTableRequest{BaseID: baseID, WorkspaceID: wsID, Title: "First"}, s)
	require.NoError(t, err)
	exec(fmt.Sprintf(`INSERT INTO "%[1]s".columns SELECT (jsonb_populate_record(c, jsonb_build_object('id', gen_random_uuid(), 'title', 'c' || n, 'column_name', 'c' || n))).*
		FROM (SELECT * FROM "%[1]s".columns WHERE model_id = $1 AND NOT COALESCE(system, false) LIMIT 1) c, generate_series(1, 199) n`, s), first.Model.ID.String())
	_, err = tables.AddColumn(ctx, s, dto.AddColumnRequest{ModelID: first.Model.ID, BaseID: uuid.MustParse(baseID), Title: "One more", UIDT: "text"})
	assert.ErrorContains(t, err, "at most 200")
	exec(fmt.Sprintf(`INSERT INTO "%[1]s".models SELECT (jsonb_populate_record(m, jsonb_build_object('id', gen_random_uuid(), 'title', 't' || n, 'alias', 't' || n))).*
		FROM (SELECT * FROM "%[1]s".models WHERE id = $1) m, generate_series(1, 199) n`, s), first.Model.ID.String())
	_, err = tables.CreateTableWithDefaults(ctx, dto.CreateTableRequest{BaseID: baseID, WorkspaceID: wsID, Title: "One more"}, s)
	assert.ErrorContains(t, err, "at most 200")
}
