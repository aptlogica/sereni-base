package platform_test

// Runs the workspace public API against a real Postgres, with the real table services, in a throwaway schema
// that is dropped afterwards. Skipped unless PLATFORM_TEST_PG_PASSWORD is set; PLATFORM_TEST_PG_HOST,
// PLATFORM_TEST_PG_PORT, PLATFORM_TEST_PG_USER and PLATFORM_TEST_PG_DB default to localhost, 5432, postgres
// and serenibase. The database must already have SereniBase's public functions (any database the app has
// started against does), or set PLATFORM_TEST_PG_SETUP=1 to install them first, as the app does when it
// starts (CI does this on its empty database).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	appConstant "github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const e2eSchema = "papi_e2e_tmp"

type apiEnvelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Index *int   `json:"index"`
			Field string `json:"field"`
			ID    string `json:"id"`
			Issue string `json:"issue"`
		} `json:"details"`
	} `json:"error"`
	Meta map[string]interface{} `json:"meta"`
}

type apiRecord struct {
	ID        string                 `json:"id"`
	Key       map[string]interface{} `json:"key"`
	Fields    map[string]interface{} `json:"fields"`
	CreatedAt string                 `json:"created_at"`
	UpdatedAt string                 `json:"updated_at"`
}

// quoteIdent quotes a Postgres identifier
func quoteIdent(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestPublicAPIAgainstPostgres(t *testing.T) {
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres")
	}
	port, _ := strconv.Atoi(env("PLATFORM_TEST_PG_PORT", "5432"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: env("PLATFORM_TEST_PG_HOST", "localhost"), Driver: "postgres", Port: port,
		Username: env("PLATFORM_TEST_PG_USER", "postgres"), Password: password,
		DatabaseName: env("PLATFORM_TEST_PG_DB", "serenibase"), SSLMode: "disable", MaxOpenConns: 4, MaxIdleConns: 2,
	}})
	require.NoError(t, err)
	if os.Getenv("PLATFORM_TEST_PG_SETUP") == "1" {
		// An empty database: create the public schema's tables and functions, as the app does when it starts
		scripts.CreateMasterSchema(db)
	}
	ctx := context.Background()
	s := e2eSchema

	exec := func(query string, args ...interface{}) {
		t.Helper()
		_, err := db.DB.Exec(query, args...)
		require.NoError(t, err, query)
	}
	_, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, s))
	exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, s))
	t.Cleanup(func() { _, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, s)) })

	// Metadata tables as CreateMasterSchema creates them, in the throwaway schema
	tables := []struct {
		name string
		err  error
	}{
		{"workspaces", db.TableService.CreateTable(tenant.Workspace{}.TableSchema(s))},
		{"bases", db.TableService.CreateTable(tenant.Base{}.TableSchema(s))},
		{"base_api", db.TableService.CreateTable(tenant.BaseAPI{}.TableSchema(s))},
		{"api_idempotency_keys", db.TableService.CreateTable(tenant.APIIdempotencyKey{}.TableSchema(s))},
		{"models", db.TableService.CreateTable(tenant.Model{}.TableSchema(s))},
		{"columns", db.TableService.CreateTable(tenant.Column{}.TableSchema(s))},
		{"views", db.TableService.CreateTable(tenant.View{}.TableSchema(s))},
		{"relations", db.TableService.CreateTable(tenant.Relation{}.TableSchema(s))},
		{"table_constraints", db.TableService.CreateTable(tenant.TableConstraint{}.TableSchema(s))},
	}
	for _, tb := range tables {
		require.NoError(t, tb.err, tb.name)
	}
	for _, stmt := range (tenant.BaseAPI{}).CheckConstraints(s) {
		exec(stmt)
	}
	for _, fn := range appConstant.DefinedFunctions {
		if fn.FunctionName == "base_api_bump_schema_version" {
			exec(fmt.Sprintf(`CREATE OR REPLACE FUNCTION "%s".%s(%s) %s`, s, fn.FunctionName, fn.FunctionParams, fn.FunctionSQL))
		}
	}
	require.NoError(t, scripts.InstallSchemaVersionTriggers(db, s))

	wsID, baseID := uuid.NewString(), uuid.NewString()
	exec(fmt.Sprintf(`INSERT INTO "%s".workspaces (id, title, slug) VALUES ($1, 'E2E', $2)`, s), wsID, "e2e-"+wsID[:8])
	exec(fmt.Sprintf(`INSERT INTO "%s".bases (id, workspace_id, title) VALUES ($1, $2, 'Main')`, s), baseID, wsID)

	// Tables and fields through the app's own services, so values are stored exactly as the app stores them
	modelSvc := services.NewModelService(db)
	columnSvc := services.NewColumnService(db)
	tableSvc := services.NewTableManagementService("postgres", db, modelSvc, columnSvc,
		services.NewViewService(db), services.NewRelationshipService(db), nil)

	createTable := func(title string) dto.TableResponse {
		t.Helper()
		out, err := tableSvc.CreateTableWithDefaults(ctx, dto.CreateTableRequest{BaseID: baseID, WorkspaceID: wsID, Title: title}, s)
		require.NoError(t, err, title)
		return out
	}
	addColumn := func(table dto.TableResponse, title, uidt string, meta map[string]interface{}) dto.ColumnResponse {
		t.Helper()
		col, err := tableSvc.AddColumn(ctx, s, dto.AddColumnRequest{
			ModelID: table.Model.ID, BaseID: uuid.MustParse(baseID), Title: title, UIDT: uidt, Meta: meta,
		})
		require.NoError(t, err, title)
		return col
	}

	customers := createTable("Customers")
	orders := createTable("Orders")
	addColumn(orders, "Price", "decimal", nil)
	qty := addColumn(orders, "Qty", "number", nil)
	addColumn(orders, "Status", "select", map[string]interface{}{"options": []interface{}{
		map[string]interface{}{"option": "Open", "color": "#0f0"}, map[string]interface{}{"option": "Done", "color": "#00f"}}})
	addColumn(orders, "Tags", "multiSelect", map[string]interface{}{"options": []interface{}{"red", "blue"}})
	addColumn(orders, "Due", "date", nil)
	addColumn(orders, "At", "datetime", nil)
	addColumn(orders, "Paid", "boolean", nil)
	addColumn(orders, "Extra", "json", nil)
	addColumn(orders, "Start", "time", nil)
	addColumn(orders, "Took", "duration", nil)
	link := addColumn(orders, "Customer", "links", map[string]interface{}{
		"relation": map[string]interface{}{"with": customers.Model.ID.String(), "type": "has-many"}})
	customerTitle := customers.Columns[0]
	for _, c := range customers.Columns {
		if (c.System == nil || !*c.System) && c.UIDT == "text" {
			customerTitle = c
		}
	}
	relationID, _ := link.Meta["relation_id"].(string)
	addColumn(orders, "Customer name", "lookup", map[string]interface{}{
		"relation_id": relationID, "lookup_column_id": customerTitle.ID.String(), "link_column_id": link.ID.String()})
	// Orders -> Customer -> Company, for expand two levels deep
	companies := createTable("Companies")
	companyLink := addColumn(customers, "Company", "links", map[string]interface{}{
		"relation": map[string]interface{}{"with": companies.Model.ID.String(), "type": "has-many"}})
	// A lookup through Company: shown on customers read directly, left out inside expanded customers (G4)
	companyTitle := companies.Columns[0]
	for _, c := range companies.Columns {
		if (c.System == nil || !*c.System) && c.UIDT == "text" {
			companyTitle = c
		}
	}
	companyRelation, _ := companyLink.Meta["relation_id"].(string)
	addColumn(customers, "Company name", "lookup", map[string]interface{}{
		"relation_id": companyRelation, "lookup_column_id": companyTitle.ID.String(), "link_column_id": companyLink.ID.String()})
	createTable("In/Out")
	// A formula field: the app calculates it in the browser, so the API leaves it out
	addColumn(orders, "Margin", "formula", map[string]interface{}{"formula": "{Price} * 2"})
	// A table that is deleted during the test, and a table linking to it, for expand of a deleted target
	// A table with known values, for aggregations
	sales := createTable("Sales")
	addColumn(sales, "Region", "select", map[string]interface{}{"options": []interface{}{"North", "South"}})
	addColumn(sales, "Amount", "decimal", nil)
	addColumn(sales, "Took", "duration", nil)
	addColumn(sales, "Done", "boolean", nil)
	addColumn(sales, "Day", "date", nil)
	addColumn(sales, "At", "datetime", nil)
	// A table for keyset paging: duplicate and empty prices, and date-times apart by microseconds
	pages := createTable("Pages")
	addColumn(pages, "Price", "decimal", nil)
	pagesAt := addColumn(pages, "At", "datetime", nil)
	// A table for exact number filters (G29) and multi-user filters (G27)
	tasks := createTable("Tasks")
	addColumn(tasks, "Hours", "number", nil)
	taskCost := addColumn(tasks, "Cost", "decimal", nil)
	taskOwners := addColumn(tasks, "Owners", "user", map[string]interface{}{"allowMultiple": true})
	// Tables for grouping by link, multi-select and lookup: Deals -> Rep (many), with lookups of the rep's fields
	reps := createTable("Reps")
	repTitle := reps.Columns[0]
	for _, c := range reps.Columns {
		if (c.System == nil || !*c.System) && c.UIDT == "text" {
			repTitle = c
		}
	}
	repRegion := addColumn(reps, "Region", "select", map[string]interface{}{"options": []interface{}{"North", "South"}})
	repActive := addColumn(reps, "Active", "boolean", nil)
	deals := createTable("Deals")
	addColumn(deals, "Amount", "decimal", nil)
	addColumn(deals, "Labels", "multiSelect", map[string]interface{}{"options": []interface{}{"red", "blue"}})
	repLink := addColumn(deals, "Rep", "links", map[string]interface{}{
		"relation": map[string]interface{}{"with": reps.Model.ID.String(), "type": "many-to-many"}})
	repRelation, _ := repLink.Meta["relation_id"].(string)
	addColumn(deals, "Rep region", "lookup", map[string]interface{}{
		"relation_id": repRelation, "lookup_column_id": repRegion.ID.String(), "link_column_id": repLink.ID.String()})
	addColumn(deals, "Rep active", "lookup", map[string]interface{}{
		"relation_id": repRelation, "lookup_column_id": repActive.ID.String(), "link_column_id": repLink.ID.String()})
	scratch := createTable("Scratch")
	notes := createTable("Notes")
	addColumn(notes, "Ref", "links", map[string]interface{}{
		"relation": map[string]interface{}{"with": scratch.Model.ID.String(), "type": "has-many"}})

	// A table whose primary key was changed in the app (two fields), with a unique constraint and a NOT NULL
	// field, and a table linking to it. Made before the first request, so the API's schema cache sees them.
	products := createTable("Products")
	sku := addColumn(products, "SKU", "text", nil)
	region := addColumn(products, "Region", "text", nil)
	note := addColumn(products, "Note", "text", nil)
	size := addColumn(products, "Size", "text", nil)
	pkSvc := services.NewPrimaryKeyService(db, modelSvc, columnSvc)
	_, err = pkSvc.Update(ctx, s, products.Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{sku.ID.String(), region.ID.String()}})
	require.NoError(t, err)
	_, err = services.NewTableConstraintService(db, modelSvc, columnSvc).Create(ctx, s, dto.CreateTableConstraintRequest{
		ModelID: products.Model.ID.String(), Type: "unique", Title: "One product per note", ColumnIDs: []string{note.ID.String()}})
	require.NoError(t, err)
	exec(fmt.Sprintf(`ALTER TABLE "%s".%q ALTER COLUMN %q SET NOT NULL`, s, products.Model.Alias, size.ColumnName))
	shipments := createTable("Shipments")
	addColumn(shipments, "Product", "links", map[string]interface{}{
		"relation": map[string]interface{}{"with": products.Model.ID.String(), "type": "has-many"}})

	// Primary key changed from id to a UUID field: generated by the system (auto) or entered by people (manual)
	devices := createTable("Devices")
	deviceKey := addColumn(devices, "Device ID", "uuid", map[string]interface{}{"idGeneration": map[string]interface{}{"mode": "auto", "version": "v7"}})
	addColumn(devices, "Label", "text", nil)
	_, err = pkSvc.Update(ctx, s, devices.Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{deviceKey.ID.String()}})
	require.NoError(t, err)
	badges := createTable("Badges")
	badgeKey := addColumn(badges, "Badge ID", "uuid", map[string]interface{}{"idGeneration": map[string]interface{}{"mode": "manual"}})
	addColumn(badges, "Label", "text", nil)
	_, err = pkSvc.Update(ctx, s, badges.Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{badgeKey.ID.String()}})
	require.NoError(t, err)

	// A table with automations, as users write them in the app: one rejects bad values and deletes with its own
	// message, and one has a mistake in its code (a division by zero for the item "broken")
	stock := createTable("Stock")
	stockQty := addColumn(stock, "Qty", "number", nil)
	stockItem := addColumn(stock, "Item", "text", nil)
	stockTable := fmt.Sprintf(`"%s".%q`, s, stock.Model.Alias)
	exec(fmt.Sprintf(`CREATE FUNCTION "%s".stock_guard() RETURNS trigger AS $$ BEGIN
		IF TG_OP = 'DELETE' THEN
			IF OLD.%s > 100 THEN RAISE EXCEPTION 'Items in stock can''t be deleted'; END IF;
			RETURN OLD;
		END IF;
		IF NEW.%s < 0 THEN RAISE EXCEPTION 'Stock can''t go below zero'; END IF;
		IF NEW.%s = 'broken' THEN PERFORM 1 / 0; END IF;
		RETURN NEW;
	END $$ LANGUAGE plpgsql`, s, quoteIdent(stockQty.ColumnName), quoteIdent(stockQty.ColumnName), quoteIdent(stockItem.ColumnName)))
	exec(fmt.Sprintf(`CREATE TRIGGER stock_guard BEFORE INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".stock_guard()`, stockTable, s))

	// Field settings the app's inputs follow: the email / phone / URL checks on and off, decimals, percent, time
	contacts := createTable("Contacts")
	addColumn(contacts, "Work email", "email", map[string]interface{}{"emailValid": true})
	addColumn(contacts, "Any email", "email", map[string]interface{}{"emailValid": false})
	addColumn(contacts, "Phone", "phoneNumber", map[string]interface{}{"phoneValid": true})
	addColumn(contacts, "Site", "url", map[string]interface{}{"urlValid": true})
	addColumn(contacts, "Any link", "url", nil)
	addColumn(contacts, "Score", "decimal", map[string]interface{}{"precision": "1.00"})
	addColumn(contacts, "Done", "percent", nil)
	addColumn(contacts, "Call at", "time", map[string]interface{}{"hourFormat": "12"})
	contactLevel := addColumn(contacts, "Level", "select", map[string]interface{}{"options": []interface{}{"Gold", "Silver"}})
	contactTags := addColumn(contacts, "Tags", "multiSelect", map[string]interface{}{"options": []interface{}{"vip", "new"}})

	baseAPI, err := platform.NewBaseAPIService(db).Enable(ctx, s, baseID)
	require.NoError(t, err)

	saved, err := platform.NewBaseAPIService(db).Get(ctx, s, baseID)
	require.NoError(t, err)
	assert.True(t, saved.Settings.Docs.Private, "the docs of a new base start private")
	private := false
	req := dto.UpdateBaseAPISettingsRequest{}
	req.Docs = &struct {
		Private *bool `json:"private" binding:"required"`
	}{&private}
	saved, err = platform.NewBaseAPIService(db).UpdateSettings(ctx, s, baseID, "", req)
	require.NoError(t, err)
	assert.False(t, saved.Settings.Docs.Private)

	// The router as the app builds it: request IDs, raw paths, the /:bs group and the 404 fallback
	gin.SetMode(gin.TestMode)
	recordWriter, ok := tableSvc.(platform.RecordWriter)
	require.True(t, ok)
	access := &fakeAccess{}
	api := platform.NewAPI(db.DB, s, recordWriter, 600).WithAccess(access)
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	r.Use(withSecretKey)
	api.Register(r.Group("/api/v1"))
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/v1/bs_") {
			platform.NotFound(c)
		}
	})

	base := "/api/v1/" + baseAPI.PublicID
	ordersPath := base + "/tables/Orders"
	call := func(method, path string, body interface{}, headers ...string) (int, apiEnvelope, http.Header) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out apiEnvelope
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
		assert.Equal(t, w.Header().Get("X-Request-Id"), out.Meta["request_id"], "meta.request_id matches X-Request-Id")
		return w.Code, out, w.Header()
	}
	records := func(raw json.RawMessage) []apiRecord {
		t.Helper()
		var out []apiRecord
		require.NoError(t, json.Unmarshal(raw, &out), string(raw))
		return out
	}
	record := func(raw json.RawMessage) apiRecord {
		t.Helper()
		var out apiRecord
		require.NoError(t, json.Unmarshal(raw, &out), string(raw))
		return out
	}

	// Two customers, created through the API, for the links
	code, res, _ := call("POST", base+"/tables/Customers/records", map[string]interface{}{
		"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{customerTitle.Title: "Asha"}},
			map[string]interface{}{"fields": map[string]interface{}{customerTitle.Title: "Ravi"}},
		}})
	require.Equal(t, http.StatusCreated, code, res.Error)
	cust := records(res.Data)
	require.Len(t, cust, 2)

	t.Run("schema endpoints", func(t *testing.T) {
		code, res, _ := call("GET", base+"/tables", nil)
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, string(res.Data), `"name":"Orders"`)
		assert.Contains(t, string(res.Data), `"name":"In/Out"`)

		code, res, _ = call("GET", ordersPath, nil)
		require.Equal(t, http.StatusOK, code)
		body := string(res.Data)
		assert.Contains(t, body, `"name":"Status","type":"single_select","read_only":false,"options":["Open","Done"]`)
		assert.Contains(t, body, `"type":"links"`)
		assert.Contains(t, body, `"lookups":[{"key":"`+customerTitle.Title+`","id":"fld_`)
		assert.NotContains(t, body, `"name":"Customer name"`, "lookups are listed under their link field")
		assert.NotContains(t, body, `"name":"Created Time"`, "system columns are not fields")

		// URL-encoded names reach the handler
		code, _, _ = call("GET", base+"/tables/In%2FOut", nil)
		assert.Equal(t, http.StatusOK, code)
	})

	var first apiRecord
	t.Run("create one with every writable type and a link", func(t *testing.T) {
		code, res, _ := call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Title": "First", "Price": 12.5, "Qty": 3, "Status": "Open", "Tags": []string{"red"},
			"Due": "2026-11-03", "At": "2026-11-03T10:15:00+05:30", "Paid": true,
			"Extra": map[string]interface{}{"a": 1}, "Start": "09:30", "Took": 90,
			"Customer": []string{cust[0].ID},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		first = record(res.Data)
		f := first.Fields
		assert.Regexp(t, `^rec_[0-9a-f]{32}$`, first.ID, "new tables have uuid record IDs")
		assert.Equal(t, 12.5, f["Price"])
		assert.Equal(t, float64(3), f["Qty"])
		assert.Equal(t, "Open", f["Status"])
		assert.Equal(t, []interface{}{"red"}, f["Tags"])
		assert.Equal(t, "2026-11-03", f["Due"])
		assert.Equal(t, "2026-11-03T04:45:00Z", f["At"], "stored and returned in UTC")
		assert.Equal(t, true, f["Paid"])
		assert.Equal(t, map[string]interface{}{"a": float64(1)}, f["Extra"])
		assert.Equal(t, "09:30", f["Start"])
		assert.Equal(t, float64(90), f["Took"])
		assert.Equal(t, []interface{}{map[string]interface{}{"id": cust[0].ID, customerTitle.Title: "Asha"}}, f["Customer"],
			"the link carries the lookup through it")
		assert.NotContains(t, f, "Customer name")
		assert.True(t, strings.HasSuffix(first.CreatedAt, "Z"))
	})

	t.Run("openapi spec describes the real tables", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", base+"/openapi.json", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		doc, err := openapi3.NewLoader().LoadFromData(w.Body.Bytes())
		require.NoError(t, err)
		require.NoError(t, doc.Validate(ctx))
		assert.NotNil(t, doc.Paths.Value("/tables/In%2FOut/records"), "names are URL-encoded in paths")

		// Every key of a real record is a property of the table's record type
		fields := doc.Components.Schemas["Fields_"+platform.EncodeUUID(platform.PrefixTable, orders.Model.ID.String())]
		require.NotNil(t, fields)
		for key := range first.Fields {
			assert.Contains(t, fields.Value.Properties, key)
		}
		assert.Equal(t, []interface{}{"Open", "Done"}, fields.Value.Properties["Status"].Value.Enum)

		// Each table's aggregate says what its fields can be used for
		aggregate := doc.Paths.Value("/tables/Sales/records/aggregate")
		require.NotNil(t, aggregate)
		require.NotNil(t, aggregate.Post)
		for _, line := range []string{
			"- `Region`: group_by, count_distinct",
			"- `Amount`: group_by, count_distinct, sum, avg, min, max",
			"- `Day`: group_by (also by day, week, month, year), count_distinct, min, max",
			"- `At`: group_by by day, week, month or year, min, max",
		} {
			assert.Contains(t, aggregate.Post.Description, line)
		}
		assert.NotContains(t, fields.Value.Properties, "Margin", "formula fields are left out of the spec")
	})

	t.Run("validation", func(t *testing.T) {
		code, res, _ := call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Nope": 1, "Status": "Maybe", "Qty": 1.5, "Customer name": "x"}})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		require.Equal(t, "validation_failed", res.Error.Code)
		issues := map[string]string{}
		for _, d := range res.Error.Details {
			issues[d.Field] = d.Issue
		}
		assert.Equal(t, "unknown field", issues["Nope"])
		assert.Contains(t, issues["Status"], "not one of the field's options")
		assert.Equal(t, "must be a whole number", issues["Qty"])
		assert.Equal(t, "is read-only", issues["Customer name"])

		// In bulk, a bad link names its record
		code, res, _ = call("POST", ordersPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Customer": []string{cust[0].ID}}},
			map[string]interface{}{"fields": map[string]interface{}{"Customer": []string{"rec_999999"}}}}})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		require.Len(t, res.Error.Details, 1)
		assert.Equal(t, 1, *res.Error.Details[0].Index)

		// A link to a record that doesn't exist
		code, res, _ = call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Customer": []string{"rec_999999"}}})
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "rec_999999", res.Error.Details[0].ID)

		// Over the bulk limit
		many := make([]interface{}, 101)
		for i := range many {
			many[i] = map[string]interface{}{"fields": map[string]interface{}{}}
		}
		code, res, _ = call("POST", ordersPath+"/records", map[string]interface{}{"records": many})
		assert.Equal(t, http.StatusRequestEntityTooLarge, code)
		assert.Equal(t, "payload_too_large", res.Error.Code)
	})

	t.Run("create many, list, page, filter and sort", func(t *testing.T) {
		in := make([]interface{}, 0, 6)
		for i := 1; i <= 6; i++ {
			status := "Open"
			if i%2 == 0 {
				status = "Done"
			}
			in = append(in, map[string]interface{}{"fields": map[string]interface{}{
				"Title": fmt.Sprintf("Bulk %d", i), "Price": float64(i * 10), "Status": status, "Took": i * 15}})
		}
		code, res, _ := call("POST", ordersPath+"/records", map[string]interface{}{"records": in})
		require.Equal(t, http.StatusCreated, code, res.Error)
		require.Len(t, records(res.Data), 6)

		// 7 records in pages of 3: every record exactly once
		seen := map[string]int{}
		path := ordersPath + "/records?limit=3"
		for pages := 0; ; pages++ {
			require.Less(t, pages, 5)
			code, res, _ := call("GET", path, nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			for _, rec := range records(res.Data) {
				seen[rec.ID]++
			}
			next, _ := res.Meta["next_cursor"].(string)
			if next == "" {
				assert.Equal(t, false, res.Meta["has_more"])
				break
			}
			assert.Equal(t, true, res.Meta["has_more"])
			path = ordersPath + "/records?limit=3&cursor=" + url.QueryEscape(next)
		}
		assert.Len(t, seen, 7)
		for id, n := range seen {
			assert.Equal(t, 1, n, id)
		}

		code, res, _ = call("GET", ordersPath+"/records?filter[Status]=Done&filter[Price][gte]=40&sort=-Price&select=Title,Price", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		got := records(res.Data)
		require.Len(t, got, 2)
		assert.Equal(t, "Bulk 6", got[0].Fields["Title"])
		assert.Equal(t, "Bulk 4", got[1].Fields["Title"])
		assert.Len(t, got[0].Fields, 2, "select returns only the selected fields")

		// Duration is stored as text; comparisons are numeric
		code, res, _ = call("GET", ordersPath+"/records?filter[Took][gt]=60&filter[Title][contains]=bulk", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 2) // 75 and 90 minutes

		code, res, _ = call("GET", ordersPath+"/records?filter[Customer][contains]="+cust[0].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		got = records(res.Data)
		require.Len(t, got, 1)
		assert.Equal(t, first.ID, got[0].ID)

		code, res, _ = call("GET", ordersPath+"/records?keys=id&limit=1", nil)
		require.Equal(t, http.StatusOK, code)
		for key := range records(res.Data)[0].Fields {
			assert.True(t, strings.HasPrefix(key, "fld_"), key)
		}

		// A cursor can't be reused with another filter
		code, res, _ = call("GET", ordersPath+"/records?limit=1", nil)
		require.Equal(t, http.StatusOK, code)
		next, _ := res.Meta["next_cursor"].(string)
		code, res, _ = call("GET", ordersPath+"/records?limit=1&filter[Status]=Open&cursor="+url.QueryEscape(next), nil)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.Equal(t, "bad_request", res.Error.Code)
	})

	t.Run("search across text fields", func(t *testing.T) {
		titles := func(raw json.RawMessage) []string {
			var out []string
			for _, rec := range records(raw) {
				out = append(out, fmt.Sprint(rec.Fields["Title"]))
			}
			return out
		}
		// Case-insensitive, in Title
		code, res, _ := call("GET", ordersPath+"/records?search=BULK&sort=Price", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, []string{"Bulk 1", "Bulk 2", "Bulk 3", "Bulk 4", "Bulk 5", "Bulk 6"}, titles(res.Data))

		// In a select field too (Status), and combined with filters using AND
		code, res, _ = call("GET", ordersPath+"/records?search=open", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 4) // First, Bulk 1, 3, 5
		code, res, _ = call("GET", ordersPath+"/records?search=open&filter[Price][gte]=20", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, []string{"Bulk 3", "Bulk 5"}, titles(res.Data))

		// Several words: each word in some field, in any order and across fields ("bulk" in Title, "open" in
		// Status), not as one phrase
		for _, s := range []string{"bulk open", "OPEN  Bulk"} {
			code, res, _ = call("GET", ordersPath+"/records?sort=Price&search="+url.QueryEscape(s), nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			assert.Equal(t, []string{"Bulk 1", "Bulk 3", "Bulk 5"}, titles(res.Data), s)
		}
		code, res, _ = call("GET", ordersPath+"/records?search="+url.QueryEscape("bulk nothing-matches-this"), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Empty(t, records(res.Data), "every word must be found")
		code, res, _ = call("GET", ordersPath+"/records?search="+url.QueryEscape("a b c d e f g h i j k"), nil)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "at most 10 words")

		// In the body, paged with its cursor
		code, res, _ = call("POST", ordersPath+"/records/query", map[string]interface{}{"search": "bulk", "limit": 4, "sort": "Price"})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 4)
		next, _ := res.Meta["next_cursor"].(string)
		require.NotEmpty(t, next)
		code, res, _ = call("GET", ordersPath+"/records?search=bulk&limit=4&sort=Price&cursor="+url.QueryEscape(next), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, []string{"Bulk 5", "Bulk 6"}, titles(res.Data))
		code, _, _ = call("GET", ordersPath+"/records?search=first&limit=4&sort=Price&cursor="+url.QueryEscape(next), nil)
		assert.Equal(t, http.StatusBadRequest, code, "a cursor belongs to its search")

		code, res, _ = call("GET", ordersPath+"/records?search=nothing-matches-this", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Empty(t, records(res.Data))
	})

	t.Run("number and multi-user filters are exact", func(t *testing.T) {
		tasksPath := base + "/tables/Tasks"
		code, res, _ := call("POST", tasksPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Hours": 1}},
			map[string]interface{}{"fields": map[string]interface{}{"Hours": 2}},
			map[string]interface{}{"fields": map[string]interface{}{"Hours": 3}},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		created := records(res.Data)
		// Users can't be written through the API, and an exact 17-digit decimal is set in SQL too
		set := func(i int, cost, owners string) {
			id, _ := platform.DecodeRecordID(created[i].ID)
			exec(fmt.Sprintf(`UPDATE "%s".%q SET %s = $1::numeric, %s = $2 WHERE id = $3`, s, tasks.Model.Alias,
				quoteIdent(taskCost.ColumnName), quoteIdent(taskOwners.ColumnName)), cost, owners, id)
		}
		set(0, "12345678901234567.89", "u1,u12")
		set(1, "12345678901234567.88", "u12, u3")
		set(2, "5", "")
		hours := func(query string) []float64 {
			t.Helper()
			code, res, _ := call("GET", tasksPath+"/records?sort=Hours&"+query, nil)
			require.Equal(t, http.StatusOK, code, "%s: %+v", query, res.Error)
			out := []float64{}
			for _, rec := range records(res.Data) {
				out = append(out, rec.Fields["Hours"].(float64))
			}
			return out
		}

		// G29: the value is compared exactly, not rounded through float64 (both prices round to the same float)
		assert.Equal(t, []float64{1}, hours("filter[Cost]=12345678901234567.89"))
		assert.Equal(t, []float64{2, 3}, hours("filter[Cost][in]=12345678901234567.88,5"))
		// A whole-number field with a fraction, or a number past its range, compares as numbers instead of failing
		assert.Equal(t, []float64{2, 3}, hours("filter[Hours][gt]=1.5"))
		assert.Equal(t, []float64{1, 2, 3}, hours("filter[Hours][lt]=99999999999"))
		code, res, _ = call("GET", tasksPath+"/records?filter[Hours]=Inf", nil)
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "Use a number")

		// G27: contains matches one whole user ID in "u1,u12" or "u12, u3", so u1 doesn't match u12
		assert.Equal(t, []float64{1}, hours("filter[Owners][contains]=u1"))
		assert.Equal(t, []float64{1, 2}, hours("filter[Owners][contains]=u12"))
		assert.Equal(t, []float64{2}, hours("filter[Owners][contains]=u3"))
		assert.Equal(t, []float64{3}, hours("filter[Owners][is_null]=true"))
		code, res, _ = call("GET", tasksPath+"/records?filter[Owners]=u1", nil)
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "You can use: contains, is_null.")
		code, _, _ = call("GET", tasksPath+"/records?sort=Owners", nil)
		assert.Equal(t, http.StatusBadRequest, code, "a list of users can't be sorted by")
	})

	t.Run("expand linked records", func(t *testing.T) {
		// Asha's company
		code, res, _ := call("POST", base+"/tables/Companies/records", map[string]interface{}{
			"fields": map[string]interface{}{"Title": "Acme Group"}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		company := record(res.Data)
		code, res, _ = call("PATCH", base+"/tables/Customers/records/"+cust[0].ID, map[string]interface{}{
			"fields": map[string]interface{}{"Company": []string{company.ID}}})
		require.Equal(t, http.StatusOK, code, res.Error)

		linked := func(rec apiRecord, name string) []map[string]interface{} {
			t.Helper()
			list, ok := rec.Fields[name].([]interface{})
			require.True(t, ok, "%s: %v", name, rec.Fields[name])
			out := make([]map[string]interface{}, len(list))
			for i, item := range list {
				out[i] = item.(map[string]interface{})
			}
			return out
		}
		inner := func(obj map[string]interface{}) apiRecord {
			t.Helper()
			fields, ok := obj["fields"].(map[string]interface{})
			require.True(t, ok, "expanded object has fields: %v", obj)
			return apiRecord{Fields: fields}
		}
		byCustomer := ordersPath + "/records?filter[Customer][contains]=" + cust[0].ID

		// Without expand: only the id and the lookup
		code, res, _ = call("GET", byCustomer, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		obj := linked(records(res.Data)[0], "Customer")[0]
		assert.NotContains(t, obj, "fields")

		// One level: the customer's fields; its own link holds only the company's id
		code, res, _ = call("GET", byCustomer+"&expand=Customer", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		obj = linked(records(res.Data)[0], "Customer")[0]
		assert.Equal(t, cust[0].ID, obj["id"])
		assert.Equal(t, "Asha", obj[customerTitle.Title], "lookups are still there")
		customer := inner(obj)
		assert.Equal(t, "Asha", customer.Fields[customerTitle.Title])
		assert.Equal(t, []interface{}{map[string]interface{}{"id": company.ID}}, customer.Fields["Company"],
			"inside an expanded record, links hold only ids, without their lookups (G4)")
		// Read directly, the customer's Company link carries its lookup
		code, res, _ = call("GET", base+"/tables/Customers/records/"+cust[0].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, "Acme Group", linked(record(res.Data), "Company")[0][companyTitle.Title])

		// Two levels; Customer.Company alone expands Customer too
		for _, expand := range []string{"Customer,Customer.Company", "Customer.Company"} {
			code, res, _ = call("GET", byCustomer+"&expand="+url.QueryEscape(expand), nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			customer = inner(linked(records(res.Data)[0], "Customer")[0])
			comp := linked(customer, "Company")[0]
			assert.Equal(t, company.ID, comp["id"])
			assert.Equal(t, "Acme Group", inner(comp).Fields["Title"], expand)
		}

		// An expanded field is returned even when select leaves it out
		code, res, _ = call("GET", byCustomer+"&select=Title&expand=Customer", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		got := records(res.Data)[0]
		assert.Len(t, got.Fields, 2)
		assert.Equal(t, "Asha", inner(linked(got, "Customer")[0]).Fields[customerTitle.Title])

		// In the query body, and on one record
		code, res, _ = call("POST", ordersPath+"/records/query", map[string]interface{}{
			"where":  map[string]interface{}{"field": "Customer", "op": "contains", "value": cust[0].ID},
			"expand": []string{"Customer.Company"}})
		require.Equal(t, http.StatusOK, code, res.Error)
		customer = inner(linked(records(res.Data)[0], "Customer")[0])
		assert.Equal(t, "Acme Group", inner(linked(customer, "Company")[0]).Fields["Title"])
		code, res, _ = call("GET", ordersPath+"/records/"+first.ID+"?expand=Customer", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, "Asha", inner(linked(record(res.Data), "Customer")[0]).Fields[customerTitle.Title])

		// Records without links still list fine
		code, res, _ = call("GET", ordersPath+"/records?expand=Customer.Company", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 7)

		// Problems are 400s that say what to change
		for expand, msg := range map[string]string{
			"Price":                       `"Price" is a decimal field; only link fields can be expanded`,
			"Custmer":                     `Did you mean "Customer"?`,
			"Customer.Compny":             `Did you mean "Company"?`,
			"Customer.Company.Title.More": "goes deeper than 2 levels",
		} {
			code, res, _ = call("GET", ordersPath+"/records?expand="+url.QueryEscape(expand), nil)
			require.Equal(t, http.StatusBadRequest, code, expand)
			assert.Contains(t, res.Error.Message, msg, expand)
		}
	})

	t.Run("bulk create rolls back when the database rejects one record", func(t *testing.T) {
		// Passes the API's validation; only Postgres rejects it, on the third record
		exec(fmt.Sprintf(`ALTER TABLE "%s".%q ADD CONSTRAINT e2e_qty_not_13 CHECK (%q IS DISTINCT FROM 13)`,
			s, orders.Model.Alias, qty.ColumnName))
		defer exec(fmt.Sprintf(`ALTER TABLE "%s".%q DROP CONSTRAINT e2e_qty_not_13`, s, orders.Model.Alias))

		in := make([]interface{}, 0, 5)
		for i := 1; i <= 5; i++ {
			q := i
			if i == 3 {
				q = 13
			}
			in = append(in, map[string]interface{}{"fields": map[string]interface{}{"Title": fmt.Sprintf("Rollback %d", i), "Qty": q}})
		}
		code, res, _ := call("POST", ordersPath+"/records", map[string]interface{}{"records": in})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		assert.Equal(t, "validation_failed", res.Error.Code)
		require.NotEmpty(t, res.Error.Details)
		require.NotNil(t, res.Error.Details[0].Index)
		assert.Equal(t, 2, *res.Error.Details[0].Index)

		code, res, _ = call("GET", ordersPath+"/records?filter[Title][contains]=Rollback", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Empty(t, records(res.Data), "nothing written")
	})

	t.Run("update one and many, change links", func(t *testing.T) {
		code, res, _ := call("PATCH", ordersPath+"/records/"+first.ID, map[string]interface{}{"fields": map[string]interface{}{
			"Price": 99, "Customer": []string{cust[1].ID}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		rec := record(res.Data)
		assert.Equal(t, float64(99), rec.Fields["Price"])
		assert.Equal(t, "Open", rec.Fields["Status"], "fields not sent are unchanged")
		assert.Equal(t, []interface{}{map[string]interface{}{"id": cust[1].ID, customerTitle.Title: "Ravi"}}, rec.Fields["Customer"])

		// The link value as read can be sent back as it is
		code, res, _ = call("PATCH", ordersPath+"/records/"+first.ID, map[string]interface{}{"fields": map[string]interface{}{
			"Customer": rec.Fields["Customer"]}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, rec.Fields["Customer"], record(res.Data).Fields["Customer"])

		code, res, _ = call("GET", ordersPath+"/records?limit=2&sort=created_at", nil)
		require.Equal(t, http.StatusOK, code)
		two := records(res.Data)
		code, res, _ = call("PATCH", ordersPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": two[0].ID, "fields": map[string]interface{}{"Paid": false}},
			map[string]interface{}{"id": two[1].ID, "fields": map[string]interface{}{"Paid": true}},
		}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 2)

		// A missing record fails the whole bulk update
		code, res, _ = call("PATCH", ordersPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": two[0].ID, "fields": map[string]interface{}{"Title": "should not stick"}},
			map[string]interface{}{"id": "rec_999999", "fields": map[string]interface{}{"Paid": true}},
		}})
		require.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "rec_999999", res.Error.Details[0].ID)
		code, res, _ = call("GET", ordersPath+"/records/"+two[0].ID, nil)
		require.Equal(t, http.StatusOK, code)
		assert.NotEqual(t, "should not stick", record(res.Data).Fields["Title"], "rolled back")
		// With the default key (id), the plain number works as well as rec_
		code, res, _ = call("GET", ordersPath+"/records/"+strings.TrimPrefix(two[0].ID, "rec_"), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, two[0].ID, record(res.Data).ID)
		code, _, _ = call("GET", ordersPath+"/records/abc", nil)
		assert.Equal(t, http.StatusNotFound, code)

		// The same ID twice
		code, _, _ = call("PATCH", ordersPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": two[0].ID, "fields": map[string]interface{}{}},
			map[string]interface{}{"id": two[0].ID, "fields": map[string]interface{}{}},
		}})
		assert.Equal(t, http.StatusBadRequest, code)
	})

	t.Run("idempotency", func(t *testing.T) {
		body := map[string]interface{}{"fields": map[string]interface{}{"Title": "Once"}}
		code1, res1, _ := call("POST", ordersPath+"/records", body, "Idempotency-Key", "key-1")
		require.Equal(t, http.StatusCreated, code1, res1.Error)
		code2, res2, h2 := call("POST", ordersPath+"/records", body, "Idempotency-Key", "key-1")
		require.Equal(t, http.StatusCreated, code2)
		assert.Equal(t, "true", h2.Get("Idempotent-Replayed"))
		assert.Equal(t, record(res1.Data).ID, record(res2.Data).ID, "one record, replayed")
		assert.NotEqual(t, res1.Meta["request_id"], res2.Meta["request_id"])

		code, res, _ := call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Title": "Other"}},
			"Idempotency-Key", "key-1")
		assert.Equal(t, http.StatusConflict, code)
		assert.Equal(t, "conflict", res.Error.Code)

		// A refused request saves nothing, so its key takes the corrected one
		code, _, _ = call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Typo": 1}}, "Idempotency-Key", "key-2")
		require.Equal(t, http.StatusUnprocessableEntity, code)
		code, res, _ = call("POST", ordersPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Title": "Corrected"}}, "Idempotency-Key", "key-2")
		assert.Equal(t, http.StatusCreated, code, res.Error)
	})

	t.Run("delete one and many", func(t *testing.T) {
		code, res, _ := call("GET", ordersPath+"/records?filter[Title][contains]=bulk&limit=3", nil)
		require.Equal(t, http.StatusOK, code)
		three := records(res.Data)
		require.Len(t, three, 3)

		code, res, _ = call("DELETE", ordersPath+"/records/"+three[0].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.JSONEq(t, fmt.Sprintf(`{"id":%q,"deleted":true}`, three[0].ID), string(res.Data))
		code, _, _ = call("GET", ordersPath+"/records/"+three[0].ID, nil)
		assert.Equal(t, http.StatusNotFound, code)

		// A missing ID: 404 and nothing deleted
		code, res, _ = call("POST", ordersPath+"/records/delete", map[string]interface{}{"ids": []string{three[1].ID, "rec_999999"}})
		require.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "rec_999999", res.Error.Details[0].ID)
		code, _, _ = call("GET", ordersPath+"/records/"+three[1].ID, nil)
		assert.Equal(t, http.StatusOK, code, "not deleted")

		code, res, _ = call("POST", ordersPath+"/records/delete", map[string]interface{}{"ids": []string{three[1].ID, three[2].ID}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 2)

		// Deleting a customer removes it from the orders that link to it
		code, _, _ = call("DELETE", base+"/tables/Customers/records/"+cust[1].ID, nil)
		require.Equal(t, http.StatusOK, code)
		code, res, _ = call("GET", ordersPath+"/records/"+first.ID, nil)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, []interface{}{}, record(res.Data).Fields["Customer"])
	})

	t.Run("names, ambiguity and unknown paths", func(t *testing.T) {
		code, res, _ := call("GET", base+"/nothing", nil)
		assert.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "not_found", res.Error.Code)

		code, res, _ = call("GET", "/api/v1/bs_0000000000/tables", nil)
		assert.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "not_found", res.Error.Code)

		code, res, _ = call("GET", base+"/nothing/here", nil)
		assert.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "not_found", res.Error.Code)

		// A second table named Orders bumps schema_version; once the 10 s base cache expires, the name is ambiguous
		var before, after int64
		require.NoError(t, db.DB.QueryRow(fmt.Sprintf(`SELECT schema_version FROM "%s".base_api WHERE base_id = $1`, s), baseID).Scan(&before))
		dup := createTable("Orders")
		require.NoError(t, db.DB.QueryRow(fmt.Sprintf(`SELECT schema_version FROM "%s".base_api WHERE base_id = $1`, s), baseID).Scan(&after))
		assert.Greater(t, after, before, "creating a table bumps schema_version")

		// The second Orders table is seen by the very next request (the base is read on every request)
		code, res, _ = call("GET", ordersPath+"/records", nil)
		require.Equal(t, http.StatusConflict, code)
		assert.Equal(t, "ambiguous_name", res.Error.Code)

		// Turned off, the base is 404 at once; turned back on, it answers again once the miss, cached for
		// 10 s so random IDs can't load the database, expires
		setEnabled := func(on bool) {
			exec(fmt.Sprintf(`UPDATE "%s".base_api SET enabled = $1 WHERE base_id = $2`, s), on, baseID)
		}
		setEnabled(false)
		code, res, _ = call("GET", base+"/tables", nil)
		assert.Equal(t, http.StatusNotFound, code)
		assert.Equal(t, "not_found", res.Error.Code)
		setEnabled(true)

		time.Sleep(11 * time.Second)
		code, res, _ = call("GET", ordersPath+"/records", nil)
		require.Equal(t, http.StatusConflict, code)
		assert.Equal(t, "ambiguous_name", res.Error.Code)
		assert.Len(t, res.Error.Details, 2)

		code, _, _ = call("GET", base+"/tables/"+platform.EncodeUUID(platform.PrefixTable, dup.Model.ID.String())+"/records", nil)
		assert.Equal(t, http.StatusOK, code, "IDs always work")
	})

	// A table whose primary key was changed in the app, with a unique constraint and a NOT NULL field, and a
	// table that links to it: every endpoint keeps working, and constraint problems are 422s, not 500s
	t.Run("columns with database types, primary key and constraints", func(t *testing.T) {
		code, res, _ := call("GET", base+"/tables/Products/columns", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		var out struct {
			PrimaryKey []struct {
				Name string `json:"name"`
			} `json:"primary_key"`
			Constraints []struct {
				Type  string `json:"type"`
				Title string `json:"title"`
			} `json:"constraints"`
			Columns []struct {
				Name        string   `json:"name"`
				DBType      *string  `json:"db_type"`
				DBNullable  *bool    `json:"db_nullable"`
				PrimaryKey  bool     `json:"primary_key"`
				Position    *int     `json:"primary_key_position"`
				Unique      bool     `json:"unique"`
				Constraints []string `json:"constraints"`
				System      bool     `json:"system"`
			} `json:"columns"`
		}
		require.NoError(t, json.Unmarshal(res.Data, &out), string(res.Data))
		require.Len(t, out.PrimaryKey, 2)
		assert.Equal(t, "SKU", out.PrimaryKey[0].Name)
		assert.Equal(t, "Region", out.PrimaryKey[1].Name)
		titles := map[string]string{}
		for _, c := range out.Constraints {
			titles[c.Type+":"+c.Title] = c.Title
		}
		assert.Contains(t, titles, "unique:One product per note", "the app's title of the unique constraint")
		cols := map[string]int{}
		for i, c := range out.Columns {
			cols[c.Name] = i
		}
		for _, name := range []string{"SKU", "Region", "Note", "Size"} {
			require.Contains(t, cols, name)
			require.NotNil(t, out.Columns[cols[name]].DBType, name)
		}
		skuCol := out.Columns[cols["SKU"]]
		assert.True(t, skuCol.PrimaryKey)
		assert.Equal(t, 1, *skuCol.Position)
		assert.False(t, skuCol.Unique, "part of a two-field key")
		assert.True(t, out.Columns[cols["Note"]].Unique)
		assert.Len(t, out.Columns[cols["Note"]].Constraints, 1)
		assert.False(t, *out.Columns[cols["Size"]].DBNullable, "Size was set NOT NULL")
		assert.True(t, *out.Columns[cols["Note"]].DBNullable)
	})

	t.Run("custom primary key and constraints", func(t *testing.T) {
		productsPath := base + "/tables/Products"
		code, res, _ := call("POST", productsPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"SKU": "A1", "Region": "IN", "Note": "first", "Size": "M"}},
			map[string]interface{}{"fields": map[string]interface{}{"SKU": "A1", "Region": "US", "Note": "second", "Size": "L"}},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		prods := records(res.Data)
		require.Len(t, prods, 2)

		namedFields := map[string][]string{
			"key field missing": {"Region"}, "duplicate key": {"SKU", "Region"}, "unique constraint": {"Note"}, "NOT NULL field empty": {"Size"}}
		rejected := map[string]map[string]interface{}{
			"key field missing":    {"SKU": "B1", "Note": "x1", "Size": "M"},
			"duplicate key":        {"SKU": "A1", "Region": "IN", "Note": "x2", "Size": "M"},
			"unique constraint":    {"SKU": "C1", "Region": "IN", "Note": "first", "Size": "M"},
			"NOT NULL field empty": {"SKU": "D1", "Region": "IN", "Note": "x3"},
		}
		for name, fields := range rejected {
			code, res, _ := call("POST", productsPath+"/records", map[string]interface{}{"fields": fields})
			assert.Equal(t, http.StatusUnprocessableEntity, code, "%s: %+v", name, res.Error)
			if assert.NotNil(t, res.Error, name) {
				assert.Equal(t, "validation_failed", res.Error.Code, name)
				var named []string
				for _, d := range res.Error.Details {
					named = append(named, d.Field)
				}
				assert.Equal(t, namedFields[name], named, name)
			}
		}

		// The key is SKU + Region, so a record is found by naming its key fields, not by its record ID
		assert.Equal(t, map[string]interface{}{"SKU": "A1", "Region": "IN"}, prods[0].Key, "records carry their key")
		// The record's id here is its row key, and the path takes it; a record ID (rec_…) is refused
		code, res, _ = call("GET", productsPath+"/records/"+prods[0].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, prods[0].ID, record(res.Data).ID)
		recID := platform.EncodeRecordID(uuid.NewString())
		code, res, _ = call("GET", productsPath+"/records/"+recID, nil)
		require.Equal(t, http.StatusBadRequest, code, res.Error)
		assert.Equal(t, fmt.Sprintf(`%q is not a record of this table: its primary key is SKU + Region. Use records/by-key?key[SKU]=…&key[Region]=….`, recID), res.Error.Message)
		code, res, _ = call("GET", productsPath+"/records/A1", nil)
		require.Equal(t, http.StatusBadRequest, code, res.Error)
		assert.Equal(t, `"A1" is not a record of this table: its primary key is SKU + Region. Use records/by-key?key[SKU]=…&key[Region]=….`, res.Error.Message)
		code, res, _ = call("GET", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=IN", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, prods[0].ID, record(res.Data).ID)
		code, res, _ = call("POST", productsPath+"/records/query", map[string]interface{}{
			"where": map[string]interface{}{"match": "all", "conditions": []interface{}{
				map[string]interface{}{"field": "SKU", "value": "A1"},
				map[string]interface{}{"match": "none", "conditions": []interface{}{map[string]interface{}{"field": "Region", "value": "IN"}}},
			}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		got := records(res.Data)
		require.Len(t, got, 1)
		assert.Equal(t, prods[1].ID, got[0].ID)
		// The HTTP QUERY method gives the same answer as POST
		code, res, _ = call("QUERY", productsPath+"/records/query", map[string]interface{}{
			"where": map[string]interface{}{"match": "all", "conditions": []interface{}{
				map[string]interface{}{"field": "SKU", "value": "A1"},
				map[string]interface{}{"match": "none", "conditions": []interface{}{map[string]interface{}{"field": "Region", "value": "IN"}}},
			}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		got = records(res.Data)
		require.Len(t, got, 1)
		assert.Equal(t, prods[1].ID, got[0].ID)
		code, res, _ = call("PATCH", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=IN", map[string]interface{}{"fields": map[string]interface{}{"Note": "renamed"}})
		require.Equal(t, http.StatusOK, code, res.Error)
		code, res, _ = call("PATCH", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=US", map[string]interface{}{"fields": map[string]interface{}{"Note": "renamed"}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "unique constraint on update: %+v", res.Error)

		// Key fields in any order, by name or field ID; "_", "/" and spaces need only URL encoding
		code, res, _ = call("PATCH", productsPath+"/records/by-key?key[Region]=US&key[SKU]=A1", map[string]interface{}{"fields": map[string]interface{}{"Size": "XL"}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, "XL", record(res.Data).Fields["Size"])
		assert.Equal(t, map[string]interface{}{"SKU": "A1", "Region": "US"}, record(res.Data).Key)
		code, res, _ = call("POST", productsPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"SKU": "B_1/x y", "Region": "IN", "Note": "odd characters", "Size": "M"}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		odd := record(res.Data)
		code, res, _ = call("GET", productsPath+"/records/by-key?"+url.Values{"key[" + platform.EncodeUUID(platform.PrefixField, sku.ID.String()) + "]": {"B_1/x y"}, "key[Region]": {"IN"}}.Encode(), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, odd.ID, record(res.Data).ID)
		badKeys := map[string]int{
			"key[SKU]=A1&key[Region]=FR":              http.StatusNotFound,
			"key[SKU]=A1":                             http.StatusBadRequest, // Region missing
			"key[SKU]=A1&key[Region]=US&key[Size]=XL": http.StatusBadRequest, // Size isn't part of the key
			"key[Sku2]=A1&key[Region]=US":             http.StatusBadRequest, // no such field
			"":                                        http.StatusBadRequest, // no key fields
		}
		for query, want := range badKeys {
			code, res, _ = call("GET", productsPath+"/records/by-key?"+query, nil)
			assert.Equal(t, want, code, "%s: %+v", query, res.Error)
		}
		code, res, _ = call("GET", productsPath+"/records/by-key?key[SKU]=A1", nil)
		assert.Equal(t, "The primary key is SKU + Region; Region is missing.", res.Error.Message)
		code, res, _ = call("GET", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=FR", nil)
		assert.Equal(t, `No record with SKU "A1" and Region "FR".`, res.Error.Message)

		// Bulk update takes "key" objects, bulk delete "keys"; record IDs are refused
		code, res, _ = call("PATCH", productsPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"key": map[string]interface{}{"SKU": "A1", "Region": "IN"}, "fields": map[string]interface{}{"Size": "S"}},
			map[string]interface{}{"key": map[string]interface{}{"SKU": "B_1/x y", "Region": "IN"}, "fields": map[string]interface{}{"Size": "S"}},
		}})
		require.Equal(t, http.StatusOK, code, res.Error)
		for _, r := range records(res.Data) {
			assert.Equal(t, "S", r.Fields["Size"])
		}
		code, res, _ = call("PATCH", productsPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"key": map[string]interface{}{"SKU": "A1", "Region": "IN"}, "fields": map[string]interface{}{"Size": "M"}},
			map[string]interface{}{"id": recID, "fields": map[string]interface{}{"Size": "M"}},
		}})
		require.Equal(t, http.StatusBadRequest, code, res.Error)
		assert.Equal(t, fmt.Sprintf(`records[1]: %q is not a record of this table: its primary key is SKU + Region. Use "key": {"SKU": …, "Region": …} instead of "id".`, recID), res.Error.Message)
		code, res, _ = call("PATCH", productsPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"key": map[string]interface{}{"SKU": "A1", "Region": "IN"}, "fields": map[string]interface{}{"Size": "M"}},
			map[string]interface{}{"key": map[string]interface{}{"SKU": "Z9", "Region": "XX"}, "fields": map[string]interface{}{"Size": "M"}},
		}})
		require.Equal(t, http.StatusNotFound, code, res.Error)
		require.Len(t, res.Error.Details, 1)
		assert.Equal(t, `{"Region":"XX","SKU":"Z9"}`, res.Error.Details[0].ID)
		code, res, _ = call("POST", productsPath+"/records/delete", map[string]interface{}{"ids": []interface{}{recID}})
		require.Equal(t, http.StatusBadRequest, code, res.Error)
		assert.Contains(t, res.Error.Message, `Use "keys": [{"SKU": …, "Region": …}] instead of "ids".`)
		oddKey := map[string]interface{}{"SKU": "B_1/x y", "Region": "IN"}
		code, res, _ = call("POST", productsPath+"/records/delete", map[string]interface{}{"keys": []interface{}{oddKey, oddKey}})
		assert.Equal(t, http.StatusBadRequest, code, "the same record twice: %+v", res.Error)
		code, res, _ = call("POST", productsPath+"/records/delete", map[string]interface{}{"keys": []interface{}{oddKey}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.JSONEq(t, fmt.Sprintf(`[{"id": %q, "key": {"SKU": "B_1/x y", "Region": "IN"}, "deleted": true}]`, odd.ID), string(res.Data))

		// Links to a table with a custom key: write, read back as row keys, and filter by the linked record
		shipmentsPath := base + "/tables/Shipments"
		code, res, _ = call("POST", shipmentsPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Product": []interface{}{prods[1].ID}}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		shipment := record(res.Data)
		linked, _ := shipment.Fields["Product"].([]interface{})
		require.Len(t, linked, 1)
		assert.Equal(t, prods[1].ID, linked[0].(map[string]interface{})["id"])
		code, res, _ = call("GET", shipmentsPath+"/records?filter[Product][contains]="+prods[1].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		got = records(res.Data)
		require.Len(t, got, 1)
		assert.Equal(t, shipment.ID, got[0].ID)
		code, res, _ = call("GET", shipmentsPath+"/records?filter[Product][contains]="+prods[0].ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Empty(t, records(res.Data))
		// expand follows links stored as key objects too
		code, res, _ = call("GET", shipmentsPath+"/records/"+shipment.ID+"?expand=Product", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		linked, _ = record(res.Data).Fields["Product"].([]interface{})
		require.Len(t, linked, 1)
		expandedProduct, _ := linked[0].(map[string]interface{})["fields"].(map[string]interface{})
		assert.Equal(t, prods[1].Fields["SKU"], expandedProduct["SKU"])
		assert.Equal(t, prods[1].Fields["Region"], expandedProduct["Region"])

		// Changing the key values of a linked record keeps the link (the app's key sync triggers rewrite it)
		code, res, _ = call("PATCH", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=US", map[string]interface{}{"fields": map[string]interface{}{"SKU": "A2"}})
		require.Equal(t, http.StatusOK, code, res.Error)
		// The record's id is its row key, so it follows the new key values
		renamedID := record(res.Data).ID
		assert.NotEqual(t, prods[1].ID, renamedID)
		code, res, _ = call("GET", shipmentsPath+"/records/"+shipment.ID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		linked, _ = record(res.Data).Fields["Product"].([]interface{})
		require.Len(t, linked, 1)
		assert.Equal(t, renamedID, linked[0].(map[string]interface{})["id"])
		code, res, _ = call("GET", shipmentsPath+"/records?filter[Product][contains]="+renamedID, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 1)
		// A field of the linked records, on a table with a custom key: matched through the key columns (G6)
		code, res, _ = call("GET", shipmentsPath+"/records?filter[Product.SKU]=A2", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 1)
		code, res, _ = call("GET", shipmentsPath+"/records?filter[Product.SKU]=A1", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Empty(t, records(res.Data), "the key was changed to A2")
		// Grouping by the link finds the linked record through its key columns, after the key change too
		code, res, _ = call("POST", shipmentsPath+"/records/aggregate", map[string]interface{}{
			"group_by": []string{"Product"}, "metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.JSONEq(t, fmt.Sprintf(`[{"group": {"Product": {"id": %q}}, "values": {"count": 1}}]`, renamedID), string(res.Data))

		// With a link in place, the app refuses to change the key again, so stored links can't break
		_, err := pkSvc.Update(ctx, s, products.Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{sku.ID.String()}})
		assert.Error(t, err)

		code, res, _ = call("DELETE", productsPath+"/records/by-key?key[SKU]=A1&key[Region]=IN", nil)
		assert.Equal(t, http.StatusOK, code, res.Error)
	})

	t.Run("automations: their own messages, a failed automation", func(t *testing.T) {
		stockPath := base + "/tables/Stock"
		issue := func(res apiEnvelope) string {
			t.Helper()
			require.NotNil(t, res.Error)
			if len(res.Error.Details) > 0 && res.Error.Details[0].Issue != "" {
				return res.Error.Details[0].Issue
			}
			return res.Error.Message
		}

		// RAISE EXCEPTION: 422 with the automation's own message, naming the record
		code, res, _ := call("POST", stockPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Qty": -1, "Item": "pen"}})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		assert.Equal(t, "validation_failed", res.Error.Code)
		assert.Equal(t, "Stock can't go below zero", issue(res))

		code, res, _ = call("POST", stockPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Qty": 5, "Item": "pen"}},
			map[string]interface{}{"fields": map[string]interface{}{"Qty": -2, "Item": "ink"}},
		}})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		require.NotNil(t, res.Error.Details[0].Index)
		assert.Equal(t, 1, *res.Error.Details[0].Index, "the second record was rejected")
		assert.Equal(t, "Stock can't go below zero", issue(res))

		// A mistake in the automation: not our generic error, and no Postgres text
		code, res, _ = call("POST", stockPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Qty": 1, "Item": "broken"}})
		require.Equal(t, http.StatusInternalServerError, code, res.Error)
		assert.Equal(t, "internal_error", res.Error.Code)
		assert.Equal(t, "An automation on this table failed, so nothing was saved. Check the table's automations.", res.Error.Message)
		assert.NotContains(t, res.Error.Message, "division")

		// Updates and deletes get the automation's message too
		code, res, _ = call("POST", stockPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Qty": 150, "Item": "box"}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		boxID := record(res.Data).ID
		code, res, _ = call("PATCH", stockPath+"/records/"+boxID, map[string]interface{}{"fields": map[string]interface{}{"Qty": -5}})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		assert.Equal(t, "Stock can't go below zero", issue(res))
		code, res, _ = call("DELETE", stockPath+"/records/"+boxID, nil)
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		assert.Equal(t, "Items in stock can't be deleted", issue(res))
		code, res, _ = call("POST", stockPath+"/records/delete", map[string]interface{}{"ids": []string{boxID}})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		assert.Equal(t, "Items in stock can't be deleted", issue(res))
		code, _, _ = call("GET", stockPath+"/records/"+boxID, nil)
		assert.Equal(t, http.StatusOK, code, "the record is still there")

		// The app's own row endpoint gets the same message
		upserter, ok := tableSvc.(interface {
			UpsertRowValues(ctx context.Context, schemaName, modelID string, rowID string, values map[string]interface{}, user string) (dto.RecordResponse, error)
		})
		require.True(t, ok)
		_, err := upserter.UpsertRowValues(ctx, s, stock.Model.ID.String(), "", map[string]interface{}{stockQty.ID.String(): -3}, "")
		require.ErrorIs(t, err, app_errors.AutomationRejected)
		var detailed *app_errors.DetailedError
		require.ErrorAs(t, err, &detailed)
		assert.Equal(t, "Stock can't go below zero", detailed.Message)
	})

	t.Run("field settings: format checks on and off, decimals, time, options", func(t *testing.T) {
		contactsPath := base + "/tables/Contacts"
		issues := func(res apiEnvelope) map[string]string {
			t.Helper()
			require.NotNil(t, res.Error)
			out := map[string]string{}
			for _, d := range res.Error.Details {
				out[d.Field] = d.Issue
			}
			return out
		}

		// Checks that are on reject bad values with the app's own rules
		code, res, _ := call("POST", contactsPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Work email": "nope", "Phone": "0123", "Site": "https://Example.com", "Level": "Bronze", "Tags": []string{"vip", "old"}}})
		require.Equal(t, http.StatusUnprocessableEntity, code, res.Error)
		got := issues(res)
		assert.Equal(t, "must be a valid email address", got["Work email"])
		assert.Equal(t, "must be a valid phone number", got["Phone"])
		assert.Equal(t, "must be a valid URL", got["Site"])
		assert.Equal(t, `"Bronze" is not one of the field's options`, got["Level"])
		assert.Equal(t, `"old" is not one of the field's options`, got["Tags"])

		// Checks that are off accept any text, as in the app; decimals are rounded and 12-hour times converted
		code, res, _ = call("POST", contactsPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Work email": "asha@example.com", "Any email": "not an email", "Phone": "+91 98765 43210",
			"Site": "example.com/docs", "Any link": "see the wiki", "Score": 4.567, "Done": 33.36, "Call at": "2:15 PM",
			"Level": "Gold", "Tags": []string{"vip"}}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		f := record(res.Data).Fields
		assert.Equal(t, "not an email", f["Any email"])
		assert.Equal(t, "see the wiki", f["Any link"])
		assert.Equal(t, 4.57, f["Score"], "kept to the field's 2 decimals")
		assert.Equal(t, 33.4, f["Done"], "percent keeps 1 decimal")
		assert.Equal(t, "14:15", f["Call at"])

		// The app's own row endpoint applies the same settings
		upserter, ok := tableSvc.(interface {
			UpsertRowValues(ctx context.Context, schemaName, modelID string, rowID string, values map[string]interface{}, user string) (dto.RecordResponse, error)
		})
		require.True(t, ok)
		_, err := upserter.UpsertRowValues(ctx, s, contacts.Model.ID.String(), "", map[string]interface{}{contactLevel.ID.String(): "Bronze"}, "")
		require.ErrorIs(t, err, app_errors.InvalidFieldValue)
		var detailed *app_errors.DetailedError
		require.ErrorAs(t, err, &detailed)
		assert.Equal(t, `Level: "Bronze" is not one of the field's options`, detailed.Message)
		_, err = upserter.UpsertRowValues(ctx, s, contacts.Model.ID.String(), "", map[string]interface{}{contactTags.ID.String(): []interface{}{"vip", "old"}}, "")
		require.ErrorIs(t, err, app_errors.InvalidFieldValue)
		_, err = upserter.UpsertRowValues(ctx, s, contacts.Model.ID.String(), "", map[string]interface{}{
			contactLevel.ID.String(): "", contactTags.ID.String(): []interface{}{"new"}}, "")
		require.NoError(t, err, "an empty select and known options are fine")
	})

	t.Run("UUID primary key: auto needs no value, manual does", func(t *testing.T) {
		uuidField := func(tablePath, name string) map[string]interface{} {
			code, res, _ := call("GET", tablePath, nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			var table struct {
				Fields []map[string]interface{} `json:"fields"`
			}
			require.NoError(t, json.Unmarshal(res.Data, &table))
			for _, f := range table.Fields {
				if f["name"] == name {
					return f
				}
			}
			t.Fatalf("no field %q", name)
			return nil
		}

		// Auto: the field is read-only; a create without it gets a generated v7 UUID
		devicesPath := base + "/tables/Devices"
		assert.Equal(t, true, uuidField(devicesPath, "Device ID")["read_only"])
		code, res, _ := call("POST", devicesPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Label": "Phone"}},
			map[string]interface{}{"fields": map[string]interface{}{"Label": "Tablet"}},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		devs := records(res.Data)
		require.Len(t, devs, 2)
		for _, d := range devs {
			generated, _ := d.Fields["Device ID"].(string)
			parsed, err := uuid.Parse(generated)
			require.NoError(t, err, "a UUID is generated for %s", d.ID)
			assert.Equal(t, uuid.Version(7), parsed.Version())
		}
		assert.NotEqual(t, devs[0].Fields["Device ID"], devs[1].Fields["Device ID"])
		code, res, _ = call("POST", devicesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Device ID": uuid.NewString(), "Label": "Watch"}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "an auto UUID can't be written: %+v", res.Error)
		// The key is Device ID: a record ID (rec_…) is not a Device ID value, so it finds nothing
		recID := platform.EncodeRecordID(uuid.NewString())
		code, res, _ = call("GET", devicesPath+"/records/"+recID, nil)
		require.Equal(t, http.StatusNotFound, code, "the key is Device ID, not the record ID: %+v", res.Error)
		assert.Equal(t, fmt.Sprintf(`No record with Device ID %q.`, recID), res.Error.Message)
		// The UUID key in the path finds the record; a value that isn't a UUID finds nothing
		code, res, _ = call("GET", devicesPath+"/records/"+devs[1].Fields["Device ID"].(string), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, devs[1].ID, record(res.Data).ID)
		code, res, _ = call("GET", devicesPath+"/records/not-a-uuid", nil)
		assert.Equal(t, http.StatusNotFound, code, res.Error)

		// Manual: the field is writable and, being the primary key, required
		badgesPath := base + "/tables/Badges"
		assert.Equal(t, false, uuidField(badgesPath, "Badge ID")["read_only"])
		code, res, _ = call("POST", badgesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{"Label": "Visitor"}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "a manual UUID key must be sent: %+v", res.Error)
		code, res, _ = call("POST", badgesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Badge ID": "not-a-uuid", "Label": "Visitor"}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "an invalid UUID is rejected: %+v", res.Error)
		badgeID := uuid.NewString()
		code, res, _ = call("POST", badgesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Badge ID": badgeID, "Label": "Visitor"}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		assert.Equal(t, badgeID, record(res.Data).Fields["Badge ID"])
		code, res, _ = call("POST", badgesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{
			"Badge ID": badgeID, "Label": "Again"}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "the same manual UUID twice is a duplicate key: %+v", res.Error)
	})

	// Another subtest adds a second table named Orders, so these use the table ID
	ordersByID := base + "/tables/" + platform.EncodeUUID(platform.PrefixTable, orders.Model.ID.String())

	t.Run("formula fields are left out", func(t *testing.T) {
		code, res, _ := call("GET", ordersByID+"/records?limit=5", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		for _, r := range records(res.Data) {
			assert.NotContains(t, r.Fields, "Margin", "the stored formula value can be empty or out of date")
		}
		for _, query := range []string{"sort=Margin", "filter[Margin]=1", "select=Margin"} {
			code, res, _ = call("GET", ordersByID+"/records?"+query, nil)
			require.Equal(t, http.StatusBadRequest, code, query)
			assert.Contains(t, res.Error.Message, `"Margin" is a formula field. Formula fields aren't in the API yet`, query)
		}
		code, res, _ = call("POST", ordersByID+"/records", map[string]interface{}{"fields": map[string]interface{}{"Margin": "5"}})
		require.NotNil(t, res.Error, "a formula can't be written")
		require.Len(t, res.Error.Details, 1, res.Error)
		assert.Equal(t, "Margin", res.Error.Details[0].Field)
		assert.Contains(t, res.Error.Details[0].Issue, "formula field")
		assert.GreaterOrEqual(t, code, 400)
	})

	t.Run("expand: 100 linked records per cell, the rest keep only their id", func(t *testing.T) {
		customersTable := fmt.Sprintf(`"%s".%q`, s, customers.Model.Alias)
		rows, err := db.DB.Query(fmt.Sprintf(`INSERT INTO %s SELECT FROM generate_series(1, 101) RETURNING id`, customersTable))
		require.NoError(t, err)
		// Links are stored as key objects of the linked rows: {"id": "<uuid>"}
		var links []map[string]string
		for rows.Next() {
			var id string
			require.NoError(t, rows.Scan(&id))
			links = append(links, map[string]string{"id": id})
		}
		require.NoError(t, rows.Err())
		require.Len(t, links, 101)

		code, res, _ := call("POST", ordersByID+"/records", map[string]interface{}{"fields": map[string]interface{}{"Price": 1}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		order := record(res.Data)
		raw, _ := json.Marshal(links)
		orderID, _ := platform.DecodeRecordID(order.ID)
		exec(fmt.Sprintf(`UPDATE "%s".%q SET %s = $1::jsonb WHERE id = $2`, s, orders.Model.Alias, quoteIdent(link.ColumnName)), string(raw), orderID)

		code, res, _ = call("GET", ordersByID+"/records/"+order.ID+"?expand=Customer", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		list, _ := record(res.Data).Fields["Customer"].([]interface{})
		require.Len(t, list, 101, "every link is returned")
		for i, item := range list {
			_, expanded := item.(map[string]interface{})["fields"]
			assert.Equal(t, i < 100, expanded, "link %d", i)
		}
	})

	t.Run("expand: the linked table was deleted", func(t *testing.T) {
		notesPath := base + "/tables/Notes"
		code, res, _ := call("POST", notesPath+"/records", map[string]interface{}{"fields": map[string]interface{}{}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		code, res, _ = call("GET", notesPath+"/records?expand=Ref", nil)
		require.Equal(t, http.StatusOK, code, res.Error)

		// Deleting a table also deletes the links to it. The very next request sees it: the workspace's
		// schema_version is read on every request (G3), so there is no window where the old field is used
		require.NoError(t, tableSvc.DeleteTable(ctx, s, scratch.Model.ID.String()))
		code, res, _ = call("GET", notesPath+"/records?expand=Ref", nil)
		require.Equal(t, http.StatusBadRequest, code, "%+v", res.Error)
		assert.Contains(t, res.Error.Message, `expand: No field named "Ref".`)
		code, res, _ = call("GET", notesPath+"/records", nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.NotContains(t, records(res.Data)[0].Fields, "Ref")
	})
	t.Run("aggregate: count, sum and group", func(t *testing.T) {
		salesPath := base + "/tables/Sales"
		code, res, _ := call("POST", salesPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Region": "North", "Amount": 100, "Took": 30, "Done": true,
				"Day": "2026-11-03", "At": "2026-11-30T19:30:00Z"}},
			map[string]interface{}{"fields": map[string]interface{}{"Region": "North", "Amount": 50.5, "Took": 15, "Done": false,
				"Day": "2026-11-10", "At": "2026-11-10T08:00:00Z"}},
			map[string]interface{}{"fields": map[string]interface{}{"Region": "South", "Amount": 20, "Day": "2026-10-31",
				"At": "2026-10-15T12:00:00Z"}},
			map[string]interface{}{"fields": map[string]interface{}{}},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)

		type group struct {
			Group  map[string]interface{} `json:"group"`
			Values map[string]interface{} `json:"values"`
		}
		aggregate := func(body map[string]interface{}) ([]group, map[string]interface{}) {
			t.Helper()
			code, res, _ := call("POST", salesPath+"/records/aggregate", body)
			require.Equal(t, http.StatusOK, code, "%v: %+v", body, res.Error)
			var out []group
			require.NoError(t, json.Unmarshal(res.Data, &out), string(res.Data))
			return out, res.Meta
		}
		pairs := func(groups []group, field, metric string) [][2]interface{} {
			out := make([][2]interface{}, len(groups))
			for i, g := range groups {
				out[i] = [2]interface{}{g.Group[field], g.Values[metric]}
			}
			return out
		}

		// Count per region: empty values are their own group, last
		groups, meta := aggregate(map[string]interface{}{"group_by": []string{"Region"}, "metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		assert.Equal(t, [][2]interface{}{{"North", 2.0}, {"South", 1.0}, {nil, 1.0}}, pairs(groups, "Region", "count"))
		assert.Equal(t, false, meta["has_more"])

		// Totals without group_by: one group; duration is summed as minutes
		groups, _ = aggregate(map[string]interface{}{"metrics": []interface{}{
			map[string]interface{}{"op": "count"},
			map[string]interface{}{"op": "sum", "field": "Amount"},
			map[string]interface{}{"op": "avg", "field": "Amount"},
			map[string]interface{}{"op": "min", "field": "Amount"},
			map[string]interface{}{"op": "max", "field": "Amount"},
			map[string]interface{}{"op": "sum", "field": "Took", "as": "minutes"},
			map[string]interface{}{"op": "count_distinct", "field": "Region", "as": "regions"},
			map[string]interface{}{"op": "min", "field": "At", "as": "first"},
			map[string]interface{}{"op": "max", "field": "Day", "as": "last_day"},
		}})
		require.Len(t, groups, 1)
		v := groups[0].Values
		assert.Empty(t, groups[0].Group)
		assert.Equal(t, 4.0, v["count"])
		assert.Equal(t, 170.5, v["sum_Amount"])
		assert.InDelta(t, 56.8333, v["avg_Amount"], 0.001)
		assert.Equal(t, 20.0, v["min_Amount"])
		assert.Equal(t, 100.0, v["max_Amount"])
		assert.Equal(t, 45.0, v["minutes"])
		assert.Equal(t, 2.0, v["regions"], "empty values aren't counted")
		assert.Equal(t, "2026-10-15T12:00:00Z", v["first"], "date-times come back in UTC, as in records")
		assert.Equal(t, "2026-11-10", v["last_day"])

		// Checkbox: unchecked and never set are both false
		groups, _ = aggregate(map[string]interface{}{"group_by": []string{"Done"}, "metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		assert.Equal(t, [][2]interface{}{{false, 3.0}, {true, 1.0}}, pairs(groups, "Done", "count"))

		// Per month: 19:30 UTC on 30 November is 1 December in India
		month := map[string]interface{}{"group_by": []interface{}{map[string]interface{}{"field": "At", "by": "month"}},
			"metrics": []interface{}{map[string]interface{}{"op": "count"}}}
		groups, _ = aggregate(month)
		assert.Equal(t, [][2]interface{}{{"2026-10-01", 1.0}, {"2026-11-01", 2.0}, {nil, 1.0}}, pairs(groups, "At", "count"))
		month["timezone"] = "Asia/Kolkata"
		groups, _ = aggregate(month)
		assert.Equal(t, [][2]interface{}{{"2026-10-01", 1.0}, {"2026-11-01", 1.0}, {"2026-12-01", 1.0}, {nil, 1.0}}, pairs(groups, "At", "count"))

		// Weeks start on Monday; a date has no time zone
		groups, _ = aggregate(map[string]interface{}{"group_by": []interface{}{map[string]interface{}{"field": "Day", "by": "week"}},
			"metrics": []interface{}{map[string]interface{}{"op": "sum", "field": "Amount", "as": "total"}}})
		assert.Equal(t, [][2]interface{}{{"2026-10-26", 20.0}, {"2026-11-02", 100.0}, {"2026-11-09", 50.5}, {nil, 0.0}}, pairs(groups, "Day", "total"))

		// Records created today, grouped by the day they were created
		groups, _ = aggregate(map[string]interface{}{"group_by": []interface{}{map[string]interface{}{"field": "created_at", "by": "year"}},
			"metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		require.Len(t, groups, 1)
		assert.Equal(t, 4.0, groups[0].Values["count"])

		// The same filter as the list: where and search
		groups, _ = aggregate(map[string]interface{}{
			"where":   map[string]interface{}{"field": "Amount", "op": "gte", "value": 50},
			"search":  "nor",
			"metrics": []interface{}{map[string]interface{}{"op": "count"}, map[string]interface{}{"op": "sum", "field": "Amount"}}})
		assert.Equal(t, 2.0, groups[0].Values["count"])
		assert.Equal(t, 150.5, groups[0].Values["sum_Amount"])

		// Nothing matches: count and sum are 0, avg is null
		groups, _ = aggregate(map[string]interface{}{"where": map[string]interface{}{"field": "Amount", "op": "gt", "value": 1000},
			"metrics": []interface{}{map[string]interface{}{"op": "count"}, map[string]interface{}{"op": "sum", "field": "Amount"},
				map[string]interface{}{"op": "avg", "field": "Amount"}}})
		require.Len(t, groups, 1)
		assert.Equal(t, 0.0, groups[0].Values["count"])
		assert.Equal(t, 0.0, groups[0].Values["sum_Amount"])
		assert.Nil(t, groups[0].Values["avg_Amount"])

		// Top 1 by total, with has_more
		groups, meta = aggregate(map[string]interface{}{"group_by": []string{"Region"},
			"metrics": []interface{}{map[string]interface{}{"op": "sum", "field": "Amount", "as": "total"}}, "sort": "-total", "limit": 1})
		assert.Equal(t, [][2]interface{}{{"North", 150.5}}, pairs(groups, "Region", "total"))
		assert.Equal(t, true, meta["has_more"])
		assert.Nil(t, meta["next_cursor"])

		// QUERY works too; URL options are refused
		code, res, _ = call("QUERY", salesPath+"/records/aggregate", map[string]interface{}{"metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		code, res, _ = call("POST", salesPath+"/records/aggregate?filter[Region]=North", map[string]interface{}{"metrics": []interface{}{map[string]interface{}{"op": "count"}}})
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "POST /records/aggregate reads its options from the body")
	})

	t.Run("aggregate: group by link, multi-select and lookup", func(t *testing.T) {
		repsPath, dealsPath := base+"/tables/Reps", base+"/tables/Deals"
		// Asha and Chen are in the North; Chen's Active was never set
		code, res, _ := call("POST", repsPath+"/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{repTitle.Title: "Asha", "Region": "North", "Active": true}},
			map[string]interface{}{"fields": map[string]interface{}{repTitle.Title: "Ben", "Region": "South", "Active": false}},
			map[string]interface{}{"fields": map[string]interface{}{repTitle.Title: "Chen", "Region": "North"}},
		}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		rep := records(res.Data)
		asha, ben, chen := rep[0].ID, rep[1].ID, rep[2].ID
		// Deal 2 has two reps, both in the North
		for _, f := range []map[string]interface{}{
			{"Amount": 100, "Labels": []string{"red"}, "Rep": []string{asha}},
			{"Amount": 50, "Labels": []string{"red", "blue"}, "Rep": []string{asha, chen}},
			{"Amount": 20, "Rep": []string{ben}},
			{"Amount": 5},
		} {
			code, res, _ := call("POST", dealsPath+"/records", map[string]interface{}{"fields": f})
			require.Equal(t, http.StatusCreated, code, res.Error)
		}

		type group struct {
			Group  map[string]interface{} `json:"group"`
			Values map[string]interface{} `json:"values"`
		}
		aggregate := func(body map[string]interface{}) []group {
			t.Helper()
			code, res, _ := call("POST", dealsPath+"/records/aggregate", body)
			require.Equal(t, http.StatusOK, code, "%v: %+v", body, res.Error)
			var out []group
			require.NoError(t, json.Unmarshal(res.Data, &out), string(res.Data))
			return out
		}
		pairs := func(groups []group, field, metric string) [][2]interface{} {
			out := make([][2]interface{}, len(groups))
			for i, g := range groups {
				out[i] = [2]interface{}{g.Group[field], g.Values[metric]}
			}
			return out
		}
		repOf := func(id string) map[string]interface{} { return map[string]interface{}{"id": id} }
		total := []interface{}{map[string]interface{}{"op": "sum", "field": "Amount", "as": "total"}}
		count := []interface{}{map[string]interface{}{"op": "count"}}

		// Per rep: deal 2 counts for both Asha and Chen; no rep is the empty group
		groups := aggregate(map[string]interface{}{"group_by": []string{"Rep"}, "metrics": total, "sort": []string{"-total"}})
		assert.Equal(t, [][2]interface{}{{repOf(asha), 150.0}, {repOf(chen), 50.0}, {repOf(ben), 20.0}, {nil, 5.0}},
			pairs(groups, "Rep", "total"))

		// Per label: deal 2 is in both; deals without labels are the empty group
		groups = aggregate(map[string]interface{}{"group_by": []string{"Labels"}, "metrics": count})
		assert.Equal(t, [][2]interface{}{{"blue", 1.0}, {"red", 2.0}, {nil, 2.0}}, pairs(groups, "Labels", "count"))

		// Per rep region (a lookup): deal 2 counts once for the North, though both its reps are there
		groups = aggregate(map[string]interface{}{"group_by": []string{"Rep region"}, "metrics": total})
		assert.Equal(t, [][2]interface{}{{"North", 150.0}, {"South", 20.0}, {nil, 5.0}}, pairs(groups, "Rep region", "total"))

		// A checkbox lookup: a rep's unset Active is false; a deal without a rep has no value
		groups = aggregate(map[string]interface{}{"group_by": []string{"Rep active"}, "metrics": count})
		assert.Equal(t, [][2]interface{}{{false, 2.0}, {true, 2.0}, {nil, 1.0}}, pairs(groups, "Rep active", "count"))

		// A link and a lookup through it, with the list filter
		groups = aggregate(map[string]interface{}{"group_by": []string{"Rep", "Rep region"}, "metrics": count,
			"where": map[string]interface{}{"field": "Amount", "op": "gte", "value": 50}})
		got := map[string]interface{}{}
		for _, g := range groups {
			id, _ := g.Group["Rep"].(map[string]interface{})["id"].(string)
			got[id+"/"+fmt.Sprint(g.Group["Rep region"])] = g.Values["count"]
		}
		assert.Equal(t, map[string]interface{}{asha + "/North": 2.0, chen + "/North": 1.0}, got)

		// Two lists in one request, and lists in metrics, are refused
		code, res, _ = call("POST", dealsPath+"/records/aggregate", map[string]interface{}{"group_by": []string{"Rep", "Labels"}, "metrics": count})
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "one link or multi-select field per request")
		code, res, _ = call("POST", dealsPath+"/records/aggregate", map[string]interface{}{
			"metrics": []interface{}{map[string]interface{}{"op": "count_distinct", "field": "Rep region"}}})
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "can be used in group_by, not in metrics")

		// A deleted rep: deal 3 has no rep left, so it joins the empty group
		code, res, _ = call("DELETE", repsPath+"/records/"+ben, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		groups = aggregate(map[string]interface{}{"group_by": []string{"Rep"}, "metrics": count})
		assert.Equal(t, [][2]interface{}{{repOf(asha), 2.0}, {repOf(chen), 1.0}, {nil, 2.0}}, pairs(groups, "Rep", "count"))
	})

	// The deals and reps of the subtest above: deal 100 → Asha (North, active); 50 → Asha and Chen (North, Active
	// never set); 20 → nobody (Ben was deleted); 5 → nobody
	t.Run("filter by a linked field or a lookup, and count", func(t *testing.T) {
		dealsPath := base + "/tables/Deals"
		amounts := func(method, path string, body interface{}) ([]float64, map[string]interface{}) {
			t.Helper()
			code, res, _ := call(method, path, body)
			require.Equal(t, http.StatusOK, code, "%s: %+v", path, res.Error)
			out := []float64{}
			for _, rec := range records(res.Data) {
				out = append(out, rec.Fields["Amount"].(float64))
			}
			return out, res.Meta
		}
		list := func(query string) []float64 {
			t.Helper()
			got, _ := amounts("GET", dealsPath+"/records?sort=Amount&"+query, nil)
			return got
		}

		// G6: deals with a rep in the North, named through the link or by the lookup
		assert.Equal(t, []float64{50, 100}, list("filter[Rep.Region]=North"))
		assert.Equal(t, []float64{50, 100}, list(url.PathEscape("filter[Rep region]")+"=North"))
		assert.Empty(t, list("filter[Rep.Region]=South"), "Ben was deleted")
		// A checkbox in the linked records: unchecked includes never set
		assert.Equal(t, []float64{50, 100}, list("filter[Rep.Active]=true"))
		assert.Equal(t, []float64{50}, list("filter[Rep.Active]=false"))
		// none: no rep in the North, which includes deals with no rep
		where := url.QueryEscape(`{"match": "none", "conditions": [{"field": "Rep.Region", "value": "North"}]}`)
		assert.Equal(t, []float64{5, 20}, list("where="+where))
		// The same filter in aggregate
		code, res, _ := call("POST", dealsPath+"/records/aggregate", map[string]interface{}{
			"where":   map[string]interface{}{"field": "Rep region", "value": "North"},
			"metrics": []interface{}{map[string]interface{}{"op": "sum", "field": "Amount", "as": "total"}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Contains(t, string(res.Data), `"total":150`)
		code, res, _ = call("GET", dealsPath+"/records?filter[Rep.Regon]=North", nil)
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, `Did you mean "Region"?`)

		// G5: count=true adds meta.total, every page of the filter, not only this one
		got, meta := amounts("GET", dealsPath+"/records?sort=Amount&limit=1&count=true&filter[Rep.Region]=North", nil)
		assert.Equal(t, []float64{50}, got)
		assert.Equal(t, 2.0, meta["total"])
		next, _ := meta["next_cursor"].(string)
		require.NotEmpty(t, next)
		got, meta = amounts("GET", dealsPath+"/records?sort=Amount&limit=1&count=true&filter[Rep.Region]=North&cursor="+url.QueryEscape(next), nil)
		assert.Equal(t, []float64{100}, got)
		assert.Equal(t, 2.0, meta["total"], "the same total on the next page")
		_, meta = amounts("GET", dealsPath+"/records", nil)
		assert.NotContains(t, meta, "total", "only when asked")
		_, meta = amounts("POST", dealsPath+"/records/query", map[string]interface{}{"count": true, "limit": 1})
		assert.Equal(t, 4.0, meta["total"])
		code, res, _ = call("GET", dealsPath+"/records?count=yes", nil)
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, res.Error.Message, "count must be true or false.")
	})

	t.Run("keyset paging: every record once, while records are added and deleted", func(t *testing.T) {
		pagesPath := base + "/tables/Pages"
		pagesTable := fmt.Sprintf(`"%s".%q`, s, pages.Model.Alias)
		create := func(fields ...map[string]interface{}) []string {
			t.Helper()
			in := make([]interface{}, len(fields))
			for i, f := range fields {
				in[i] = map[string]interface{}{"fields": f}
			}
			code, res, _ := call("POST", pagesPath+"/records", map[string]interface{}{"records": in})
			require.Equal(t, http.StatusCreated, code, res.Error)
			var ids []string
			for _, rec := range records(res.Data) {
				ids = append(ids, rec.ID)
			}
			return ids
		}
		deleteRecord := func(id string) {
			t.Helper()
			exec(fmt.Sprintf(`DELETE FROM %s WHERE id = $1`, pagesTable), strings.TrimPrefix(id, "rec_"))
		}
		// Prices sorted: 10, 20, 20, 20, 30, 40, 40, 50, empty, empty; pages of 3 split the 20s
		prices := []interface{}{20, nil, 40, 10, 20, 50, nil, 30, 40, 20}
		in := make([]map[string]interface{}, len(prices))
		for i, p := range prices {
			in[i] = map[string]interface{}{"Title": fmt.Sprintf("P%02d", i)}
			if p != nil {
				in[i]["Price"] = p
			}
		}
		create(in...)

		// Every page of a query, with between(page) run after each page but the last
		walk := func(query string, between func(page int)) []string {
			t.Helper()
			var ids []string
			path := pagesPath + "/records?limit=3&" + query
			for page := 0; ; page++ {
				require.Less(t, page, 20)
				code, res, _ := call("GET", path, nil)
				require.Equal(t, http.StatusOK, code, "%s: %+v", path, res.Error)
				for _, rec := range records(res.Data) {
					ids = append(ids, rec.ID)
				}
				next, _ := res.Meta["next_cursor"].(string)
				if next == "" {
					assert.Equal(t, false, res.Meta["has_more"])
					return ids
				}
				if between != nil {
					between(page)
				}
				path = pagesPath + "/records?limit=3&" + query + "&cursor=" + url.QueryEscape(next)
			}
		}
		// The whole query in one page, for comparison
		all := func(query string) []string {
			t.Helper()
			code, res, _ := call("GET", pagesPath+"/records?limit=200&"+query, nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			var ids []string
			for _, rec := range records(res.Data) {
				ids = append(ids, rec.ID)
			}
			return ids
		}
		titles := func(query string) []string {
			t.Helper()
			code, res, _ := call("GET", pagesPath+"/records?limit=200&"+query, nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			var out []string
			for _, rec := range records(res.Data) {
				out = append(out, fmt.Sprint(rec.Fields["Title"]))
			}
			return out
		}

		// Same records in the same order as one big page, for each sort; empty prices last ascending, first descending
		for _, sort := range []string{"", "sort=Price", "sort=-Price", "sort=-Price,Title", "sort=Price,-Title", "sort=-id", "sort=Title"} {
			assert.Equal(t, all(sort), walk(sort, nil), sort)
		}
		assert.Equal(t, []string{"P03", "P00", "P04", "P09", "P07", "P02", "P08", "P05", "P01", "P06"}, titles("sort=Price"))
		assert.Equal(t, []string{"P01", "P06", "P05", "P02", "P08", "P07", "P00", "P04", "P09", "P03"}, titles("sort=-Price"))

		// A record seen on page 1 is deleted: with "skip N records" the next page would miss one
		before := all("sort=Price")
		got := walk("sort=Price", func(page int) {
			if page == 0 {
				deleteRecord(before[0])
			}
		})
		assert.Equal(t, before, got, "nothing missed")

		// A record is added before the bookmark: with "skip N records" the next page would repeat one
		before = all("sort=Price")
		got = walk("sort=Price", func(page int) {
			if page == 0 {
				create(map[string]interface{}{"Title": "Cheap", "Price": 1})
			}
		})
		assert.Equal(t, before, got, "no duplicates; the new record sorts before the bookmark")
		// One added after the bookmark is seen, one deleted after it isn't
		before = all("sort=-Price")
		var late []string
		got = walk("sort=-Price", func(page int) {
			if page == 0 {
				late = create(map[string]interface{}{"Title": "Late"}) // empty price: first when descending, so before the bookmark
				late = append(late, create(map[string]interface{}{"Title": "Low", "Price": 2})...)
				deleteRecord(before[len(before)-1])
			}
		})
		// Low (2) takes the place of the deleted last record (Cheap, 1); Late isn't seen
		want := append(append([]string{}, before[:len(before)-1]...), late[1])
		assert.Equal(t, want, got)

		// Date-times apart by microseconds, one shared: each record once
		exec(fmt.Sprintf(`UPDATE %s SET %s = TIMESTAMP '2026-11-03 10:15:00' + (abs(hashtext(id::text)) %% 4) * INTERVAL '1 microsecond'`,
			pagesTable, quoteIdent(pagesAt.ColumnName)))
		for _, sort := range []string{"sort=At", "sort=-At"} {
			assert.Equal(t, all(sort), walk(sort, nil), sort)
		}

		// POST, QUERY and GET carry on each other's cursors
		body := map[string]interface{}{"sort": []interface{}{"-Price", "Title"}, "limit": 4}
		code, res, _ := call("POST", pagesPath+"/records/query", body)
		require.Equal(t, http.StatusOK, code, res.Error)
		next, _ := res.Meta["next_cursor"].(string)
		require.NotEmpty(t, next)
		body["cursor"] = next
		code, res, _ = call("QUERY", pagesPath+"/records/query", body)
		require.Equal(t, http.StatusOK, code, res.Error)
		var fromQuery []string
		for _, rec := range records(res.Data) {
			fromQuery = append(fromQuery, rec.ID)
		}
		assert.Equal(t, all("sort=-Price,Title")[4:8], fromQuery)
		code, res, _ = call("GET", pagesPath+"/records?sort=-Price,Title&limit=4&cursor="+url.QueryEscape(next), nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Len(t, records(res.Data), 4)

		// An old "skip N records" cursor from before the deploy still works, and hands out a new cursor
		raw, err := base64.RawURLEncoding.DecodeString(next)
		require.NoError(t, err)
		var c struct {
			V int             `json:"v"`
			K json.RawMessage `json:"k"`
			H string          `json:"h"`
		}
		require.NoError(t, json.Unmarshal(raw, &c))
		assert.Equal(t, 2, c.V)
		old := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"o":4,"h":%q}`, c.H)))
		code, res, _ = call("GET", pagesPath+"/records?sort=-Price,Title&limit=4&cursor="+old, nil)
		require.Equal(t, http.StatusOK, code, res.Error)
		var fromOld []string
		for _, rec := range records(res.Data) {
			fromOld = append(fromOld, rec.ID)
		}
		assert.Equal(t, fromQuery, fromOld)
		next, _ = res.Meta["next_cursor"].(string)
		raw, _ = base64.RawURLEncoding.DecodeString(next)
		require.NoError(t, json.Unmarshal(raw, &c))
		assert.Equal(t, 2, c.V, "the next page uses the new cursor")

		// An edited cursor whose value doesn't suit the column: 400, not 500
		forged := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":2,"k":["abc","Title",3],"h":%q}`, c.H)))
		code, res, _ = call("GET", pagesPath+"/records?sort=-Price,Title&limit=4&cursor="+forged, nil)
		assert.Equal(t, http.StatusBadRequest, code)
		require.NotNil(t, res.Error)
		assert.Contains(t, res.Error.Message, "cursor is not valid")
	})

	t.Run("records and their links are saved together, also in bulk", func(t *testing.T) {
		dealsPath, repsPath := base+"/tables/Deals/records", base+"/tables/Reps/records"
		fieldsOf := func(kv ...interface{}) map[string]interface{} {
			f := map[string]interface{}{}
			for i := 0; i+1 < len(kv); i += 2 {
				f[kv[i].(string)] = kv[i+1]
			}
			return map[string]interface{}{"fields": f}
		}
		many := func(records ...map[string]interface{}) map[string]interface{} {
			return map[string]interface{}{"records": records}
		}
		count := func(path string) int {
			_, res, _ := call("GET", path+"?count=true&limit=1", nil)
			return int(res.Meta["total"].(float64))
		}
		linkedIDs := func(rec apiRecord, field string) []string {
			ids := []string{}
			for _, item := range rec.Fields[field].([]interface{}) {
				ids = append(ids, item.(map[string]interface{})["id"].(string))
			}
			return ids
		}
		code, res, _ := call("POST", repsPath, many(fieldsOf("Title", "R1"), fieldsOf("Title", "R2")))
		require.Equal(t, http.StatusCreated, code, res.Error)
		rep := records(res.Data)

		code, res, _ = call("POST", dealsPath, many(fieldsOf("Amount", 1, "Rep", []string{rep[0].ID}), fieldsOf("Amount", 2, "Rep", []string{rep[0].ID, rep[1].ID}), fieldsOf("Amount", 3)))
		require.Equal(t, http.StatusCreated, code, res.Error)
		made := records(res.Data)
		assert.Equal(t, []string{rep[0].ID}, linkedIDs(made[0], "Rep"))
		assert.Equal(t, []string{rep[0].ID, rep[1].ID}, linkedIDs(made[1], "Rep"))
		assert.Empty(t, linkedIDs(made[2], "Rep"))

		code, res, _ = call("PATCH", dealsPath, many(
			map[string]interface{}{"id": made[0].ID, "fields": map[string]interface{}{"Rep": []string{}}},
			map[string]interface{}{"id": made[1].ID, "fields": map[string]interface{}{"Rep": []string{rep[1].ID}, "Amount": 20}},
		))
		require.Equal(t, http.StatusOK, code, res.Error)
		changed := records(res.Data)
		assert.Empty(t, linkedIDs(changed[0], "Rep"))
		assert.Equal(t, []string{rep[1].ID}, linkedIDs(changed[1], "Rep"))
		assert.Equal(t, float64(20), changed[1].Fields["Amount"])

		// The database refuses a link: the records of the request aren't saved either
		repsTable := fmt.Sprintf(`"%s".%q`, s, reps.Model.Alias)
		exec(fmt.Sprintf(`CREATE FUNCTION "%s".no_links() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'This rep is locked'; END $$ LANGUAGE plpgsql`, s))
		exec(fmt.Sprintf(`CREATE TRIGGER no_links BEFORE UPDATE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".no_links()`, repsTable, s))
		before := count(dealsPath)
		code, res, _ = call("POST", dealsPath, fieldsOf("Amount", 5, "Rep", []string{rep[0].ID}))
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Contains(t, res.Error.Message+res.Error.Details[0].Issue, "This rep is locked")
		code, _, _ = call("POST", dealsPath, many(fieldsOf("Amount", 6), fieldsOf("Amount", 7, "Rep", []string{rep[0].ID})))
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, before, count(dealsPath), "nothing was saved")
		code, _, _ = call("PATCH", dealsPath+"/"+made[2].ID, fieldsOf("Amount", 33, "Rep", []string{rep[0].ID}))
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		_, res, _ = call("GET", dealsPath+"/"+made[2].ID, nil)
		assert.Equal(t, float64(3), record(res.Data).Fields["Amount"], "the change is undone")
		exec(fmt.Sprintf(`DROP TRIGGER no_links ON %s`, repsTable))
	})

	t.Run("links need read access to the linked table, and retry keys belong to one user", func(t *testing.T) {
		dealsPath, repsPath := base+"/tables/Deals/records", base+"/tables/Reps/records"
		createDeal, updateDeal := " POST /tables/"+deals.Model.Alias+"/records", " PATCH /tables/"+deals.Model.Alias+"/records/record"
		createRep, readReps := " POST /tables/"+reps.Model.Alias+"/records", " GET /tables/"+reps.Model.Alias+"/records"
		access.allow, access.own, access.users = map[string]bool{}, map[string]string{}, map[string]string{}
		defer func() { access.allow, access.own, access.users = nil, nil, nil }()
		for _, who := range []string{"ann", "bob"} {
			for _, c := range []string{createDeal, updateDeal, createRep} {
				access.allow[who+c], access.users[who+c] = true, "u-"+who
			}
		}
		as := func(who, method, path string, body interface{}, headers ...string) (int, apiEnvelope, http.Header) {
			return call(method, path, body, append([]string{"X-Api-Key", publicKey, "Authorization", "Bearer " + who}, headers...)...)
		}
		newRep := func(who string) string {
			code, res, _ := as(who, "POST", repsPath, map[string]interface{}{"fields": map[string]interface{}{"Title": who}})
			require.Equal(t, http.StatusCreated, code, res.Error)
			return record(res.Data).ID
		}
		anns, bobs := newRep("ann"), newRep("bob")
		deal := func(ids ...string) map[string]interface{} {
			return map[string]interface{}{"fields": map[string]interface{}{"Rep": ids}}
		}

		for _, id := range []string{anns, "rec_0190f1a2b3c47d4e8f50123456789a99"} {
			code, res, _ := as("ann", "POST", dealsPath, deal(id))
			assert.Equal(t, http.StatusForbidden, code, "the same answer for a record that exists and one that doesn't")
			assert.Equal(t, "forbidden", res.Error.Code)
		}
		access.own["ann"+readReps] = "u-ann"
		code, res, _ := as("ann", "POST", dealsPath, deal(bobs))
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "no record with this ID in the linked table", res.Error.Details[0].Issue)
		code, res, _ = as("ann", "POST", dealsPath, deal(anns))
		require.Equal(t, http.StatusCreated, code, res.Error)
		mine := record(res.Data).ID

		// A link someone else made may stay when the user sends the list back
		code, res, _ = call("PATCH", dealsPath+"/"+mine, deal(anns, bobs))
		require.Equal(t, http.StatusOK, code, res.Error)
		code, res, _ = as("ann", "PATCH", dealsPath+"/"+mine, deal(bobs, anns))
		assert.Equal(t, http.StatusOK, code, res.Error)

		body := map[string]interface{}{"fields": map[string]interface{}{"Amount": 77}}
		_, first, _ := as("ann", "POST", dealsPath, body, "Idempotency-Key", "create")
		_, again, _ := as("ann", "POST", dealsPath, body, "Idempotency-Key", "create")
		_, other, h := as("bob", "POST", dealsPath, body, "Idempotency-Key", "create")
		assert.Equal(t, record(first.Data).ID, record(again.Data).ID)
		assert.NotEqual(t, record(first.Data).ID, record(other.Data).ID)
		assert.Empty(t, h.Get("Idempotent-Replayed"))
	})

	t.Run("someone else changed the record, and adding to a number", func(t *testing.T) {
		path := base + "/tables/Tasks/records"
		task := func(fields map[string]interface{}) apiRecord {
			code, res, _ := call("POST", path, map[string]interface{}{"fields": fields})
			require.Equal(t, http.StatusCreated, code, res.Error)
			return record(res.Data)
		}
		a, b := task(map[string]interface{}{"Hours": 10, "Cost": 1.5}), task(map[string]interface{}{"Hours": 1})
		change := func(id string, body map[string]interface{}) (int, apiEnvelope) {
			code, res, _ := call("PATCH", path+"/"+id, body)
			return code, res
		}
		hours := func(v interface{}) map[string]interface{} { return map[string]interface{}{"Hours": v} }

		code, res := change(a.ID, map[string]interface{}{"fields": hours(9), "if_updated_at": a.UpdatedAt})
		require.Equal(t, http.StatusOK, code, res.Error)
		code, res = change(a.ID, map[string]interface{}{"fields": hours(8), "if_updated_at": a.UpdatedAt})
		require.Equal(t, http.StatusConflict, code)
		assert.Equal(t, "record_changed", res.Error.Code)
		code, res = change(a.ID, map[string]interface{}{"fields": hours(8), "if_updated_at": "yesterday"})
		assert.Equal(t, http.StatusBadRequest, code)
		code, res = change("rec_0190f1a2b3c47d4e8f50123456789a99", map[string]interface{}{"fields": hours(8), "if_updated_at": a.UpdatedAt})
		assert.Equal(t, http.StatusNotFound, code)

		// In bulk one changed record stops them all
		code, res, _ = call("PATCH", path, map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": b.ID, "fields": hours(100), "if_updated_at": b.UpdatedAt},
			map[string]interface{}{"id": a.ID, "fields": hours(100), "if_updated_at": a.UpdatedAt},
		}})
		require.Equal(t, http.StatusConflict, code)
		assert.Equal(t, a.ID, res.Error.Details[0].ID)
		_, res, _ = call("GET", path+"/"+b.ID, nil)
		assert.Equal(t, float64(1), record(res.Data).Fields["Hours"])

		// Many at the same time: every one counts
		var wg sync.WaitGroup
		for range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				raw := strings.NewReader(`{"fields": {"Hours": {"add": -1}, "Cost": {"add": 0.25}}}`)
				req := httptest.NewRequest("PATCH", path+"/"+a.ID, raw)
				req.Header.Set("X-Api-Key", secretKey)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			}()
		}
		wg.Wait()
		_, res, _ = call("GET", path+"/"+a.ID, nil)
		assert.Equal(t, float64(-1), record(res.Data).Fields["Hours"])
		assert.Equal(t, 4.0, record(res.Data).Fields["Cost"])
		code, res = change(b.ID, map[string]interface{}{"fields": map[string]interface{}{"Cost": map[string]interface{}{"add": 2}}})
		require.Equal(t, http.StatusOK, code, res.Error)
		assert.Equal(t, 2.0, record(res.Data).Fields["Cost"], "an empty number counts as 0")

		for name, value := range map[string]interface{}{"a text": map[string]interface{}{"add": "1"}, "a fraction": map[string]interface{}{"add": 1.5},
			"another key": map[string]interface{}{"add": 1, "x": 1}, "too large": map[string]interface{}{"add": 2147483647}} {
			code, res = change(b.ID, map[string]interface{}{"fields": hours(value)})
			assert.Equal(t, http.StatusUnprocessableEntity, code, name)
		}
		code, _, _ = call("POST", path, map[string]interface{}{"fields": hours(map[string]interface{}{"add": 1})})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "a new record has no number to add to")
	})

	t.Run("people and owners", func(t *testing.T) {
		access.people = map[string]platform.Person{
			"sb-1":         {ID: "sb-1", Type: platform.PersonSereniBase, Name: "Asha"},
			"app_user:a-1": {ID: "a-1", Type: platform.PersonApp, Name: "Ben"},
		}
		defer func() { access.people = nil }()
		addColumn(deals, "Closer", "user", map[string]interface{}{"allowMultiple": true, "userSource": "both"})
		addColumn(deals, "Staff", "user", nil)
		dealsPath := base + "/tables/Deals/records"
		type person struct {
			ID   string  `json:"id"`
			Type string  `json:"type"`
			Name *string `json:"name"`
		}
		var made struct {
			ID        string `json:"id"`
			CreatedBy person `json:"created_by"`
			Owner     string `json:"owner"`
			Fields    struct {
				Closer []person `json:"Closer"`
			} `json:"fields"`
		}
		code, res, _ := call("POST", dealsPath, map[string]interface{}{"owner": "a-1", "fields": map[string]interface{}{
			"Closer": []interface{}{"sb-1", map[string]interface{}{"id": "a-1", "type": "app_user"}}}})
		require.Equal(t, http.StatusCreated, code, res.Error)
		require.NoError(t, json.Unmarshal(res.Data, &made))
		assert.Equal(t, person{ID: "key-secret", Type: "api_key"}, made.CreatedBy)
		assert.Equal(t, "a-1", made.Owner)
		require.Len(t, made.Fields.Closer, 2)
		assert.Equal(t, "Asha", *made.Fields.Closer[0].Name)
		assert.Equal(t, "app_user", made.Fields.Closer[1].Type)

		for filter, want := range map[string]int{"a-1": 1, "sb-1": 1, "a-2": 0} {
			code, res, _ = call("GET", dealsPath+"?filter[Closer][contains]="+filter, nil)
			require.Equal(t, http.StatusOK, code, res.Error)
			assert.Len(t, records(res.Data), want, filter)
		}

		code, res, _ = call("POST", dealsPath, map[string]interface{}{"fields": map[string]interface{}{
			"Staff": map[string]interface{}{"id": "a-1", "type": "app_user"}}})
		assert.Equal(t, http.StatusUnprocessableEntity, code, "the field takes SereniBase users only")
		require.NotNil(t, res.Error)

		// The dashboard reads and changes the owner by row key
		table, rowKey := deals.Model.ID.String(), uuid.MustParse(strings.TrimPrefix(made.ID, "rec_")).String()
		owner, err := api.RecordOwner(ctx, baseID, table, rowKey)
		require.NoError(t, err)
		assert.Equal(t, "a-1", owner)
		assert.Error(t, api.AssignOwner(ctx, baseID, table, []string{rowKey}, "nobody"))
		assert.Error(t, api.AssignOwner(ctx, baseID, table, []string{rowKey, uuid.NewString()}, ""), "all records or none")
		owner, _ = api.RecordOwner(ctx, baseID, table, rowKey)
		assert.Equal(t, "a-1", owner, "a refused change leaves the owner")
		require.NoError(t, api.AssignOwner(ctx, baseID, table, []string{rowKey}, ""))
		owner, err = api.RecordOwner(ctx, baseID, table, rowKey)
		require.NoError(t, err)
		assert.Empty(t, owner)
		_, err = api.RecordOwner(ctx, baseID, table, "999999")
		assert.Error(t, err)
		_, err = api.RecordOwner(ctx, uuid.NewString(), table, rowKey)
		assert.Error(t, err, "a table of another base")

		// Reading the owner of a table that never had one doesn't change the table
		owner, err = api.RecordOwner(ctx, baseID, companies.Model.ID.String(), "1")
		require.NoError(t, err)
		assert.Empty(t, owner)
	})
}
