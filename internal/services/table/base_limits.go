// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"fmt"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// A base holds at most MaxTablesPerBase tables, and a table MaxColumnsPerTable columns (system columns don't
// count). What is already over the limit stays; only adding is refused. Two requests at the same moment can go
// one over, which does no harm.

// checkTableLimit refuses a new table in a full base
func (s tableManagementService) checkTableLimit(_ context.Context, schemaName, baseID string) error {
	if s.repo == nil || s.repo.DB == nil {
		return nil
	}
	var n int
	if err := s.repo.DB.QueryRow(fmt.Sprintf(
		`SELECT count(*) FROM %s WHERE base_id::text = $1 AND COALESCE(deleted, false) = false`,
		tenant.Model{}.TableName(schemaName)), baseID).Scan(&n); err != nil {
		return app_errors.LogDatabaseError(err, "failed to count the base's tables")
	}
	if n >= constant.MaxTablesPerBase {
		return app_errors.WithMessage(app_errors.TableLimitReached, fmt.Sprintf(
			"This base already has %d tables. A base can have at most %d.", n, constant.MaxTablesPerBase))
	}
	return nil
}

// checkColumnLimit refuses adding that many columns to a table when they don't fit
func (s tableManagementService) checkColumnLimit(_ context.Context, schemaName, modelID string, adding int) error {
	if s.repo == nil || s.repo.DB == nil {
		return nil
	}
	var title string
	var n int
	if err := s.repo.DB.QueryRow(fmt.Sprintf(
		`SELECT COALESCE((SELECT title FROM %s WHERE id::text = $1), ''), count(*) FROM %s
		 WHERE model_id::text = $1 AND COALESCE(system, false) = false AND COALESCE(deleted, false) = false`,
		tenant.Model{}.TableName(schemaName), tenant.Column{}.TableName(schemaName)), modelID).Scan(&title, &n); err != nil {
		return app_errors.LogDatabaseError(err, "failed to count the table's columns")
	}
	if n+adding > constant.MaxColumnsPerTable {
		return app_errors.WithMessage(app_errors.ColumnLimitReached, fmt.Sprintf(
			"The table %q has %d columns. A table can have at most %d.", title, n, constant.MaxColumnsPerTable))
	}
	return nil
}
