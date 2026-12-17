// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/filelink"
	_ "github.com/aptlogica/sereni-base/internal/models" // swagger: models.ErrorResponse
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	storage "github.com/aptlogica/sereni-base/internal/providers/storage/interfaces"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// fileTransferTimeout is how long one file may take to send
const fileTransferTimeout = 10 * time.Minute

// inlineTypes are the types a browser may show itself; any other file is downloaded
var inlineTypes = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true, "application/pdf": true,
}

// FilesHandler serves stored files to whoever has a signed link (see package filelink)
type FilesHandler struct {
	assets  interfaces.AssetService
	storage storage.StorageProvider
	signer  *filelink.Signer
	schema  string
}

// NewFilesHandler returns the handler. schema holds the assets table.
func NewFilesHandler(assets interfaces.AssetService, store storage.StorageProvider, signer *filelink.Signer, schema string) *FilesHandler {
	return &FilesHandler{assets: assets, storage: store, signer: signer, schema: schema}
}

// @Summary      Load a stored file
// @Description  Serves an attachment, avatar or cover image. The link, with its signature, comes from the response that names the file and works for 1 to 2 hours. It needs no login.
// @Tags         Files
// @Produce      octet-stream
// @Param        id   path   string  true  "Asset ID"
// @Param        exp  query  string  true  "When the link expires"
// @Param        sig  query  string  true  "Signature"
// @Success      200  {file}    file
// @Failure      403  {object}  models.ErrorResponse  "The link is not valid or has expired"
// @Failure      404  {object}  models.ErrorResponse  "No such file"
// @Router       /files/{id} [get]
func (h *FilesHandler) Get(c *gin.Context) { h.serve(c, false) }

// @Summary      Load the thumbnail of a stored image
// @Tags         Files
// @Produce      jpeg
// @Param        id   path   string  true  "Asset ID"
// @Param        exp  query  string  true  "When the link expires"
// @Param        sig  query  string  true  "Signature"
// @Success      200  {file}    file
// @Failure      403  {object}  models.ErrorResponse  "The link is not valid or has expired"
// @Failure      404  {object}  models.ErrorResponse  "No such file"
// @Router       /files/{id}/thumb [get]
func (h *FilesHandler) GetThumb(c *gin.Context) { h.serve(c, true) }

func (h *FilesHandler) serve(c *gin.Context, thumb bool) {
	refuse := func(status int, message string) {
		c.Header("Cache-Control", "no-store")
		c.AbortWithStatusJSON(status, gin.H{"success": false, "error": gin.H{"message": message}})
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		refuse(http.StatusNotFound, "No such file.")
		return
	}
	link := filelink.Path(c.Param("id"))
	if thumb {
		link = filelink.ThumbPath(c.Param("id"))
	}
	if !h.signer.Verify(link, c.Query("exp"), c.Query("sig")) {
		refuse(http.StatusForbidden, "This file link is not valid or has expired. Reload the page you got it from.")
		return
	}
	ctx := c.Request.Context()
	asset, err := h.assets.GetAssetByID(ctx, id.String(), h.schema)
	if err != nil || asset.BasePath == "" {
		refuse(http.StatusNotFound, "No such file.")
		return
	}
	key, contentType, name := asset.BasePath, asset.MimeType, asset.Title
	if thumb {
		key, contentType, name = filelink.ThumbKey(key), "image/jpeg", "thumb_"+name
	}
	body, err := h.storage.Download(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		refuse(http.StatusNotFound, "No such file.")
		return
	}
	if err != nil {
		logger.Get().Error().Err(err).Str("asset_id", id.String()).Msg("could not read a stored file")
		refuse(http.StatusBadGateway, "The file can't be loaded right now. Try again shortly.")
		return
	}
	defer body.Close()

	contentType = strings.ToLower(strings.TrimSpace(contentType))
	disposition := "attachment"
	if inlineTypes[contentType] {
		disposition = "inline"
	} else {
		contentType = "application/octet-stream"
	}
	if value := mime.FormatMediaType(disposition, map[string]string{"filename": name}); value != "" {
		disposition = value
	}
	c.Header("Content-Disposition", disposition)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, max-age=3600")
	c.Header("Content-Type", contentType)
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(fileTransferTimeout))
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, body); err != nil {
		logger.Get().Warn().Err(err).Str("asset_id", id.String()).Msg("a stored file was not sent to the end")
	}
}
