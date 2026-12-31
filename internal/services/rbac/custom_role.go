// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/aptlogica/go-postgres-rest/pkg"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// customRolePriority is below every default role that gives access to a base
const customRolePriority = 40

type customRoleService struct {
	repo *pkg.DatabaseService
}

// NewCustomRoleService manages the roles a workspace adds to the default ones. A custom role is given per base,
// like base-member, and has an access level per table.
func NewCustomRoleService(repo *pkg.DatabaseService) interfaces.CustomRoleService {
	return &customRoleService{repo: repo}
}

// List returns the default roles and the custom roles of the workspace, with their grants
func (s *customRoleService) List(ctx context.Context, schema, workspaceID string) ([]dto.RoleResponse, error) {
	return s.fetch(ctx, schema, workspaceID, nil)
}

func (s *customRoleService) Create(ctx context.Context, schema, workspaceID string, req dto.SaveRoleRequest) (dto.RoleResponse, error) {
	id := uuid.New()
	err := s.save(ctx, schema, workspaceID, id, req, func(tx *sql.Tx, name string) error {
		// Roles of deleted workspaces must not keep their names taken
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %[1]s.access_roles r WHERE r.workspace_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM %[1]s.workspaces w WHERE w.id::text = r.workspace_id)`, pq.QuoteIdentifier(schema))); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s.access_roles (id, name, scope_level, priority, description, is_default, workspace_id)
			VALUES ($1, $2, $3, $4, $5, false, $6)`, pq.QuoteIdentifier(schema)),
			id, name, constant.ScopeLevels.Base, customRolePriority, req.Description, workspaceID)
		return err
	})
	if err != nil {
		return dto.RoleResponse{}, err
	}
	return s.get(ctx, schema, workspaceID, id)
}

// Update replaces the name, description and grants. Users who have the role get the new grants with their next request.
func (s *customRoleService) Update(ctx context.Context, schema, workspaceID string, roleID uuid.UUID, req dto.SaveRoleRequest) (dto.RoleResponse, error) {
	err := s.save(ctx, schema, workspaceID, roleID, req, func(tx *sql.Tx, name string) error {
		res, err := tx.ExecContext(ctx, fmt.Sprintf(`UPDATE %s.access_roles SET name = $3, description = $4, last_modified_time = CURRENT_TIMESTAMP
			WHERE id = $1 AND workspace_id = $2`, pq.QuoteIdentifier(schema)), roleID, workspaceID, name, req.Description)
		return requireRow(res, err)
	})
	if err != nil {
		return dto.RoleResponse{}, err
	}
	return s.get(ctx, schema, workspaceID, roleID)
}

// Delete removes a custom role nobody has any more. Default roles have no workspace, so they are never found.
func (s *customRoleService) Delete(ctx context.Context, schema, workspaceID string, roleID uuid.UUID) error {
	return s.inTx(func(tx *sql.Tx) error {
		q := pq.QuoteIdentifier(schema)
		var found string
		err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT id FROM %s.access_roles WHERE id = $1 AND workspace_id = $2 FOR UPDATE`, q),
			roleID, workspaceID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return app_errors.RoleNotFound
		}
		if err != nil {
			return err
		}
		// Memberships of deleted bases stay behind and don't count
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %[1]s.access_members am WHERE am.role_id = $1
			AND NOT EXISTS (SELECT 1 FROM %[1]s.bases b WHERE b.id::text = am.scope_id)`, q), roleID.String()); err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s.access_members WHERE role_id = $1)`, q),
			roleID.String()).Scan(&used); err != nil {
			return err
		}
		if used {
			return app_errors.RoleInUse
		}
		_, err = tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.access_roles WHERE id = $1`, q), roleID)
		return err
	})
}

// save checks the request, lets write store the role itself, and replaces its grants, all in one transaction
func (s *customRoleService) save(ctx context.Context, schema, workspaceID string, roleID uuid.UUID, req dto.SaveRoleRequest, write func(tx *sql.Tx, name string) error) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return app_errors.InvalidRoleGrants
	}
	models := make([]string, 0, len(req.Tables))
	levels := make([]string, 0, len(req.Tables))
	seen := make(map[string]bool, len(req.Tables))
	for _, t := range req.Tables {
		id, err := uuid.Parse(t.TableID)
		if err != nil || seen[id.String()] {
			return app_errors.InvalidRoleGrants
		}
		seen[id.String()] = true
		models, levels = append(models, id.String()), append(levels, t.Access)
	}
	q := pq.QuoteIdentifier(schema)

	return s.inTx(func(tx *sql.Tx) error {
		if err := write(tx, name); err != nil {
			return err
		}
		// Members get a role by its name, so a name may exist only once, whatever its case
		var taken bool
		if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s.access_roles WHERE lower(name) = lower($1) AND id <> $2)`, q),
			name, roleID).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return app_errors.RoleAlreadyExists
		}
		var known int
		if err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM %s.models WHERE id = ANY($1) AND workspace_id = $2`, q),
			pq.Array(models), workspaceID).Scan(&known); err != nil {
			return err
		}
		if known != len(models) {
			return app_errors.InvalidRoleGrants
		}

		for _, table := range []string{"role_table_access", "role_permissions"} {
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s.%s WHERE role_id = $1`, q, table), roleID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s.role_table_access (id, role_id, model_id, access)
			SELECT gen_random_uuid(), $1::uuid, NULL, $2::text
			UNION ALL SELECT gen_random_uuid(), $1::uuid, t.model_id, t.access FROM unnest($3::text[], $4::text[]) AS t(model_id, access)`, q),
			roleID, req.DefaultAccess, pq.Array(models), pq.Array(levels)); err != nil {
			return err
		}
		// Routes that are not about one table, e.g. the list of views, need the permission itself. They get the
		// highest level of the role and filter by table.
		_, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %[1]s.role_permissions (id, role_id, permission_id)
			SELECT gen_random_uuid(), $1::uuid, p.id FROM %[1]s.permissions p
			JOIN %[1]s.resources r ON r.id = p.resource_id JOIN %[1]s.actions a ON a.id = p.action_id
			WHERE r.code || '.' || a.code = ANY($2)`, q), roleID, pq.Array(rolePermissions(req.DefaultAccess, levels)))
		return err
	})
}

// rolePermissions are the permissions of the highest level a role has, and base.read to open the base
func rolePermissions(defaultAccess string, levels []string) []string {
	highest := defaultAccess
	for _, level := range levels {
		if len(dto.TableAccessPermissions[level]) > len(dto.TableAccessPermissions[highest]) {
			highest = level
		}
	}
	return append([]string{permBaseRead}, dto.TableAccessPermissions[highest]...)
}

func (s *customRoleService) get(ctx context.Context, schema, workspaceID string, id uuid.UUID) (dto.RoleResponse, error) {
	roles, err := s.fetch(ctx, schema, workspaceID, &id)
	if err != nil {
		return dto.RoleResponse{}, err
	}
	if len(roles) == 0 {
		return dto.RoleResponse{}, app_errors.RoleNotFound
	}
	return roles[0], nil
}

// fetch reads the default roles and the workspace's custom roles, or only the role with the ID
func (s *customRoleService) fetch(ctx context.Context, schema, workspaceID string, id *uuid.UUID) ([]dto.RoleResponse, error) {
	rows, err := s.repo.DB.QueryContext(ctx, fmt.Sprintf(`SELECT r.id, r.name, r.description, r.scope_level, r.workspace_id IS NULL,
			ARRAY(SELECT rs.code || '.' || a.code FROM %[1]s.role_permissions rp JOIN %[1]s.permissions p ON p.id = rp.permission_id
				JOIN %[1]s.resources rs ON rs.id = p.resource_id JOIN %[1]s.actions a ON a.id = p.action_id
				WHERE rp.role_id = r.id AND r.workspace_id IS NULL ORDER BY 1),
			COALESCE((SELECT t.access FROM %[1]s.role_table_access t WHERE t.role_id = r.id AND t.model_id IS NULL), ''),
			ARRAY(SELECT t.model_id FROM %[1]s.role_table_access t WHERE t.role_id = r.id AND t.model_id IS NOT NULL ORDER BY t.model_id),
			ARRAY(SELECT t.access FROM %[1]s.role_table_access t WHERE t.role_id = r.id AND t.model_id IS NOT NULL ORDER BY t.model_id),
			CASE WHEN r.workspace_id IS NULL THEN 0 ELSE (SELECT count(DISTINCT am.user_id) FROM %[1]s.access_members am
				JOIN %[1]s.bases b ON b.id::text = am.scope_id WHERE am.role_id = r.id::text) END
		FROM %[1]s.access_roles r
		WHERE (r.workspace_id IS NULL OR r.workspace_id = $1) AND ($2::uuid IS NULL OR r.id = $2::uuid)
		ORDER BY r.workspace_id IS NOT NULL, r.priority DESC, lower(r.name)`, pq.QuoteIdentifier(schema)), workspaceID, id)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list roles")
	}
	defer rows.Close()

	out := []dto.RoleResponse{}
	for rows.Next() {
		var r dto.RoleResponse
		var models, levels []string
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.ScopeLevel, &r.BuiltIn, pq.Array(&r.Permissions),
			&r.DefaultAccess, pq.Array(&models), pq.Array(&levels), &r.UserCount); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read roles")
		}
		for i := range models {
			r.Tables = append(r.Tables, dto.RoleTableAccess{TableID: models[i], Access: levels[i]})
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read roles")
	}
	return out, nil
}

func (s *customRoleService) inTx(fn func(tx *sql.Tx) error) error {
	tx, err := s.repo.DB.Begin()
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save role")
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return roleError(err)
	}
	return roleError(tx.Commit())
}

// roleError keeps the errors of this service and hides the database's
func roleError(err error) error {
	var pqErr *pq.Error
	switch {
	case err == nil, errors.Is(err, app_errors.RoleNotFound), errors.Is(err, app_errors.RoleInUse),
		errors.Is(err, app_errors.RoleAlreadyExists), errors.Is(err, app_errors.InvalidRoleGrants):
		return err
	case errors.As(err, &pqErr) && pqErr.Code == "23505": // unique name
		return app_errors.RoleAlreadyExists
	}
	return app_errors.LogDatabaseError(err, "failed to save role")
}

func requireRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return app_errors.RoleNotFound
	}
	return nil
}
