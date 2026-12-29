// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package middleware_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const storedLink = "/api/v1/files/0a1b2c3d-1111-4222-8333-444455556666"

func TestFileLinks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	signer, err := filelink.NewSigner("secret", "", "")
	require.NoError(t, err)
	var received string
	r := gin.New()
	r.Use(middleware.FileLinks(signer))
	r.POST("/json", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		received = string(body)
		c.JSON(http.StatusOK, gin.H{"url": storedLink})
	})
	r.GET("/download", func(c *gin.Context) {
		c.Header("Content-Disposition", "attachment")
		c.Data(http.StatusOK, "application/json", []byte(storedLink))
	})
	r.GET("/text", func(c *gin.Context) { c.String(http.StatusOK, storedLink) })
	do := func(method, path, contentType, body string) string {
		req := httptest.NewRequest(method, "http://app.example.com"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		return w.Body.String()
	}

	out := do("POST", "/json", "application/json", `{"url":"`+signer.SignAll(storedLink, "https://old.example.com")+`"}`)
	assert.Equal(t, `{"url":"`+storedLink+`"}`, received, "a signed link is saved without its address and signature")
	assert.Contains(t, out, `"http://app.example.com`+storedLink+`?exp=`)

	signed := signer.SignAll(storedLink, "http://x")
	do("POST", "/json", "text/csv", signed)
	assert.Equal(t, signed, received, "only JSON is changed")
	assert.Equal(t, storedLink, do("GET", "/download", "", ""), "a user's own file is never changed")
	assert.Equal(t, storedLink, do("GET", "/text", "", ""))
}
