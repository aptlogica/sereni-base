// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"context"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/filelink"
	_ "github.com/aptlogica/sereni-base/internal/models" // swagger: models.ErrorResponse
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"

	"github.com/gin-gonic/gin"
)

type BaseAPIHandler struct {
	baseAPIService interfaces.BaseAPIService
	login          AppLogin // nil: turning the API on sets up nothing else
	links          *filelink.Signer
}

// WithDocsLinks sets what signs the links to private API docs
func (h *BaseAPIHandler) WithDocsLinks(signer *filelink.Signer) *BaseAPIHandler {
	h.links = signer
	return h
}

func NewBaseAPIHandler(baseAPIService interfaces.BaseAPIService) *BaseAPIHandler {
	return &BaseAPIHandler{baseAPIService: baseAPIService}
}

// AppLogin sets up app login for a base whose API is on
type AppLogin interface {
	EnsureLogin(ctx context.Context, schemaName, baseID, userID string) error
	// CanTurnOn refuses while the workspace's app login is off
	CanTurnOn(ctx context.Context, schemaName, baseID string) error
}

// WithAppLogin makes turning the base API on set up app login too, so /api/v1/{bs}/auth works at once
func (h *BaseAPIHandler) WithAppLogin(login AppLogin) *BaseAPIHandler {
	h.login = login
	return h
}

// @Summary      Get the base API status
// @Description  Returns whether the base API is on and, once it has been turned on, the base's permanent public ID and API base path. A base that never turned it on is returned with enabled false.
// @Tags         Admin Base
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.BaseAPIResponse
// @Security     BearerAuth
// @Router       /base/{id}/api [get]
func (h *BaseAPIHandler) GetBaseAPI(c *gin.Context) {
	schemaNameVal, _ := c.Get("schema")
	schemaName, _ := schemaNameVal.(string)

	out, err := h.baseAPIService.Get(c, schemaName, c.Param("id"))
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.BaseAPISuccess.Fetched, out)
}

// @Summary      Turn on the base API
// @Description  Gives the base its permanent public ID (bs_ + 10 characters) the first time, and turns the API on. Turning it on again keeps the same ID. Owner and co-owner only.
// @Tags         Admin Base
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.BaseAPIResponse
// @Failure      404  {object}  models.ErrorResponse  "Base not found"
// @Failure      409  {object}  models.ErrorResponse  "App login is off for this workspace"
// @Failure      500  {object}  models.ErrorResponse  "No unused public ID could be generated"
// @Security     BearerAuth
// @Router       /base/{id}/api/enable [post]
func (h *BaseAPIHandler) EnableBaseAPI(c *gin.Context) {
	schemaNameVal, _ := c.Get("schema")
	schemaName, _ := schemaNameVal.(string)

	if h.login != nil {
		// The workspace's Developer turns app login on first; then each base adds its application
		if err := h.login.CanTurnOn(c, schemaName, c.Param("id")); err != nil {
			response.CheckAndSendError(c, err)
			return
		}
	}
	out, err := h.baseAPIService.Enable(c, schemaName, c.Param("id"))
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	if h.login != nil {
		// The API is on either way; Developer > Overview shows app login's own status and can try again
		if err := h.login.EnsureLogin(c, schemaName, c.Param("id"), c.GetString("user_id")); err != nil {
			logger.Get().Error().Err(err).Str("base_id", c.Param("id")).Msg("could not set up app login for the base")
		}
	}
	response.SendSuccess(c, responseConst.BaseAPISuccess.Enabled, out)
}

// @Summary      Change the base API settings
// @Description  Turns base management (the schema write APIs) on or off for the base. The user who turns it on becomes the actor of every schema write made through the API. user_management turns the app user routes of the base API on or off. docs makes the base's API docs private or public. Only the settings sent change. Owner and co-owner only.
// @Tags         Admin Base
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string  true  "Base ID"
// @Param        request  body      dto.UpdateBaseAPISettingsRequest  true  "Settings to change"
// @Success      200  {object}  dto.BaseAPIResponse
// @Failure      400  {object}  models.ErrorResponse  "Invalid payload, or the base API is off"
// @Security     BearerAuth
// @Router       /base/{id}/api/settings [patch]
func (h *BaseAPIHandler) UpdateBaseAPISettings(c *gin.Context) {
	var req dto.UpdateBaseAPISettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	schemaNameVal, _ := c.Get("schema")
	schemaName, _ := schemaNameVal.(string)
	userIDVal, _ := c.Get("user_id")
	userID, _ := userIDVal.(string)

	out, err := h.baseAPIService.UpdateSettings(c, schemaName, c.Param("id"), userID, req)
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.BaseAPISuccess.Fetched, out)
}

// @Summary      Get links to the base's API docs
// @Description  Links that open the base's API docs for one hour, also when the docs are private. Owners, co-owners and workspace maintainers.
// @Tags         Admin Base
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.DocsLinkResponse
// @Failure      400  {object}  models.ErrorResponse  "The base API is off"
// @Security     BearerAuth
// @Router       /base/{id}/api/docs-link [get]
func (h *BaseAPIHandler) GetDocsLink(c *gin.Context) { h.sendDocsLink(c, platform.DocsLinkLife) }

// @Summary      Make a link to the base's API docs for someone else
// @Description  Links that open the base's API docs for 1 to 30 days without a SereniBase account, e.g. for an outside developer. A link can't be taken back; it ends by itself. Owner and co-owner only.
// @Tags         Admin Base
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string               true  "Base ID"
// @Param        request  body      dto.DocsLinkRequest  true  "How long the link works"
// @Success      200  {object}  dto.DocsLinkResponse
// @Failure      400  {object}  models.ErrorResponse  "Invalid payload, or the base API is off"
// @Security     BearerAuth
// @Router       /base/{id}/api/docs-link [post]
func (h *BaseAPIHandler) CreateDocsLink(c *gin.Context) {
	var req dto.DocsLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, app_errors.InvalidPayload)
		return
	}
	h.sendDocsLink(c, time.Duration(req.Days)*24*time.Hour)
}

func (h *BaseAPIHandler) sendDocsLink(c *gin.Context, life time.Duration) {
	schemaNameVal, _ := c.Get("schema")
	schemaName, _ := schemaNameVal.(string)
	out, err := h.baseAPIService.Get(c, schemaName, c.Param("id"))
	if err == nil && (!out.Enabled || h.links == nil) {
		err = app_errors.InvalidPayload
	}
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.BaseAPISuccess.Fetched, platform.DocsLink(h.links, out.PublicID, life))
}
