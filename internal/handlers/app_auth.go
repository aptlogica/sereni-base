// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"github.com/aptlogica/sereni-base/internal/dto"
	_ "github.com/aptlogica/sereni-base/internal/models" // swagger: models.ErrorResponse
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/internal/services/servicecheck"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"

	"github.com/gin-gonic/gin"
)

// AppAuthHandler serves Developer › Overview: the base API with app login
type AppAuthHandler struct {
	service appauth.Service
	checks  *servicecheck.Checker
}

// WithServiceChecks adds the services that are missing to the Overview
func (h *AppAuthHandler) WithServiceChecks(checks *servicecheck.Checker) *AppAuthHandler {
	h.checks = checks
	return h
}

func NewAppAuthHandler(service appauth.Service) *AppAuthHandler {
	return &AppAuthHandler{service: service}
}

func schemaAndUser(c *gin.Context) (string, string) {
	schemaVal, _ := c.Get("schema")
	schemaName, _ := schemaVal.(string)
	userVal, _ := c.Get("user_id")
	userID, _ := userVal.(string)
	return schemaName, userID
}

// sendStatus answers with the Overview status, or the error. Every app-auth route answers this shape.
func sendStatus(c *gin.Context, code responseConst.ResponseCode, out dto.AppAuthStatus, err error) {
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, code, out)
}

// @Summary      Get the base API and app login status
// @Description  What Developer › Overview shows: the API switch (off, enabling, on, failed), the base's public ID, the workspace's app login, whether every table's access rules are in the login service, the setup checklist and warnings. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.AppAuthStatus
// @Failure      404  {object}  models.ErrorResponse  "Base not found"
// @Security     BearerAuth
// @Router       /base/{id}/app-auth [get]
func (h *AppAuthHandler) GetStatus(c *gin.Context) {
	schemaName, _ := schemaAndUser(c)
	out, err := h.service.Status(c, schemaName, c.Param("id"))
	out.Services = h.checks.Status()
	sendStatus(c, responseConst.AppAuthSuccess.Fetched, out, err)
}

// @Summary      Turn on the base API with app login
// @Description  Sets up app login for the workspace if no base has it yet (one realm per workspace), turns the base API on, registers the base's application with the built-in roles Anonymous and Authenticated, and creates the access rules (grants) of every table, held by no role. Safe to repeat: "Try again" calls it again. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.AppAuthStatus
// @Failure      404  {object}  models.ErrorResponse  "Base not found"
// @Failure      502  {object}  models.ErrorResponse  "The login service refused or could not be reached; nothing was turned on"
// @Failure      503  {object}  models.ErrorResponse  "App login is not configured on this server"
// @Security     BearerAuth
// @Router       /base/{id}/app-auth [post]
func (h *AppAuthHandler) Enable(c *gin.Context) {
	schemaName, userID := schemaAndUser(c)
	out, err := h.service.Enable(c, schemaName, c.Param("id"), userID)
	sendStatus(c, responseConst.AppAuthSuccess.Enabled, out, err)
}

// @Summary      Turn off the base API
// @Description  The base API answers as switched off. App login, keys, roles and rules are kept, so turning it on again restores everything. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.AppAuthStatus
// @Failure      404  {object}  models.ErrorResponse  "Base not found"
// @Security     BearerAuth
// @Router       /base/{id}/app-auth [delete]
func (h *AppAuthHandler) Disable(c *gin.Context) {
	schemaName, userID := schemaAndUser(c)
	out, err := h.service.Disable(c, schemaName, c.Param("id"), userID)
	sendStatus(c, responseConst.AppAuthSuccess.Disabled, out, err)
}

// @Summary      Sync the base's access rules
// @Description  Sends the grants of every table to the login service and deletes those of deleted tables. Tables that fail stay pending. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id   path      string  true  "Base ID"
// @Success      200  {object}  dto.AppAuthStatus
// @Failure      409  {object}  models.ErrorResponse  "The API is not on for this base"
// @Failure      502  {object}  models.ErrorResponse  "The login service refused or could not be reached"
// @Security     BearerAuth
// @Router       /base/{id}/app-auth/sync [post]
func (h *AppAuthHandler) SyncGrants(c *gin.Context) {
	schemaName, _ := schemaAndUser(c)
	out, err := h.service.SyncGrants(c, schemaName, c.Param("id"))
	sendStatus(c, responseConst.AppAuthSuccess.Synced, out, err)
}
