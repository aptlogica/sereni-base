// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package scripts

import (
	"context"
	"fmt"
	"strings"

	"github.com/aptlogica/go-postgres-rest/pkg"
	"github.com/aptlogica/go-postgres-rest/pkg/models"
	appConstant "github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// contains checks if a string contains a substring (case-insensitive)
func contains(str, substr string) bool {
	return strings.Contains(strings.ToLower(str), strings.ToLower(substr))
}

func createMasterSchema(repo *pkg.DatabaseService) {
	ctx := context.Background()
	masterSchema := appConstant.MasterDatabase
	err := repo.TableService.CreateSchema(ctx, masterSchema)
	if err != nil {
		fmt.Printf("Error creating master schema: %v\n", err)
	} else {
		fmt.Printf("Master schema '%s' created successfully.\n", masterSchema)
	}
}

func createTableUsingSchema(repo *pkg.DatabaseService, schema models.CreateTableRequest) {
	if err := repo.TableService.CreateTable(schema); err != nil {
		// Only log if it's not an "already exists" error
		errMsg := err.Error()
		if !contains(errMsg, "already exists") {
			fmt.Printf("Error creating table %s: %v\n", schema.Name, err)
		}
	} else {
		fmt.Printf("Table %s created successfully.\n", schema.Name)
	}
}

// addCheckConstraints runs ALTER TABLE ... ADD CONSTRAINT statements, ignoring constraints that
// already exist from an earlier start.
func addCheckConstraints(repo *pkg.DatabaseService, statements []string) {
	for _, stmt := range statements {
		if _, err := repo.DB.Exec(stmt); err != nil && !contains(err.Error(), "already exists") {
			fmt.Printf("Error adding constraint: %v\n", err)
		}
	}
}

// createFunctions installs DefinedFunctions with CREATE OR REPLACE, so changed function bodies reach
// existing databases on the next start. Superseded signatures are dropped first.
func createFunctions(repo *pkg.DatabaseService, schemaName string) error {
	for _, signature := range appConstant.DroppedFunctions {
		if _, err := repo.DB.Exec(fmt.Sprintf("DROP FUNCTION IF EXISTS \"%s\".%s", schemaName, signature)); err != nil {
			fmt.Printf("error dropping function '%s': %v\n", signature, err)
		}
	}
	for _, function := range appConstant.DefinedFunctions {
		functionName := fmt.Sprintf("\"%s\".%s(%s)", schemaName, function.FunctionName, function.FunctionParams)
		create := fmt.Sprintf("CREATE OR REPLACE FUNCTION %s %s", functionName, function.FunctionSQL)
		_, err := repo.DB.Exec(create)
		if err != nil && contains(err.Error(), "cannot change") {
			// A changed return type or parameter name can't be replaced in place
			if _, err = repo.DB.Exec("DROP FUNCTION IF EXISTS " + functionName); err == nil {
				_, err = repo.DB.Exec(create)
			}
		}
		if err != nil {
			fmt.Printf("error creating function '%s': %v\n", function.FunctionName, err)
		}
	}
	return nil
}

func CreateMasterSchema(dbService *pkg.DatabaseService) {
	// create master schema
	createMasterSchema(dbService)

	// Create all tables
	createTableUsingSchema(dbService, tenant.Organization{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.User{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.UsageMetric{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.GlobalAuditLog{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.UserResetToken{}.TableSchema(appConstant.MasterDatabase))

	// Create RBAC tables
	createTableUsingSchema(dbService, tenant.Resource{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Action{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.AccessRole{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Permission{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.RolePermission{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.AccessMember{}.TableSchema(appConstant.MasterDatabase))

	// serenibase tables
	createTableUsingSchema(dbService, tenant.Assets{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Workspace{}.TableSchema(appConstant.MasterDatabase))
	// The public API moved from workspaces to bases: drop the old-shaped tables before the new ones are created
	MigratePublicAPIToBase(dbService, appConstant.MasterDatabase)
	createTableUsingSchema(dbService, tenant.Base{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseAPI{}.TableSchema(appConstant.MasterDatabase))
	addCheckConstraints(dbService, tenant.BaseAPI{}.CheckConstraints(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.APIIdempotencyKey{}.TableSchema(appConstant.MasterDatabase))
	// App login registry (sereni-auth): one realm per workspace, one application per base
	createTableUsingSchema(dbService, tenant.WorkspaceAuthRealm{}.TableSchema(appConstant.MasterDatabase))
	addCheckConstraints(dbService, tenant.WorkspaceAuthRealm{}.CheckConstraints(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.WorkspaceAuthSettings{}.TableSchema(appConstant.MasterDatabase))
	addCheckConstraints(dbService, tenant.WorkspaceAuthSettings{}.CheckConstraints(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.WorkspaceAppRole{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseAuthApp{}.TableSchema(appConstant.MasterDatabase))
	addCheckConstraints(dbService, tenant.BaseAuthApp{}.CheckConstraints(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseAuthSettings{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseAuthAppDeletion{}.TableSchema(appConstant.MasterDatabase))
	for _, stmt := range (tenant.BaseAuthAppDeletion{}).DeletionStatements(appConstant.MasterDatabase) {
		if _, err := dbService.DB.Exec(stmt); err != nil {
			fmt.Printf("⚠ Warning: deleted workspaces and bases will keep their app login in sereni-auth: %v\n", err)
			break
		}
	}
	createTableUsingSchema(dbService, tenant.AuthEmailTemplate{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseStorage{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseStorageFolder{}.TableSchema(appConstant.MasterDatabase))
	for _, stmt := range (tenant.BaseStorageFolder{}).Statements(appConstant.MasterDatabase) {
		if _, err := dbService.DB.Exec(stmt); err != nil {
			fmt.Printf("⚠ Warning: the Storage API will not work until this column is added: %v\n", err)
		}
	}
	createTableUsingSchema(dbService, tenant.BaseStorageDeletion{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.BaseStorageFile{}.TableSchema(appConstant.MasterDatabase))
	for _, stmt := range (tenant.BaseStorageFile{}).Statements(appConstant.MasterDatabase) {
		if _, err := dbService.DB.Exec(stmt); err != nil {
			fmt.Printf("⚠ Warning: stored files will not be deleted with their records: %v\n", err)
			break
		}
	}
	// Base API keys (pk_ and sk_) reuse the api_tokens model
	createTableUsingSchema(dbService, tenant.APIToken{}.TableSchema(appConstant.MasterDatabase))
	addCheckConstraints(dbService, tenant.APIToken{}.CheckConstraints(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.WorkspaceMember{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Model{}.TableSchema(appConstant.MasterDatabase))
	// Grants of custom roles; after models, which it references
	createTableUsingSchema(dbService, tenant.RoleTableAccess{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Column{}.TableSchema(appConstant.MasterDatabase))
	if err := MigrateColumnOrderType(dbService, appConstant.MasterDatabase); err != nil {
		fmt.Printf("⚠ Warning: column order migration failed: %v\n", err)
	}
	createTableUsingSchema(dbService, tenant.View{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Relation{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.Automation{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.TableConstraint{}.TableSchema(appConstant.MasterDatabase))
	createTableUsingSchema(dbService, tenant.TransferJob{}.TableSchema(appConstant.MasterDatabase))

	createFunctions(dbService, appConstant.MasterDatabase)

	if err := InstallSchemaVersionTriggers(dbService, appConstant.MasterDatabase); err != nil {
		fmt.Printf("⚠ Warning: %v\n", err)
	}

	if err := MigrateLinkKeys(dbService, appConstant.MasterDatabase); err != nil {
		fmt.Printf("⚠ Warning: link key migration failed: %v\n", err)
	}

	if err := MigrateFileLinks(dbService, appConstant.MasterDatabase); err != nil {
		fmt.Printf("⚠ Warning: file link migration failed, it is tried again at the next start: %v\n", err)
	}
}

// CreateEmailOutbox creates the email outbox. It may be on a server of its own, so it also creates the schema.
func CreateEmailOutbox(db *pkg.DatabaseService, schemaName string) error {
	if _, err := db.DB.Exec("CREATE SCHEMA IF NOT EXISTS " + quoteIdent(schemaName)); err != nil {
		return fmt.Errorf("create the schema of the email outbox: %w", err)
	}
	table := tenant.EmailOutbox{}
	if err := db.TableService.CreateTable(table.TableSchema(schemaName)); err != nil && !contains(err.Error(), "already exists") {
		return fmt.Errorf("create the email outbox: %w", err)
	}
	for _, stmt := range table.Statements(schemaName) {
		if _, err := db.DB.Exec(stmt); err != nil {
			return fmt.Errorf("index the email outbox: %w", err)
		}
	}
	return nil
}

// MigrateColumnOrderType widens columns.order_index from real to double precision. A real holds about 7
// significant digits, so after ~20 moves into the same gap two columns got the same position. Runs only while
// the column is still real; safe on every start.
func MigrateColumnOrderType(repo *pkg.DatabaseService, schemaName string) error {
	if repo == nil || repo.DB == nil {
		return nil
	}
	_, err := repo.DB.Exec(fmt.Sprintf(`DO $$
		BEGIN
			IF EXISTS (SELECT 1 FROM information_schema.columns
				WHERE table_schema = '%[1]s' AND table_name = 'columns' AND column_name = 'order_index' AND data_type = 'real') THEN
				-- Its WHEN clause reads order_index; InstallSchemaVersionTriggers puts it back right after
				DROP TRIGGER IF EXISTS sb_schema_version_update ON %[2]s.columns;
				ALTER TABLE %[2]s.columns ALTER COLUMN order_index TYPE double precision;
			END IF;
		END $$;`, escapeLiteral(schemaName), quoteIdent(schemaName)))
	if err != nil {
		return fmt.Errorf("widen columns.order_index: %w", err)
	}
	return nil
}
