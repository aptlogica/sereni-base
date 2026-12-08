// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"errors"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
)

// ddlLimits are set at the start of every schema-change transaction that rebuilds a key (primary key, unique
// key). Such a change scans the table under a lock; without limits one slow change blocks every read and
// write on the table. SET LOCAL ends with the transaction, so the pool's connections are not changed.
// (Check constraints use their own, shorter checkLimits.)
var ddlLimits = []string{"SET LOCAL lock_timeout = '10s'", "SET LOCAL statement_timeout = '30s'"}

// withDDLLimits puts ddlLimits in front of the statements of one transaction
func withDDLLimits(statements ...string) []string {
	return append(append([]string{}, ddlLimits...), statements...)
}

// schemaTimeoutMessage is what the user is told when a schema change hit a limit
const schemaTimeoutMessage = "The table is busy, or too large to change within the time limit. Nothing was changed. Try again shortly."

// ddlTimeoutError returns kind, marked as a schema-change timeout, when err is a lock or statement timeout;
// otherwise nil. kind keeps the error the app already maps to a response, so the dashboard answers as before.
func ddlTimeoutError(kind, err error) error {
	if !app_errors.IsSchemaChangeTimeout(err) {
		return nil
	}
	return app_errors.WithMessage(errors.Join(kind, app_errors.SchemaChangeTimedOut), schemaTimeoutMessage)
}
