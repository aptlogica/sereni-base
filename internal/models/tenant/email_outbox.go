// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package tenant

import (
	"fmt"

	"github.com/aptlogica/go-postgres-rest/pkg/models"
)

// Statuses of an email in the outbox
const (
	EmailStatusQueued = "queued" // waiting, being sent, or waiting for a retry
	EmailStatusSent   = "sent"
	EmailStatusFailed = "failed"
)

// EmailOutbox holds the emails to send, so a restart or a failed attempt doesn't lose them. It has no foreign
// keys: EMAIL_OUTBOX_DATABASE_URL can put it on another server. Read and written with SQL in
// internal/providers/email/outbox.go.
type EmailOutbox struct{}

func (EmailOutbox) TableName(prefix string) string {
	return fmt.Sprintf("\"%s\".email_outbox", prefix)
}

func (tbl EmailOutbox) TableSchema(prefix string) models.CreateTableRequest {
	return models.CreateTableRequest{
		Name: tbl.TableName(prefix),
		Columns: []models.ColumnDefinition{
			{Name: "id", DataType: "uuid", NotNull: true},
			{Name: "recipient", DataType: "varchar", NotNull: true},
			{Name: "subject", DataType: "text", NotNull: true},
			// Holds one-time links: emptied once the email is sent or has finally failed
			{Name: "body", DataType: "text", NotNull: true},
			{Name: "from_name", DataType: "varchar", NotNull: true, DefaultValue: StrPtr("''")},
			{Name: "kind", DataType: "varchar(32)", NotNull: true, DefaultValue: StrPtr("''")},
			// The user the email is about (app user or workspace member); empty for other emails
			{Name: "user_id", DataType: "varchar", NotNull: true, DefaultValue: StrPtr("''")},
			{Name: "status", DataType: "varchar(16)", NotNull: true, DefaultValue: StrPtr("'queued'")},
			{Name: "attempts", DataType: "integer", NotNull: true, DefaultValue: StrPtr("0")},
			{Name: "next_attempt_at", DataType: "timestamptz", NotNull: true, DefaultValue: StrPtr("now()")},
			// Not sent after this time, e.g. when its link or code has expired
			{Name: "expires_at", DataType: "timestamptz"},
			{Name: "last_error", DataType: "text"},
			{Name: "created_at", DataType: "timestamptz", NotNull: true, DefaultValue: StrPtr("now()")},
			{Name: "finished_at", DataType: "timestamptz"},
		},
		PrimaryKey: []string{"id"},
	}
}

// Statements create what CreateTableRequest can't: the indexes, the waiting emails' one covering only them
func (tbl EmailOutbox) Statements(prefix string) []string {
	table := tbl.TableName(prefix)
	return []string{
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_email_outbox_waiting ON %s (next_attempt_at) WHERE status = 'queued'`, table),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_email_outbox_user ON %s (user_id, created_at DESC) WHERE user_id <> ''`, table),
	}
}
