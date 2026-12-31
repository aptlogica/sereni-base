// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package tenant

import (
	"fmt"

	"github.com/aptlogica/go-postgres-rest/pkg/models"
)

// RoleTableAccess holds the grants of custom roles. A row without model_id is the role's access on every table
// that has no row of its own. Default roles have no rows here; they use role_permissions only.
type RoleTableAccess struct{}

func (RoleTableAccess) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".role_table_access", prefix)
}

func (tbl RoleTableAccess) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			CreateUUIDIDColumn(),
			{Name: "role_id", DataType: "uuid", NotNull: true},
			{Name: "model_id", DataType: "varchar"},
			{Name: "access", DataType: "varchar", NotNull: true}, // none, read, write
		},
		Indexes: []models.IndexDefinition{
			{Name: "idx_role_table_access_role_model", Columns: []string{"role_id", "model_id"}, Unique: true},
		},
		ForeignKeys: []models.ForeignKeyDef{
			{
				Name:              "fk_role_table_access_role_id",
				Columns:           []string{"role_id"},
				ReferencedTable:   fmt.Sprintf("\"%s\".access_roles", prefix),
				ReferencedColumns: []string{"id"},
				OnDelete:          "CASCADE",
			},
			{
				Name:              "fk_role_table_access_model_id",
				Columns:           []string{"model_id"},
				ReferencedTable:   fmt.Sprintf("\"%s\".models", prefix),
				ReferencedColumns: []string{"id"},
				OnDelete:          "CASCADE",
			},
		},
	}
}
