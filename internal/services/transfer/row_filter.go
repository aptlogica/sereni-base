// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import "github.com/aptlogica/sereni-base/internal/dto"

// The row filter of an export, for the split and the merge of tables. Both refuse a filter on a link or a lookup before
// they come here, so the link texts and the fields the lookups show are not needed.

// ValidateRowFilter lists, in words for the user, what is wrong with the conditions of one table's filter. It is empty
// when the filter is fine.
func ValidateRowFilter(title string, columns []dto.ColumnResponse, f dto.ExportTableFilter) []string {
	return validateTableFilter(title, columns, f, nil)
}

// FilterRecordsByConditions keeps the records that match a row filter, in order.
func FilterRecordsByConditions(records []map[string]interface{}, columns []dto.ColumnResponse, f dto.ExportTableFilter) []map[string]interface{} {
	return filterRecords(records, columns, f, nil, nil)
}
