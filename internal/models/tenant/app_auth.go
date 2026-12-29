// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package tenant

import (
	"fmt"

	"github.com/aptlogica/go-postgres-rest/pkg/models"
)

// App login registry (sereni-auth). One realm per workspace, one application per base. These tables say
// which realm and application belong to SereniBase's workspaces and bases, and whether they are in step.
// They are read and written with SQL in internal/services/appauth (upserts need ON CONFLICT).

// Statuses of a realm or an application
const (
	AppAuthStatusEnabling = "enabling"
	AppAuthStatusOn       = "on"
	AppAuthStatusOff      = "off"
	AppAuthStatusFailed   = "failed"
	AppAuthStatusDeleting = "deleting"
	AppAuthStatusDeleted  = "deleted"
)

// Whether a base's grants match its tables
const (
	GrantsInStep  = "in_step"
	GrantsPending = "pending"
)

// WorkspaceAuthRealm is a workspace's realm in sereni-auth. No foreign key to workspaces: the row must outlive
// a deleted workspace until its realm is deleted.
type WorkspaceAuthRealm struct{}

func (WorkspaceAuthRealm) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".workspace_auth_realm", prefix)
}

func (tbl WorkspaceAuthRealm) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "workspace_id", DataType: "varchar", NotNull: true},
			// ws_ + 10 characters; also the realm name
			{Name: "public_id", DataType: "varchar(16)", NotNull: true, Unique: true},
			// Which sereni-auth deployment holds the realm; one value in Phase 1
			{Name: "auth_instance", DataType: "varchar", NotNull: true, DefaultValue: StrPtr("'default'")},
			{Name: "status", DataType: "varchar(16)", NotNull: true, DefaultValue: StrPtr("'enabling'")},
			{Name: "last_error", DataType: "text"},
			{Name: "enabled_by", DataType: "varchar"},
			CreateTimestampColumn("enabled_at", false, true),
			{Name: "updated_by", DataType: "varchar"},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"workspace_id"},
	}
}

func (tbl WorkspaceAuthRealm) CheckConstraints(prefix string) []string {
	table := tbl.TableName(prefix)
	return []string{
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT workspace_auth_realm_public_id_format CHECK (public_id ~ '^ws_[0-9a-z]{10}$')`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT workspace_auth_realm_status CHECK (status IN ('enabling','on','off','failed','deleting','deleted'))`, table),
	}
}

// WorkspaceAuthSettings holds the app login settings shared by every base of a workspace that sereni-auth
// does not keep
type WorkspaceAuthSettings struct{}

func (WorkspaceAuthSettings) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".workspace_auth_settings", prefix)
}

func (tbl WorkspaceAuthSettings) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "workspace_id", DataType: "varchar", NotNull: true},
			// Mirrors the realm's signup_requires_activation
			{Name: "require_email_verification", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("true")},
			{Name: "sender_name", DataType: "varchar"},
			// verify_invited_users, verify_added_users and the link lifetimes are added by CheckConstraints, so that databases made
			// before them get them too
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"workspace_id"},
	}
}

// CheckConstraints adds the email settings, with their defaults for workspaces that already have a row
func (tbl WorkspaceAuthSettings) CheckConstraints(prefix string) []string {
	table := tbl.TableName(prefix)
	return []string{
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS verify_invited_users boolean NOT NULL DEFAULT true`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS verify_added_users boolean NOT NULL DEFAULT true`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS invite_link_days integer NOT NULL DEFAULT 7`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS verify_link_days integer NOT NULL DEFAULT 7`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS reset_link_hours integer NOT NULL DEFAULT 1`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT workspace_auth_settings_link_lifetimes CHECK (
			invite_link_days BETWEEN 1 AND 30 AND verify_link_days BETWEEN 1 AND 30 AND reset_link_hours BETWEEN 1 AND 72)`, table),
		// App access: who may use each app. Rows that exist when the column is added get every_app, so nobody
		// is locked out; workspaces that turn app login on later start on chosen (appauth inserts it).
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS app_access varchar(16) NOT NULL DEFAULT 'every_app'`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT workspace_auth_settings_app_access CHECK (
			app_access IN ('every_app','with_role','chosen'))`, table),
		// The last "give current users access" job: it switches app_access to access_job_target when done
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS access_job_state varchar(16)`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS access_job_target varchar(16)`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS access_job_users integer NOT NULL DEFAULT 0`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS access_job_error text`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS access_job_at timestamptz`, table),
		// Settings moved from each base. NULL: not saved for the workspace yet, so each base keeps its own
		// (base_auth_settings); once an owner saves them, they apply to every base.
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS allowed_origins jsonb`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS default_roles jsonb`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS anonymous_for_signed_in boolean`, table),
		// Whether the roles of the workspace's bases were copied into workspace_app_role (once)
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS roles_imported boolean NOT NULL DEFAULT false`, table),
	}
}

// WorkspaceAppRole is a custom role of the workspace's app users: one list for every base. It is the source
// of truth; each base's application in sereni-auth holds a copy, with the base's own rules.
type WorkspaceAppRole struct{}

func (WorkspaceAppRole) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".workspace_app_role", prefix)
}

func (tbl WorkspaceAppRole) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "workspace_id", DataType: "varchar", NotNull: true},
			{Name: "name", DataType: "varchar(40)", NotNull: true},
			{Name: "description", DataType: "text"},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"workspace_id", "name"},
	}
}

// BaseAuthApp is a base's application in sereni-auth (client_id = the base's bs_ public ID)
type BaseAuthApp struct{}

func (BaseAuthApp) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_auth_app", prefix)
}

func (tbl BaseAuthApp) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "base_id", DataType: "varchar", NotNull: true},
			{Name: "workspace_id", DataType: "varchar", NotNull: true},
			{Name: "client_id", DataType: "varchar(16)", NotNull: true},
			{Name: "status", DataType: "varchar(16)", NotNull: true, DefaultValue: StrPtr("'enabling'")},
			{Name: "grants_state", DataType: "varchar(16)", NotNull: true, DefaultValue: StrPtr("'pending'")},
			// IDs of the tables whose grants sereni-auth has; a table missing here has grants pending
			{Name: "synced_tables", DataType: "jsonb", NotNull: true, DefaultValue: StrPtr("'[]'::jsonb")},
			{Name: "last_error", DataType: "text"},
			{Name: "enabled_by", DataType: "varchar"},
			CreateTimestampColumn("enabled_at", false, true),
			{Name: "updated_by", DataType: "varchar"},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"base_id"},
		Indexes: []models.IndexDefinition{
			{Name: "idx_base_auth_app_workspace_id", Columns: []string{"workspace_id"}},
		},
		ForeignKeys: []models.ForeignKeyDef{
			{
				Name:              "fk_base_auth_app_base_id",
				Columns:           []string{"base_id"},
				ReferencedTable:   fmt.Sprintf("\"%s\".bases", prefix),
				ReferencedColumns: []string{"id"},
				OnDelete:          "CASCADE",
			},
		},
	}
}

func (tbl BaseAuthApp) CheckConstraints(prefix string) []string {
	table := tbl.TableName(prefix)
	return []string{
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT base_auth_app_status CHECK (status IN ('enabling','on','off','failed','deleting'))`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT base_auth_app_grants_state CHECK (grants_state IN ('in_step','pending'))`, table),
		fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT base_auth_app_synced_tables_array CHECK (jsonb_typeof(synced_tables) = 'array')`, table),
	}
}

// BaseAuthSettings holds a base's app login settings that only SereniBase keeps
type BaseAuthSettings struct{}

func (BaseAuthSettings) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_auth_settings", prefix)
}

func (tbl BaseAuthSettings) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "base_id", DataType: "varchar", NotNull: true},
			// Arrays of strings, kept as jsonb
			{Name: "default_roles", DataType: "jsonb", NotNull: true, DefaultValue: StrPtr("'[]'::jsonb")},
			{Name: "anonymous_for_signed_in", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("true")},
			{Name: "redirect_urls", DataType: "jsonb", NotNull: true, DefaultValue: StrPtr("'[]'::jsonb")},
			{Name: "allowed_origins", DataType: "jsonb", NotNull: true, DefaultValue: StrPtr("'[]'::jsonb")},
			// Set when an owner first saves Login settings; the Overview checklist reads it
			CreateTimestampColumn("saved_at", false, true),
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"base_id"},
		ForeignKeys: []models.ForeignKeyDef{
			{
				Name:              "fk_base_auth_settings_base_id",
				Columns:           []string{"base_id"},
				ReferencedTable:   fmt.Sprintf("\"%s\".bases", prefix),
				ReferencedColumns: []string{"id"},
				OnDelete:          "CASCADE",
			},
		},
	}
}

// AuthEmailTemplate overrides one of the emails sent to app users of a workspace. A missing row uses the
// built-in default.
type AuthEmailTemplate struct{}

func (AuthEmailTemplate) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".auth_email_template", prefix)
}

func (tbl AuthEmailTemplate) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "workspace_id", DataType: "varchar", NotNull: true},
			// verify_email, reset_password, welcome or invite
			{Name: "kind", DataType: "varchar(32)", NotNull: true},
			{Name: "subject", DataType: "varchar", NotNull: true},
			{Name: "body_html", DataType: "text", NotNull: true},
			{Name: "body_text", DataType: "text"},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"workspace_id", "kind"},
	}
}

// BaseStorage holds a base's Storage API switch, its allowed actions and limits
type BaseStorage struct{}

func (BaseStorage) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_storage", prefix)
}

func (tbl BaseStorage) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "base_id", DataType: "varchar", NotNull: true},
			{Name: "enabled", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("false")},
			{Name: "allow_upload", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("true")},
			{Name: "allow_download", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("true")},
			{Name: "allow_delete", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("false")},
			{Name: "max_file_mb", DataType: "integer", NotNull: true, DefaultValue: StrPtr("10")},
			// File extensions or MIME types, e.g. ["image/*", ".pdf"]; empty allows any type
			{Name: "allowed_types", DataType: "jsonb", NotNull: true, DefaultValue: StrPtr("'[]'::jsonb")},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"base_id"},
		ForeignKeys: []models.ForeignKeyDef{{
			Name: "fk_base_storage_base_id", Columns: []string{"base_id"},
			ReferencedTable: fmt.Sprintf("\"%s\".bases", prefix), ReferencedColumns: []string{"id"}, OnDelete: "CASCADE",
		}},
	}
}

// BaseStorageFolder is a storage folder of a base. Each folder has its own grants (storage.<name>:...).
type BaseStorageFolder struct{}

func (BaseStorageFolder) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_storage_folder", prefix)
}

func (tbl BaseStorageFolder) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "base_id", DataType: "varchar", NotNull: true},
			{Name: "name", DataType: "varchar(48)", NotNull: true},
			// Anyone may load the folder's files, without a key
			{Name: "public", DataType: "boolean", NotNull: true, DefaultValue: StrPtr("false")},
			{Name: "created_by", DataType: "varchar"},
			CreateTimestampColumn("created_time", true, false),
		},
		PrimaryKey: []string{"base_id", "name"},
		ForeignKeys: []models.ForeignKeyDef{{
			Name: "fk_base_storage_folder_base_id", Columns: []string{"base_id"},
			ReferencedTable: fmt.Sprintf("\"%s\".bases", prefix), ReferencedColumns: []string{"id"}, OnDelete: "CASCADE",
		}},
	}
}

// Statements add the columns newer than the table. They can run on every start.
func (tbl BaseStorageFolder) Statements(prefix string) []string {
	return []string{fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS public boolean NOT NULL DEFAULT false`, tbl.TableName(prefix))}
}

// BaseStorageFile is a file an app stored in a folder through the base API. The file itself is in the storage
// service at object_key, which is new for every upload.
type BaseStorageFile struct{}

func (BaseStorageFile) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_storage_file", prefix)
}

func (tbl BaseStorageFile) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "base_id", DataType: "varchar", NotNull: true},
			{Name: "folder", DataType: "varchar(48)", NotNull: true},
			// The path within the folder, as the app sent it
			{Name: "path", DataType: "varchar(512)", NotNull: true},
			{Name: "object_key", DataType: "varchar", NotNull: true},
			// The app user who uploaded it; null for secret keys and Anonymous
			{Name: "owner_id", DataType: "varchar"},
			{Name: "content_type", DataType: "varchar(255)", NotNull: true},
			{Name: "size", DataType: "integer", NotNull: true},
			CreateTimestampColumn("created_time", true, false),
			CreateTimestampColumn("last_modified_time", true, false),
		},
		PrimaryKey: []string{"base_id", "folder", "path"},
		ForeignKeys: []models.ForeignKeyDef{{
			Name: "fk_base_storage_file_folder", Columns: []string{"base_id", "folder"},
			ReferencedTable: fmt.Sprintf("\"%s\".base_storage_folder", prefix), ReferencedColumns: []string{"base_id", "name"}, OnDelete: "CASCADE",
		}},
	}
}

// Statements queue the stored file for deletion when its record goes: deleted, replaced, or removed with its
// folder or base. They can run on every start.
func (tbl BaseStorageFile) Statements(prefix string) []string {
	return []string{
		fmt.Sprintf(`CREATE OR REPLACE FUNCTION "%[1]s".base_storage_file_queue_deletion() RETURNS trigger AS $$
BEGIN
	INSERT INTO %[2]s (object_key) VALUES (OLD.object_key) ON CONFLICT (object_key) DO UPDATE SET delete_after = now();
	RETURN NULL;
END $$ LANGUAGE plpgsql`, prefix, BaseStorageDeletion{}.TableName(prefix)),
		fmt.Sprintf(`DROP TRIGGER IF EXISTS sb_storage_file_deleted ON %s`, tbl.TableName(prefix)),
		fmt.Sprintf(`CREATE TRIGGER sb_storage_file_deleted AFTER DELETE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".base_storage_file_queue_deletion()`,
			tbl.TableName(prefix), prefix),
		fmt.Sprintf(`DROP TRIGGER IF EXISTS sb_storage_file_replaced ON %s`, tbl.TableName(prefix)),
		fmt.Sprintf(`CREATE TRIGGER sb_storage_file_replaced AFTER UPDATE OF object_key ON %s FOR EACH ROW
WHEN (OLD.object_key IS DISTINCT FROM NEW.object_key) EXECUTE FUNCTION "%s".base_storage_file_queue_deletion()`,
			tbl.TableName(prefix), prefix),
	}
}

// BaseStorageDeletion is the queue of stored files to delete from the storage service
type BaseStorageDeletion struct{}

func (BaseStorageDeletion) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_storage_deletion", prefix)
}

func (tbl BaseStorageDeletion) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "object_key", DataType: "varchar", NotNull: true},
			{Name: "delete_after", DataType: "timestamptz", NotNull: true, DefaultValue: StrPtr("now()")},
		},
		PrimaryKey: []string{"object_key"},
	}
}

// BaseAuthAppDeletion is the queue of applications to delete in sereni-auth: a trigger adds one whenever a
// base_auth_app row goes, with its base or its workspace, so the client_id is not lost with the row.
type BaseAuthAppDeletion struct{}

func (BaseAuthAppDeletion) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".base_auth_app_deletion", prefix)
}

func (tbl BaseAuthAppDeletion) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "realm", DataType: "varchar(16)", NotNull: true},
			{Name: "client_id", DataType: "varchar", NotNull: true},
			{Name: "attempts", DataType: "integer", NotNull: true, DefaultValue: StrPtr("0")},
			{Name: "last_error", DataType: "text"},
			CreateTimestampColumn("created_time", true, false),
		},
		PrimaryKey: []string{"realm", "client_id"},
	}
}

// DeletionStatements install the triggers that keep sereni-auth in step with deletes: a deleted base_auth_app
// row (its base or workspace deleted) queues its application, and a deleted workspace marks its realm
// "deleting". They catch every path, cascades included, and can run on every start.
func (tbl BaseAuthAppDeletion) DeletionStatements(prefix string) []string {
	apps := BaseAuthApp{}.TableName(prefix)
	realms := WorkspaceAuthRealm{}.TableName(prefix)
	workspaces := Workspace{}.TableName(prefix)
	return []string{
		fmt.Sprintf(`CREATE OR REPLACE FUNCTION "%[1]s".base_auth_app_queue_deletion() RETURNS trigger AS $$
BEGIN
	INSERT INTO %[2]s (realm, client_id)
	SELECT r.public_id, OLD.client_id FROM %[3]s r WHERE r.workspace_id = OLD.workspace_id
	ON CONFLICT (realm, client_id) DO NOTHING;
	RETURN NULL;
END $$ LANGUAGE plpgsql`, prefix, tbl.TableName(prefix), realms),
		fmt.Sprintf(`DROP TRIGGER IF EXISTS sb_auth_app_deleted ON %s`, apps),
		fmt.Sprintf(`CREATE TRIGGER sb_auth_app_deleted AFTER DELETE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".base_auth_app_queue_deletion()`, apps, prefix),
		fmt.Sprintf(`CREATE OR REPLACE FUNCTION "%[1]s".workspace_auth_realm_mark_deleting() RETURNS trigger AS $$
BEGIN
	UPDATE %[2]s SET status = 'deleting', last_error = NULL, last_modified_time = now()
	WHERE workspace_id = OLD.id::text AND status <> 'deleted';
	RETURN NULL;
END $$ LANGUAGE plpgsql`, prefix, realms),
		fmt.Sprintf(`DROP TRIGGER IF EXISTS sb_workspace_deleted ON %s`, workspaces),
		fmt.Sprintf(`CREATE TRIGGER sb_workspace_deleted AFTER DELETE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".workspace_auth_realm_mark_deleting()`, workspaces, prefix),
	}
}
