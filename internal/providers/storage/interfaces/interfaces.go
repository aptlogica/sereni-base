// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package interfaces

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound is returned by Download for a file that is not in the storage
var ErrNotFound = errors.New("file not found in storage")

// UploadResponse represents the response from an upload operation
type UploadResponse struct {
	Message string `json:"message"`
	Path    string `json:"path"`
	Url     string `json:"url"`
}

// StorageProvider abstracts file storage operations across different backends
type StorageProvider interface {
	Upload(ctx context.Context, objectName string, reader io.Reader, size int64, contentType string) (UploadResponse, error)
	Download(ctx context.Context, objectName string) (io.ReadCloser, error)
	Delete(ctx context.Context, objectName string) error
	Exists(ctx context.Context, objectName string) (bool, error)
}
