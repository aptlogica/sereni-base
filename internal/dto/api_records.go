// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "time"

// APILinkWrite sets a link field of a record: Targets are the row keys of all the records it then links to
type APILinkWrite struct {
	ColumnID  string
	Targets   []string
	UpdatedBy string
}

// APINumberChange adds By (a decimal number, may be negative) to a number field; an empty field counts as 0
type APINumberChange struct {
	By string
	// Places rounds the result to this many decimals; -1 keeps them all
	Places int
}

// APIRecordUpdate is one record of a public API update: the record's id and its new values by column name
type APIRecordUpdate struct {
	RowID  string
	Values map[string]interface{}
	// Add changes number fields by an amount, by column name
	Add   map[string]APINumberChange
	Links []APILinkWrite
	// UnchangedSince refuses the write when the record's last modified time is another
	UnchangedSince *time.Time
}
