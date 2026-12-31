// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "github.com/google/uuid"

// Access levels a custom role can have on a table
const (
	TableAccessNone  = "none"
	TableAccessRead  = "read"
	TableAccessWrite = "write"
)

// TableAccessPermissions are the "resource.action" permissions an access level gives on a table. Changing the
// table itself (columns, keys, delete) and exporting a base are not part of any level: they stay with the default roles.
var TableAccessPermissions = map[string][]string{
	TableAccessNone: {},
	TableAccessRead: {"table.read", "records.read", "views.read"},
	TableAccessWrite: {
		"table.read", "records.read", "views.read",
		"records.create", "records.update", "records.delete",
		"views.create", "views.update", "views.delete",
	},
}

// TableGrants is the access of one custom role: table ID to access level. The empty key is the level of every
// table that is not listed. It is empty for the default roles, which are not limited per table.
type TableGrants map[string]string

// Allows reports whether the role may do action on resource in a table
func (g TableGrants) Allows(tableID, resource, action string) bool {
	level, listed := g[tableID]
	if !listed {
		level = g[""]
	}
	for _, p := range TableAccessPermissions[level] {
		if p == resource+"."+action {
			return true
		}
	}
	return false
}

// RoleTableAccess is the access of a role on one table
type RoleTableAccess struct {
	TableID string `json:"table_id" binding:"required,uuid" example:"123e4567-e89b-12d3-a456-426614174000"`
	Access  string `json:"access" binding:"required,oneof=none read write" example:"read"`
}

// SaveRoleRequest creates a custom role, or replaces an existing one
type SaveRoleRequest struct {
	Name        string  `json:"name" binding:"required,max=50" example:"Sales"`
	Description *string `json:"description" binding:"omitempty,max=500" example:"Edits orders, reads customers"`
	// DefaultAccess is the access on every table that is not in Tables, new tables included
	DefaultAccess string            `json:"default_access" binding:"required,oneof=none read write" example:"none"`
	Tables        []RoleTableAccess `json:"tables" binding:"omitempty,max=1000,dive"`
}

// RoleResponse is a default or custom role with its grants
type RoleResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name" example:"Sales"`
	Description *string   `json:"description,omitempty"`
	ScopeLevel  string    `json:"scope_level" example:"base"`
	// BuiltIn is true for the default roles, which can't be changed or deleted
	BuiltIn bool `json:"built_in"`
	// Permissions are the grants of a default role
	Permissions []string `json:"permissions,omitempty" example:"records.read"`
	// DefaultAccess and Tables are the grants of a custom role
	DefaultAccess string            `json:"default_access,omitempty" example:"none"`
	Tables        []RoleTableAccess `json:"tables,omitempty"`
	// UserCount is how many users have the custom role
	UserCount int `json:"user_count"`
}
