// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	_ "github.com/aptlogica/sereni-base/internal/models" // swagger: models.ErrorResponse
	"net/http"
	"strconv"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"

	"github.com/gin-gonic/gin"
)

// DeveloperHandler serves Developer screens 2 to 9. Owners and co-owners only (see the router).
type DeveloperHandler struct {
	service appauth.Developer
}

func NewDeveloperHandler(service appauth.Developer) *DeveloperHandler {
	return &DeveloperHandler{service: service}
}

func respond[T any](c *gin.Context, out T, err error) {
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.AppAuthSuccess.Fetched, out)
}

func bind[T any](c *gin.Context) (T, bool) {
	var req T
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return req, false
	}
	return req, true
}

// ---- Screen 2: API keys ----

// @Summary      List the base's API keys
// @Description  Public (pk_) and secret (sk_) keys of the base, with status, last use and expiry. A public key is shown whole; a secret key only by its prefix.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Base ID"
// @Success      200  {array}  dto.APIKey
// @Security     BearerAuth
// @Router       /base/{id}/api-keys [get]
func (h *DeveloperHandler) ListKeys(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.ListKeys(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Create an API key
// @Description  Creates a public or secret key for the base. The full key is in the answer once (secret); it can't be shown again.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                    true  "Base ID"
// @Param        request  body  dto.CreateAPIKeyRequest  true  "Key"
// @Success      200  {object}  dto.CreatedAPIKey
// @Security     BearerAuth
// @Router       /base/{id}/api-keys [post]
func (h *DeveloperHandler) CreateKey(c *gin.Context) {
	req, ok := bind[dto.CreateAPIKeyRequest](c)
	if !ok {
		return
	}
	schema, user := schemaAndUser(c)
	out, err := h.service.CreateKey(c, schema, c.Param("id"), user, req)
	respond(c, out, err)
}

// @Summary      Revoke an API key
// @Description  Requests with the key are refused from the next call. Can't be undone.
// @Tags         Developer
// @Produce      json
// @Param        id      path  string  true  "Base ID"
// @Param        keyId   path  string  true  "Key ID"
// @Success      200  {object}  dto.APIKey
// @Security     BearerAuth
// @Router       /base/{id}/api-keys/{keyId}/revoke [post]
func (h *DeveloperHandler) RevokeKey(c *gin.Context) {
	schema, user := schemaAndUser(c)
	out, err := h.service.RevokeKey(c, schema, c.Param("id"), c.Param("keyId"), user)
	respond(c, out, err)
}

// ---- Screens 3 and 3b: Login settings ----

// @Summary      Get the login settings
// @Description  Settings shared by every base of the workspace (sign-up, email, passwords, sessions, templates, user profile) and this base's (redirect addresses, allowed origins, default roles, Anonymous access).
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Base ID"
// @Success      200  {object}  dto.LoginSettings
// @Security     BearerAuth
// @Router       /base/{id}/app-auth/settings [get]
func (h *DeveloperHandler) GetLoginSettings(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.GetLoginSettings(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Change this base's login settings
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                         true  "Base ID"
// @Param        request  body  dto.UpdateBaseLoginSettings  true  "Fields to change"
// @Success      200  {object}  dto.BaseLoginSettings
// @Security     BearerAuth
// @Router       /base/{id}/app-auth/settings [patch]
func (h *DeveloperHandler) UpdateBaseLoginSettings(c *gin.Context) {
	req, ok := bind[dto.UpdateBaseLoginSettings](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateBaseLoginSettings(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Change the workspace's login settings
// @Description  Realm settings go to the login service first; SereniBase's own part is saved only when that worked. user_profile, when sent, replaces the whole profile.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                              true  "Workspace ID"
// @Param        request  body  dto.UpdateWorkspaceLoginSettings  true  "Fields to change"
// @Success      200  {object}  dto.WorkspaceLoginSettings
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth/settings [patch]
func (h *DeveloperHandler) UpdateWorkspaceLoginSettings(c *gin.Context) {
	req, ok := bind[dto.UpdateWorkspaceLoginSettings](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateWorkspaceLoginSettings(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// ---- Screens 4, 4b and 9: roles and rules ----

// @Summary      Get roles and rules
// @Description  The base's roles and, per role, what it may do with each table and storage folder (none, own or all rows), plus default roles and Anonymous access.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Base ID"
// @Success      200  {object}  dto.AppRules
// @Security     BearerAuth
// @Router       /base/{id}/app-rules [get]
func (h *DeveloperHandler) GetRules(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.GetRules(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Change rules
// @Description  Sets cells of the grid. Applies to each user's next request. Own rows can't be chosen for Anonymous.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                       true  "Base ID"
// @Param        request  body  dto.UpdateAppRulesRequest  true  "Changed cells"
// @Success      200  {object}  dto.AppRules
// @Security     BearerAuth
// @Router       /base/{id}/app-rules [put]
func (h *DeveloperHandler) UpdateRules(c *gin.Context) {
	req, ok := bind[dto.UpdateAppRulesRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateRules(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Create a role
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                      true  "Base ID"
// @Param        request  body  dto.CreateAppRoleRequest  true  "Role"
// @Success      200  {object}  dto.AppRules
// @Failure      409  {object}  models.ErrorResponse  "A role with this name already exists"
// @Security     BearerAuth
// @Router       /base/{id}/app-roles [post]
func (h *DeveloperHandler) CreateRole(c *gin.Context) {
	req, ok := bind[dto.CreateAppRoleRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.CreateRole(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Rename a role or change its description
// @Description  Its rules and users are kept. Anonymous and Authenticated can't be changed.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                      true  "Base ID"
// @Param        name     path  string                      true  "Role name"
// @Param        request  body  dto.UpdateAppRoleRequest  true  "Changes"
// @Success      200  {object}  dto.AppRules
// @Security     BearerAuth
// @Router       /base/{id}/app-roles/{name} [patch]
func (h *DeveloperHandler) UpdateRole(c *gin.Context) {
	req, ok := bind[dto.UpdateAppRoleRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateRole(c, schema, c.Param("id"), c.Param("name"), req)
	respond(c, out, err)
}

// @Summary      Delete a role
// @Description  Its rules and its users' assignments go with it.
// @Tags         Developer
// @Produce      json
// @Param        id    path  string  true  "Base ID"
// @Param        name  path  string  true  "Role name"
// @Success      200  {object}  dto.AppRules
// @Security     BearerAuth
// @Router       /base/{id}/app-roles/{name} [delete]
func (h *DeveloperHandler) DeleteRole(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.DeleteRole(c, schema, c.Param("id"), c.Param("name"))
	respond(c, out, err)
}

// ---- Screen 5: app users ----

// @Summary      List app users
// @Description  The workspace's app users, one account for every base. With base_id each carries their roles on that base.
// @Tags         Developer
// @Produce      json
// @Param        id         path   string  true   "Workspace ID"
// @Param        base_id    query  string  false  "Base whose roles to include"
// @Param        search     query  string  false  "Email or name"
// @Param        status     query  string  false  "active, unverified, pending or blocked; empty for all"
// @Param        page       query  int     false  "Page, from 1"
// @Param        page_size  query  int     false  "1 to 100 (default 20)"
// @Success      200  {object}  dto.AppUserPage
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users [get]
func (h *DeveloperHandler) ListUsers(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	out, err := h.service.ListUsers(c, schema, c.Param("id"), c.Query("base_id"), c.Query("search"), c.Query("status"), page, size)
	respond(c, out, err)
}

// @Summary      Add or invite an app user
// @Description  With invite the user gets an email with a set-password link (to the base's first redirect address); otherwise send a password. Roles are for base_id.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                      true  "Workspace ID"
// @Param        request  body  dto.CreateAppUserRequest  true  "User"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users [post]
func (h *DeveloperHandler) CreateUser(c *gin.Context) {
	req, ok := bind[dto.CreateAppUserRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.CreateUser(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Get an app user
// @Tags         Developer
// @Produce      json
// @Param        id       path   string  true   "Workspace ID"
// @Param        uid      path   string  true   "User ID"
// @Param        base_id  query  string  false  "Base whose roles to include"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid} [get]
func (h *DeveloperHandler) GetUser(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.GetUser(c, schema, c.Param("id"), c.Query("base_id"), c.Param("uid"))
	respond(c, out, err)
}

// @Summary      Change an app user
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path   string                      true   "Workspace ID"
// @Param        uid      path   string                      true   "User ID"
// @Param        base_id  query  string                      false  "Base whose roles to include"
// @Param        request  body   dto.UpdateAppUserRequest  true   "Fields to change"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid} [patch]
func (h *DeveloperHandler) UpdateUser(c *gin.Context) {
	req, ok := bind[dto.UpdateAppUserRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateUser(c, schema, c.Param("id"), c.Query("base_id"), c.Param("uid"), req)
	respond(c, out, err)
}

// @Summary      Delete an app user
// @Description  Removes the account from every base of the workspace.
// @Tags         Developer
// @Param        id   path  string  true  "Workspace ID"
// @Param        uid  path  string  true  "User ID"
// @Success      200
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid} [delete]
func (h *DeveloperHandler) DeleteUser(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	err := h.service.DeleteUser(c, schema, c.Param("id"), c.Param("uid"))
	respond(c, gin.H{"deleted": true}, err)
}

// @Summary      Run an action on an app user
// @Description  block, unblock, activate, sign-out (everywhere), password-reset, resend-invite or resend-verification. Emails link to the base's first redirect address.
// @Tags         Developer
// @Produce      json
// @Param        id       path   string  true   "Workspace ID"
// @Param        uid      path   string  true   "User ID"
// @Param        action   path   string  true   "Action"
// @Param        base_id  query  string  false  "Base (needed for emails and roles)"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid}/{action} [post]
func (h *DeveloperHandler) UserAction(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.UserAction(c, schema, c.Param("id"), c.Query("base_id"), c.Param("uid"), c.Param("action"))
	respond(c, out, err)
}

// @Summary      Set an app user's roles on a base
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                     true  "Base ID"
// @Param        uid      path  string                     true  "User ID"
// @Param        request  body  dto.AppUserRolesRequest  true  "The full list of roles"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /base/{id}/app-users/{uid}/roles [put]
func (h *DeveloperHandler) SetUserRoles(c *gin.Context) {
	req, ok := bind[dto.AppUserRolesRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.SetUserRoles(c, schema, "", c.Param("id"), c.Param("uid"), req.Roles)
	respond(c, out, err)
}

// @Summary      Set the apps an app user may use
// @Description  App access: gives the user access to exactly the bases listed (their apps) and takes it from the others. Only bases of the workspace whose API is on.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                    true  "Workspace ID"
// @Param        uid      path  string                    true  "User ID"
// @Param        request  body  dto.AppUserAppsRequest  true  "The full list of base IDs"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid}/apps [put]
func (h *DeveloperHandler) SetUserApps(c *gin.Context) {
	req, ok := bind[dto.AppUserAppsRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.SetUserApps(c, schema, c.Param("id"), c.Param("uid"), req.BaseIDs)
	respond(c, out, err)
}

// @Summary      Who a stricter App access would lock out
// @Description  Counts, per app, the users who would lose access with value (with_role or chosen). Reads at most 2,000 users; past that, partial is true and the counts are "at least".
// @Tags         Developer
// @Produce      json
// @Param        id     path   string  true  "Workspace ID"
// @Param        value  query  string  true  "every_app, with_role or chosen"
// @Success      200  {object}  dto.AppAccessImpact
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth/app-access/impact [get]
func (h *DeveloperHandler) AppAccessImpact(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.AppAccessImpact(c, schema, c.Param("id"), c.Query("value"))
	respond(c, out, err)
}

// ---- Workspace Developer ----

// @Summary      Workspace Developer status
// @Description  The workspace's app login and, for each base, whether its API and app login are on.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceAppAuth
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth [get]
func (h *DeveloperHandler) WorkspaceStatus(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.WorkspaceStatus(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Turn on app login for the workspace
// @Description  Creates the workspace's realm in the login service, without any application: each base adds its own when its API is turned on. A workspace turned on before keeps its saved settings. Safe to repeat. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceAppAuth
// @Failure      502  {object}  models.ErrorResponse  "The login service refused or could not be reached"
// @Failure      503  {object}  models.ErrorResponse  "App login is not configured on this server"
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth [post]
func (h *DeveloperHandler) EnableWorkspace(c *gin.Context) {
	schema, userID := schemaAndUser(c)
	out, err := h.service.EnableWorkspace(c, schema, c.Param("id"), userID)
	respond(c, out, err)
}

// @Summary      Turn off app login for the workspace
// @Description  Disables the workspace's realm in the login service: app users can't sign in and every base API of the workspace refuses requests, secret keys included. Users, roles, rules, settings and each base's switch are kept. Owner and co-owner only.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceAppAuth
// @Failure      502  {object}  models.ErrorResponse  "The login service refused or could not be reached"
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth [delete]
func (h *DeveloperHandler) DisableWorkspace(c *gin.Context) {
	schema, userID := schemaAndUser(c)
	out, err := h.service.DisableWorkspace(c, schema, c.Param("id"), userID)
	respond(c, out, err)
}

// @Summary      Workspace Login settings
// @Description  Sign-in, password, session, email and profile settings of every app of the workspace, App access, and the settings moved from each base (allowed origins, default roles, Anonymous for signed-in users). Until shared_saved, each base keeps its own of the last three and these are what saving would set.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceLoginSettings
// @Security     BearerAuth
// @Router       /workspace/{id}/app-auth/settings [get]
func (h *DeveloperHandler) GetWorkspaceLoginSettings(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.GetWorkspaceLoginSettings(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      The workspace's roles
// @Description  One list of roles for every app of the workspace. Missing lists the apps that don't have a role yet. The first call copies in the roles of the workspace's bases.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceRoles
// @Security     BearerAuth
// @Router       /workspace/{id}/app-roles [get]
func (h *DeveloperHandler) ListWorkspaceRoles(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.ListWorkspaceRoles(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Create a workspace role
// @Description  Adds the role to the workspace and to every app, without rules. Rules are set per base on Roles & rules.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                     true  "Workspace ID"
// @Param        request  body  dto.CreateAppRoleRequest  true  "Role"
// @Success      200  {object}  dto.WorkspaceRoles
// @Security     BearerAuth
// @Router       /workspace/{id}/app-roles [post]
func (h *DeveloperHandler) CreateWorkspaceRole(c *gin.Context) {
	req, ok := bind[dto.CreateAppRoleRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.CreateWorkspaceRole(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Rename a workspace role or change its description
// @Description  In the workspace and every app. Users keep the role under its new name, and each base its rules.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                     true  "Workspace ID"
// @Param        name     path  string                     true  "Role name"
// @Param        request  body  dto.UpdateAppRoleRequest  true  "Changes"
// @Success      200  {object}  dto.WorkspaceRoles
// @Security     BearerAuth
// @Router       /workspace/{id}/app-roles/{name} [patch]
func (h *DeveloperHandler) UpdateWorkspaceRole(c *gin.Context) {
	req, ok := bind[dto.UpdateAppRoleRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateWorkspaceRole(c, schema, c.Param("id"), c.Param("name"), req)
	respond(c, out, err)
}

// @Summary      Delete a workspace role
// @Description  From the workspace and every app: users lose it, and each base its rules.
// @Tags         Developer
// @Produce      json
// @Param        id    path  string  true  "Workspace ID"
// @Param        name  path  string  true  "Role name"
// @Success      200  {object}  dto.WorkspaceRoles
// @Security     BearerAuth
// @Router       /workspace/{id}/app-roles/{name} [delete]
func (h *DeveloperHandler) DeleteWorkspaceRole(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.DeleteWorkspaceRole(c, schema, c.Param("id"), c.Param("name"))
	respond(c, out, err)
}

// @Summary      Add missing roles to every app
// @Description  Gives every app the workspace roles it lacks, without rules.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Success      200  {object}  dto.WorkspaceRoles
// @Security     BearerAuth
// @Router       /workspace/{id}/app-roles/sync [post]
func (h *DeveloperHandler) SyncWorkspaceRoles(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.SyncWorkspaceRoles(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Set an app user's roles in every app
// @Description  Makes the user's roles exactly the list given, in every app of the workspace or in the apps in base_ids. The roles in other apps don't change.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                          true  "Workspace ID"
// @Param        uid      path  string                          true  "App user ID"
// @Param        request  body  dto.WorkspaceUserRolesRequest  true  "Roles"
// @Success      200  {object}  dto.AppUserDetail
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid}/roles [put]
func (h *DeveloperHandler) SetWorkspaceUserRoles(c *gin.Context) {
	req, ok := bind[dto.WorkspaceUserRolesRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.SetWorkspaceUserRoles(c, schema, c.Param("id"), c.Param("uid"), req)
	respond(c, out, err)
}

// @Summary      What an app user can do in each base
// @Description  Per app of the workspace: whether App access lets the user in, their roles there, and how many tables the rules of their roles let them read and write.
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Workspace ID"
// @Param        uid  path  string  true  "App user ID"
// @Success      200  {array}  dto.AppUserBaseSummary
// @Security     BearerAuth
// @Router       /workspace/{id}/app-users/{uid}/summary [get]
func (h *DeveloperHandler) UserSummary(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.UserSummary(c, schema, c.Param("id"), c.Param("uid"))
	respond(c, out, err)
}

// ---- Screen 6: test as user ----

// @Summary      Test what a user gets
// @Description  Asks the login service as the user (or Anonymous, user_id empty) for the table and action, and answers allowed or refused, the rule that decided and a few rows.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                   true  "Base ID"
// @Param        request  body  dto.AccessTestRequest  true  "Who, table, action"
// @Success      200  {object}  dto.AccessTestResult
// @Security     BearerAuth
// @Router       /base/{id}/app-rules/test [post]
func (h *DeveloperHandler) TestAccess(c *gin.Context) {
	req, ok := bind[dto.AccessTestRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.TestAccess(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// ---- Screen 8: Storage API ----

// @Summary      Get the Storage API settings
// @Tags         Developer
// @Produce      json
// @Param        id   path  string  true  "Base ID"
// @Success      200  {object}  dto.StorageSettings
// @Security     BearerAuth
// @Router       /base/{id}/app-storage [get]
func (h *DeveloperHandler) GetStorage(c *gin.Context) {
	schema, _ := schemaAndUser(c)
	out, err := h.service.GetStorage(c, schema, c.Param("id"))
	respond(c, out, err)
}

// @Summary      Change the Storage API settings
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                    true  "Base ID"
// @Param        request  body  dto.UpdateStorageRequest  true  "Fields to change"
// @Success      200  {object}  dto.StorageSettings
// @Security     BearerAuth
// @Router       /base/{id}/app-storage [patch]
func (h *DeveloperHandler) UpdateStorage(c *gin.Context) {
	req, ok := bind[dto.UpdateStorageRequest](c)
	if !ok {
		return
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.UpdateStorage(c, schema, c.Param("id"), req)
	respond(c, out, err)
}

// @Summary      Create a storage folder
// @Description  The folder's rules are created held by no role: it is locked until rules are set.
// @Tags         Developer
// @Accept       json
// @Produce      json
// @Param        id       path  string                   true  "Base ID"
// @Param        request  body  dto.CreateFolderRequest  true  "Folder"
// @Success      200  {object}  dto.StorageSettings
// @Security     BearerAuth
// @Router       /base/{id}/app-storage/folders [post]
func (h *DeveloperHandler) CreateFolder(c *gin.Context) {
	req, ok := bind[dto.CreateFolderRequest](c)
	if !ok {
		return
	}
	schema, user := schemaAndUser(c)
	out, err := h.service.CreateFolder(c, schema, c.Param("id"), user, req)
	respond(c, out, err)
}

// @Summary      Delete a storage folder
// @Description  Its rules are taken from every role. A folder with files is refused (409 folder_not_empty) unless force is true, which deletes the files for good.
// @Tags         Developer
// @Produce      json
// @Param        id    path  string  true  "Base ID"
// @Param        name   path   string  true   "Folder"
// @Param        force  query  bool    false  "Delete the files in the folder too"
// @Success      200  {object}  dto.StorageSettings
// @Failure      409  {object}  models.ErrorResponse  "The folder has files"
// @Security     BearerAuth
// @Router       /base/{id}/app-storage/folders/{name} [delete]
func (h *DeveloperHandler) DeleteFolder(c *gin.Context) {
	force := false
	if raw := c.Query("force"); raw != "" {
		var err error
		if force, err = strconv.ParseBool(raw); err != nil {
			response.CheckAndSendError(c, &app_errors.APIError{
				StatusCode: http.StatusBadRequest, Code: "invalid_force", Message: "force must be true or false.",
			})
			return
		}
	}
	schema, _ := schemaAndUser(c)
	out, err := h.service.DeleteFolder(c, schema, c.Param("id"), c.Param("name"), force)
	respond(c, out, err)
}
