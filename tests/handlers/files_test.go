// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	storage "github.com/aptlogica/sereni-base/internal/providers/storage/interfaces"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fileAssets struct {
	interfaces.AssetService
	byID map[string]tenant.Assets
}

func (f fileAssets) GetAssetByID(_ context.Context, id, _ string) (tenant.Assets, error) {
	if a, ok := f.byID[id]; ok {
		return a, nil
	}
	return tenant.Assets{}, errors.New("no rows")
}

type fileStore struct {
	storage.StorageProvider
	objects map[string]string
	err     error
}

func (f *fileStore) Download(_ context.Context, key string) (io.ReadCloser, error) {
	if f.err != nil {
		return nil, f.err
	}
	if data, ok := f.objects[key]; ok {
		return io.NopCloser(strings.NewReader(data)), nil
	}
	return nil, storage.ErrNotFound
}

func TestServeStoredFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	image, page, gone := uuid.NewString(), uuid.NewString(), uuid.NewString()
	assets := fileAssets{byID: map[string]tenant.Assets{
		image: {BasePath: "public/1/a.png", MimeType: "image/png", Title: "a.png"},
		page:  {BasePath: "public/2/x.html", MimeType: "text/html", Title: "x.html"},
		gone:  {BasePath: "public/3/gone.png", MimeType: "image/png", Title: "gone.png"},
	}}
	store := &fileStore{objects: map[string]string{"public/1/a.png": "PNG", "public/1/thumb_a.png": "JPG", "public/2/x.html": "<script>"}}
	signer, err := filelink.NewSigner("secret", "", "http://h")
	require.NoError(t, err)
	h := handlers.NewFilesHandler(assets, store, signer, "public")
	r := gin.New()
	r.GET("/api/v1/files/:id", h.Get)
	r.GET("/api/v1/files/:id/thumb", h.GetThumb)
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		return w
	}

	w := get(signer.URL(filelink.Path(image)))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "PNG", w.Body.String())
	assert.Equal(t, "image/png", w.Header().Get("Content-Type"))
	assert.Equal(t, `inline; filename=a.png`, w.Header().Get("Content-Disposition"))
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))

	w = get(signer.URL(filelink.ThumbPath(image)))
	assert.Equal(t, "JPG", w.Body.String())
	assert.Equal(t, "image/jpeg", w.Header().Get("Content-Type"))

	w = get(signer.URL(filelink.Path(page)))
	assert.Equal(t, "application/octet-stream", w.Header().Get("Content-Type"), "a web page must not run on this address")
	assert.True(t, strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment"))

	assert.Equal(t, http.StatusForbidden, get(filelink.Path(image)).Code, "no signature")
	signed := signer.URL(filelink.Path(image))
	assert.Equal(t, http.StatusForbidden, get(strings.Replace(signed, image, page, 1)).Code, "the signature of another file")
	assert.Equal(t, http.StatusNotFound, get(signer.URL(filelink.Path(gone))).Code)
	assert.Equal(t, http.StatusNotFound, get(signer.URL(filelink.Path(uuid.NewString()))).Code)
	store.err = errors.New("connection refused")
	assert.Equal(t, http.StatusBadGateway, get(signed).Code)
}
