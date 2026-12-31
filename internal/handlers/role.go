// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	_ "github.com/aptlogica/sereni-base/internal/models" // swagger: models.ErrorResponse
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// RoleHandler manages the roles of SereniBase users: the default ones and those a workspace adds
type RoleHandler struct {
	roles interfaces.CustomRoleService
}

func NewRoleHandler(roles interfaces.CustomRoleService) *RoleHandler {
	return &RoleHandler{roles: roles}
}

func roleIDParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("roleId"))
	if err != nil {
		response.CheckAndSendError(c, app_errors.RoleNotFound)
		return uuid.Nil, false
	}
	return id, true
}

// @Summary      List roles
// @Description  The default roles with their permissions, and the workspace's custom roles with their access per table.
// @Tags         Roles
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {array}   dto.RoleResponse
// @Failure      403  {object}  models.ErrorResponse
// @Security     BearerAuth
// @Router       /workspace/{id}/roles [get]
func (h *RoleHandler) List(c *gin.Context) {
	out, err := h.roles.List(c.Request.Context(), schemaFromContext(c), c.Param("id"))
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.RoleSuccess.RolesFetched, out)
}

// @Summary      Create a custom role
// @Description  Owners and co-owners only. default_access (none, read or write) is for every table that is not in tables. Write means adding, changing and deleting records and views; changing the table's columns stays with the default roles. Give the role to a user like base-member: with its name in bases[].role of /user/assign or /user/access/update.
// @Tags         Roles
// @Accept       json
// @Produce      json
// @Param        id       path  string               true  "Workspace ID"
// @Param        request  body  dto.SaveRoleRequest  true  "Role and grants"
// @Success      201  {object}  dto.RoleResponse
// @Failure      400  {object}  models.ErrorResponse  "Invalid grants, or a table of another workspace"
// @Failure      403  {object}  models.ErrorResponse
// @Failure      409  {object}  models.ErrorResponse  "Name is taken"
// @Failure      422  {object}  models.ErrorResponse  "A field is missing or has an unknown value"
// @Security     BearerAuth
// @Router       /workspace/{id}/roles [post]
func (h *RoleHandler) Create(c *gin.Context) {
	req, ok := bind[dto.SaveRoleRequest](c)
	if !ok {
		return
	}
	out, err := h.roles.Create(c.Request.Context(), schemaFromContext(c), c.Param("id"), req)
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.RoleSuccess.RoleCreated, out)
}

// @Summary      Change a custom role
// @Description  Owners and co-owners only. Replaces the name, description and all grants; users who have the role get them at once. Default roles can't be changed.
// @Tags         Roles
// @Accept       json
// @Produce      json
// @Param        id       path  string               true  "Workspace ID"
// @Param        roleId   path  string               true  "Role ID"
// @Param        request  body  dto.SaveRoleRequest  true  "Role and grants"
// @Success      200  {object}  dto.RoleResponse
// @Failure      400  {object}  models.ErrorResponse
// @Failure      403  {object}  models.ErrorResponse
// @Failure      404  {object}  models.ErrorResponse  "No custom role with this ID in the workspace"
// @Failure      409  {object}  models.ErrorResponse  "Name is taken"
// @Failure      422  {object}  models.ErrorResponse  "A field is missing or has an unknown value"
// @Security     BearerAuth
// @Router       /workspace/{id}/roles/{roleId} [put]
func (h *RoleHandler) Update(c *gin.Context) {
	id, ok := roleIDParam(c)
	if !ok {
		return
	}
	req, ok := bind[dto.SaveRoleRequest](c)
	if !ok {
		return
	}
	out, err := h.roles.Update(c.Request.Context(), schemaFromContext(c), c.Param("id"), id, req)
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.RoleSuccess.RoleUpdated, out)
}

// @Summary      Delete a custom role
// @Description  Owners and co-owners only. A role that users still have can't be deleted; give them another role first.
// @Tags         Roles
// @Produce      json
// @Param        id      path  string  true  "Workspace ID"
// @Param        roleId  path  string  true  "Role ID"
// @Success      200  {object}  models.SuccessResponse
// @Failure      403  {object}  models.ErrorResponse
// @Failure      404  {object}  models.ErrorResponse  "No custom role with this ID in the workspace"
// @Failure      409  {object}  models.ErrorResponse  "Users still have the role"
// @Security     BearerAuth
// @Router       /workspace/{id}/roles/{roleId} [delete]
func (h *RoleHandler) Delete(c *gin.Context) {
	id, ok := roleIDParam(c)
	if !ok {
		return
	}
	if err := h.roles.Delete(c.Request.Context(), schemaFromContext(c), c.Param("id"), id); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.RoleSuccess.RoleDeleted, nil)
}
