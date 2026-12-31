// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"net/http"
	"regexp"

	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Grants are the access rules of a base: one set per table, named from the table's DB name (its alias), which
// never changes when the table is renamed. Their routes are path templates relative to the base's API path
// (/api/v1/{bs}), matched by verify-token with grant-meta.

// Actions of a table's grants, in the order they are created
var tableActions = []string{"read", "read.own", "write", "write.own"}

// BaseReadGrant lets a role list the base's tables
const BaseReadGrant = "base:read"

// ManageUsersGrant lets a role manage the base's app users (/users). It is made when a role first gets it.
const ManageUsersGrant = "base:users"

// ManageBaseGrant lets a role create, change and delete the base's tables and fields. It is made like ManageUsersGrant.
const ManageBaseGrant = "base:manage"

// maxGrantResource keeps the longest grant (<resource>:write.own) within sereni-auth's 100 characters
const maxGrantResource = 100 - len(":write.own")

// grantResource matches what sereni-auth accepts before the colon
var grantResource = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// GrantResource returns the grant resource of a table: its DB name. ok is false for a DB name sereni-auth
// cannot take (it starts with "_" or is too long); such a table gets no grants and is reported on Overview.
func GrantResource(alias string) (string, bool) {
	if len(alias) > maxGrantResource || !grantResource.MatchString(alias) {
		return "", false
	}
	return alias, true
}

// TableGrantNames returns the four grant names of a table resource
func TableGrantNames(resource string) []string {
	names := make([]string, 0, len(tableActions))
	for _, action := range tableActions {
		names = append(names, resource+":"+action)
	}
	return names
}

// TableGrants returns the four grants of a table with the routes each opens. The .own grants open the same
// routes: SereniBase narrows them to the caller's rows.
func TableGrants(resource, title string) []sereniauth.GrantInput {
	table := "/tables/" + resource
	read := []sereniauth.GrantRoute{
		{Method: http.MethodGet, Route: table},
		{Method: http.MethodGet, Route: table + "/columns"},
		{Method: http.MethodGet, Route: table + "/records"},
		{Method: http.MethodGet, Route: table + "/records/{record}"},
		// query and aggregate are read with POST or QUERY; sereni-auth knows no QUERY method, so any method
		{Method: "*", Route: table + "/records/query"},
		{Method: "*", Route: table + "/records/aggregate"},
	}
	write := []sereniauth.GrantRoute{
		{Method: http.MethodPost, Route: table + "/records"},
		{Method: http.MethodPatch, Route: table + "/records"},
		{Method: http.MethodPatch, Route: table + "/records/{record}"},
		{Method: http.MethodDelete, Route: table + "/records/{record}"},
		{Method: http.MethodPost, Route: table + "/records/delete"},
	}
	return []sereniauth.GrantInput{
		{Name: resource + ":read", Description: "Read every row of " + title, Meta: &sereniauth.GrantMeta{Routes: read}},
		{Name: resource + ":read.own", Description: "Read own rows of " + title, Meta: &sereniauth.GrantMeta{Routes: read}},
		{Name: resource + ":write", Description: "Create, change and delete every row of " + title, Meta: &sereniauth.GrantMeta{Routes: write}},
		{Name: resource + ":write.own", Description: "Create rows of " + title + "; change and delete own rows", Meta: &sereniauth.GrantMeta{Routes: write}},
	}
}

// UsersGrant returns base:users, which opens user management
func UsersGrant() sereniauth.GrantInput {
	return sereniauth.GrantInput{
		Name:        ManageUsersGrant,
		Description: "Manage the app users of the base",
		Meta: &sereniauth.GrantMeta{Routes: []sereniauth.GrantRoute{
			{Method: http.MethodGet, Route: usersRoute},
			{Method: http.MethodPost, Route: usersRoute},
			{Method: http.MethodGet, Route: usersRoute + "/{user}"},
			{Method: http.MethodPut, Route: usersRoute + "/{user}/roles"},
			{Method: http.MethodPost, Route: usersRoute + "/{user}/block"},
			{Method: http.MethodPost, Route: usersRoute + "/{user}/unblock"},
		}},
	}
}

const usersRoute = "/users"

// SchemaGrant returns base:manage, which opens base management. It also reads which tables and fields there are,
// but no records: those stay with the rules of each table.
func SchemaGrant() sereniauth.GrantInput {
	const table = tablesRoute + "/{table}"
	return sereniauth.GrantInput{
		Name:        ManageBaseGrant,
		Description: "Manage the tables and fields of the base",
		Meta: &sereniauth.GrantMeta{Routes: []sereniauth.GrantRoute{
			{Method: http.MethodGet, Route: tablesRoute},
			{Method: http.MethodPost, Route: tablesRoute},
			{Method: http.MethodGet, Route: table},
			{Method: http.MethodPatch, Route: table},
			{Method: http.MethodDelete, Route: table},
			{Method: http.MethodGet, Route: table + "/columns"},
			{Method: http.MethodPost, Route: table + "/columns"},
			{Method: http.MethodPost, Route: table + "/columns/reorder"},
			{Method: http.MethodPatch, Route: table + "/columns/{column}"},
			{Method: http.MethodDelete, Route: table + "/columns/{column}"},
			{Method: http.MethodGet, Route: table + "/constraints"},
			{Method: http.MethodPost, Route: table + "/constraints"},
			{Method: http.MethodPost, Route: table + "/constraints/check"},
			{Method: http.MethodPut, Route: table + "/constraints/{constraint}"},
			{Method: http.MethodDelete, Route: table + "/constraints/{constraint}"},
			{Method: http.MethodGet, Route: table + "/primary-key"},
			{Method: http.MethodPut, Route: table + "/primary-key"},
		}},
	}
}

const tablesRoute = "/tables"

// BaseGrant returns base:read, which lists the tables
func BaseGrant() sereniauth.GrantInput {
	return sereniauth.GrantInput{
		Name:        BaseReadGrant,
		Description: "List the tables of the base",
		Meta:        &sereniauth.GrantMeta{Routes: []sereniauth.GrantRoute{{Method: http.MethodGet, Route: "/tables"}}},
	}
}
