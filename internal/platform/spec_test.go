// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Types made from the spec must know every code the API answers with, and no others
func TestSpecListsEveryErrorCode(t *testing.T) {
	doc, err := openAPIBase()
	require.NoError(t, err)
	envelope := child(child(child(doc, "components"), "schemas"), "ErrorEnvelope")
	listed, ok := child(child(child(child(envelope, "properties"), "error"), "properties"), "code")["enum"].([]any)
	require.True(t, ok)

	want := append(slices.Clone(loginCodes), loginDetailCodes...)
	for code := range errorStatus {
		want = append(want, string(code))
	}
	var got []string
	for _, code := range listed {
		got = append(got, code.(string))
	}
	assert.ElementsMatch(t, want, got)
}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	require.NoError(t, err)
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// The README explains every code
func TestReadmeExplainsEveryErrorCode(t *testing.T) {
	readme := readRepoFile(t, "docs/api-platform/README.md")
	codes := append(slices.Clone(loginCodes), loginDetailCodes...)
	for code := range errorStatus {
		codes = append(codes, string(code))
	}
	for _, code := range codes {
		assert.Contains(t, readme, "\n| `"+code+"` |", code)
	}
}

func TestSpecOperationsAreComplete(t *testing.T) {
	doc, err := openAPIBase()
	require.NoError(t, err)
	paths := child(doc, "paths")
	for path := range paths {
		for method, raw := range child(paths, path) {
			op, ok := raw.(schemaObject)
			if !ok || method == "parameters" {
				continue
			}
			name := strings.ToUpper(method) + " " + path
			responses := child(op, "responses")
			if security, set := op["security"].([]any); !set || len(security) > 0 {
				assert.Contains(t, responses, "401", name)
				assert.Contains(t, responses, "403", name)
			}
			assert.Contains(t, responses, "429", name)
		}
	}
	for name, raw := range child(child(doc, "components"), "responses") {
		media := child(child(raw.(schemaObject), "content"), "application/json")
		if media == nil || child(media, "schema")["$ref"] != schemasPrefix+"ErrorEnvelope" {
			continue
		}
		example := child(media, "example")
		if assert.NotNil(t, example, name) {
			code, _ := child(example, "error")["code"].(string)
			_, ours := errorStatus[ErrorCode(code)]
			assert.True(t, ours || slices.Contains(loginCodes, code), "%s: %q", name, code)
			assert.NotEmpty(t, child(example, "error")["message"], name)
		}
	}
}

func TestLoginMessagesAreInTheMessageFile(t *testing.T) {
	for _, code := range loginCodes {
		message, ok := LoginMessage(code)
		assert.True(t, ok, code)
		assert.True(t, strings.HasSuffix(message, "."), code)
		m, _ := defaultMessages.get(errorMessageKey(ErrorCode(code)))
		assert.NotEmpty(t, m.Action, code)
	}
	_, ok := LoginMessage("password_policy_violation")
	assert.False(t, ok, "its own message names the rule")
}

func TestIsWrite(t *testing.T) {
	const records = "/api/v1/:bs/tables/:table/records"
	assert.False(t, isWrite(http.MethodGet, records))
	assert.False(t, isWrite(http.MethodPost, records+"/query"))
	assert.False(t, isWrite(http.MethodPost, records+"/aggregate"))
	assert.True(t, isWrite(http.MethodPost, records))
	assert.True(t, isWrite(http.MethodDelete, records+"/:record"))
}
