package platform_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	specURL  = "/api/v1/" + mockBS + "/openapi.json"
	mockTID  = "tbl_33333333333333333333333333333333"
	ordersAt = "/tables/Orders"
)

// expectLinkLookups expects the reads of Customer's linked table and its fields, for the link objects' lookups.
// The spec reads the linked table's primary key once (expectLinkTarget), for its fields; it addresses no record.
func (m *mockAPI) expectLinkLookups() {
	m.expectLinkTarget()
	m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTargetID).WillReturnRows(
		sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"}).
			AddRow("bbbbbbbb-0000-0000-0000-000000000003", "Email", "email_x", "email", "", "{}", false, 1))
}

func getSpec(t *testing.T, m *mockAPI, url string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	w, _ := m.do("GET", url, nil)
	var spec map[string]interface{}
	if w.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &spec), w.Body.String())
	}
	return w, spec
}

// obj walks nested objects of a decoded spec
func obj(t *testing.T, v interface{}, keys ...string) map[string]interface{} {
	t.Helper()
	for _, k := range keys {
		m, ok := v.(map[string]interface{})
		require.True(t, ok, "no object at %q", k)
		v = m[k]
	}
	m, ok := v.(map[string]interface{})
	require.True(t, ok, "not an object: %v", keys)
	return m
}

func TestOpenAPISpecDescribesTheTables(t *testing.T) {
	m := newMockAPI(t, 600)
	m.expectSchema(lookupColumn("aaaaaaaa-0000-0000-0000-000000000010", "Customer email", "bbbbbbbb-0000-0000-0000-000000000003"))
	m.expectLinkLookups()

	w, spec := getSpec(t, m, specURL)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, m.mock.ExpectationsWereMet())
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

	// A valid OpenAPI document
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(w.Body.Bytes())
	require.NoError(t, err)
	require.NoError(t, doc.Validate(context.Background()))

	assert.Equal(t, []interface{}{map[string]interface{}{"url": "http://example.com/api/v1/" + mockBS}}, spec["servers"])
	paths := obj(t, spec, "paths")
	for _, p := range []string{ordersAt + "/records", ordersAt + "/records/{record}", ordersAt + "/records/delete"} {
		assert.Contains(t, paths, p)
	}
	assert.NotContains(t, paths, "/tables/{table}/records", "the generic records paths give way to the tables'")

	// Reading tables and columns needs no base management, so it is listed; changing them is not
	for _, p := range []string{"/tables", "/tables/{table}", "/tables/{table}/columns"} {
		require.Contains(t, paths, p)
		assert.Contains(t, obj(t, paths, p), "get", p)
		assert.NotContains(t, obj(t, paths, p), "post", p)
	}
	// App login is in every base's docs
	for _, p := range []string{"/auth/signup", "/auth/login", "/auth/refresh", "/auth/logout", "/auth/userinfo", "/auth/user-profile",
		"/auth/forgot-password", "/auth/resend-verification", "/auth/password", "/auth/verify-email", "/auth/profile", "/auth/change-password", "/auth/permissions"} {
		assert.Contains(t, paths, p)
	}
	assert.Equal(t, []interface{}{"App login"}, obj(t, paths, "/auth/login", "post")["tags"])
	assert.Contains(t, obj(t, spec, "components", "securitySchemes"), "ApiKey")
	assert.Contains(t, obj(t, spec, "components", "securitySchemes"), "UserToken")

	list := obj(t, paths, ordersAt+"/records", "get")
	assert.Equal(t, "listRecords_"+mockTID, list["operationId"])
	assert.Equal(t, []interface{}{"Orders"}, list["tags"])
	assert.Empty(t, obj(t, paths, ordersAt+"/records")["parameters"], "no base or table parameters")

	schemas := obj(t, spec, "components", "schemas")
	fields := obj(t, schemas, "Fields_"+mockTID, "properties")
	assert.Equal(t, map[string]interface{}{"type": "string", "nullable": true, "enum": []interface{}{"Open", "Done"},
		"description": "single_select field, fld_aaaaaaaa000000000000000000000005."}, fields["Status"])
	assert.Equal(t, []interface{}{"red", "blue"}, obj(t, fields, "Tags", "items")["enum"])
	assert.Equal(t, "number", obj(t, fields, "Price")["type"])
	assert.NotContains(t, obj(t, fields, "Files"), "readOnly")
	assert.Contains(t, fields, "fld_aaaaaaaa00000000000000000000000d", "fields sharing a name are keyed by ID")
	assert.NotContains(t, fields, "Customer email", "lookups live in the link objects")
	assert.NotContains(t, fields, "Go", "buttons are not data")

	linkRef := "LinkRef_" + mockTID + "_fld_aaaaaaaa00000000000000000000000c"
	assert.Equal(t, "#/components/schemas/"+linkRef, obj(t, fields, "Customer", "items")["$ref"])
	assert.Equal(t, "email", obj(t, schemas, linkRef, "properties", "Email")["format"])

	write := obj(t, schemas, "FieldsWrite_"+mockTID, "properties")
	assert.Contains(t, obj(t, write, "Files", "items"), "oneOf")
	assert.Contains(t, obj(t, write, "Customer", "items"), "oneOf")
	assert.Contains(t, obj(t, schemas, "FieldsUpdate_"+mockTID, "properties"), "Customer", "links can be written in bulk")

	// Reading it again is cached: only the base lookup every request makes, and the ETag answers 304
	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag)
	m.expectBase()
	req := httptest.NewRequest("GET", specURL, nil)
	req.Header.Set("If-None-Match", etag)
	w = httptest.NewRecorder()
	m.r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotModified, w.Code)
	require.NoError(t, m.mock.ExpectationsWereMet())
}

func TestDocsPagesLoadTheSpec(t *testing.T) {
	m := newMockAPI(t, 600)

	w, _ := m.do("GET", "/api/v1/"+mockBS+"/docs", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Body.String(), `SwaggerUIBundle({url: "openapi.json"`)
	assert.Contains(t, w.Body.String(), `/swagger/swagger-ui-bundle.js`)

	w, _ = m.do("GET", "/api/v1/"+mockBS+"/redoc", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `<redoc spec-url="openapi.json">`)
	assert.Contains(t, w.Body.String(), `<script src="redoc/redoc-2.1.5.js">`)
	assert.NotContains(t, w.Body.String(), "https://", "works without internet")
	require.NoError(t, m.mock.ExpectationsWereMet())
}
