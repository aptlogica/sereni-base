package platform

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// findRequest returns the request named name in the collection's folders
func findRequest(t *testing.T, col schemaObject, folder, name string) schemaObject {
	t.Helper()
	for _, f := range asList(col["item"]) {
		if f.(schemaObject)["name"] != folder {
			continue
		}
		for _, it := range asList(f.(schemaObject)["item"]) {
			if it.(schemaObject)["name"] == name {
				return it.(schemaObject)["request"].(schemaObject)
			}
		}
	}
	t.Fatalf("no request %q in folder %q", name, folder)
	return nil
}

func TestPostmanCollectionFromTheBaseSpec(t *testing.T) {
	doc, err := openAPIBase()
	require.NoError(t, err)
	col := postmanFromSpec(doc, "https://api.example.com/api/v1/bs_0123456789")

	// It is valid JSON for Postman, with the address and the key as variables
	_, err = json.Marshal(col)
	require.NoError(t, err)
	assert.Equal(t, postmanSchema, col["info"].(schemaObject)["schema"])
	vars := map[string]any{}
	for _, v := range asList(col["variable"]) {
		vars[v.(schemaObject)["key"].(string)] = v.(schemaObject)["value"]
	}
	assert.Equal(t, "https://api.example.com/api/v1/bs_0123456789", vars["baseUrl"])
	assert.Contains(t, vars, "apiKey")
	assert.Contains(t, vars, "accessToken")
	apikey := col["auth"].(schemaObject)["apikey"].([]any)
	assert.Contains(t, apikey, schemaObject{"key": "value", "value": "{{apiKey}}", "type": "string"})

	// Log in: a JSON body made from the schema's examples
	login := findRequest(t, col, "App login", "Log in")
	assert.Equal(t, "POST", login["method"])
	assert.Equal(t, "{{baseUrl}}/auth/login", login["url"].(schemaObject)["raw"])
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(login["body"].(schemaObject)["raw"].(string)), &body))
	assert.Equal(t, "asha@example.com", body["email"])
	assert.Contains(t, body, "password")

	// Upload: path variables in Postman's :name form, the file's bytes as the body
	upload := findRequest(t, col, "Storage", "Upload or replace a file")
	url := upload["url"].(schemaObject)
	assert.Equal(t, []any{"storage", ":folder", ":path"}, url["path"])
	assert.Len(t, url["variable"], 2)
	assert.Equal(t, "file", upload["body"].(schemaObject)["mode"])
}

func TestPostmanRequestAuth(t *testing.T) {
	doc := schemaObject{
		"security": []any{schemaObject{"ApiKey": []any{}}, schemaObject{"ApiKey": []any{}, "UserToken": []any{}}},
		"paths": schemaObject{
			"/open":  schemaObject{"get": schemaObject{"summary": "Open", "security": []any{}}},
			"/as-me": schemaObject{"get": schemaObject{"summary": "As me"}},
		},
	}
	col := postmanFromSpec(doc, "http://localhost/api/v1/bs_x")
	open := findRequest(t, col, "Other", "Open")
	assert.Equal(t, schemaObject{"type": "noauth"}, open["auth"])
	asMe := findRequest(t, col, "Other", "As me")
	assert.Contains(t, asMe["header"], schemaObject{"key": "Authorization", "value": "Bearer {{accessToken}}", "disabled": true,
		"description": "The access_token of Log in, to act as that app user"})
}
