// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "strings"

// Kinds of a table split
const (
	SplitKindRows    = "rows"
	SplitKindColumns = "columns"
)

// SplitTableRequest is the body of POST /table/:id/split and /table/:id/split/preview. What is split off is taken out
// of the source table and put in a new table.
type SplitTableRequest struct {
	// Kind is "rows" or "columns"
	Kind string `json:"kind" binding:"required,oneof=rows columns"`
	// NewTableTitle is the name of the new table (3 to 50 characters, not used in the base yet). Left out, the next free
	// name is generated: "<table> – split 1", "<table> – split 2" ...
	NewTableTitle string `json:"new_table_title,omitempty"`
	// NameOnly (preview only): just give or check the name of the new table, without reading any rows
	NameOnly bool `json:"name_only,omitempty"`
	// Filter chooses the rows (kind rows): the conditions of a table view filter, joined from first to last
	Filter *ExportTableFilter `json:"filter,omitempty"`
	// ColumnIDs are the fields to split off (kind columns)
	ColumnIDs []string `json:"column_ids,omitempty"`
	// RemoveFromSource (default true): false leaves the rows or fields in the source table as well
	RemoveFromSource *bool `json:"remove_from_source,omitempty"`
	// IncludeData (kind columns, default true): false makes the new table with empty fields and deletes the values
	IncludeData *bool `json:"include_data,omitempty"`
}

// RemovesFromSource tells whether what is split off is taken out of the source table
func (r SplitTableRequest) RemovesFromSource() bool {
	return r.RemoveFromSource == nil || *r.RemoveFromSource
}

// WithData tells whether the values of the split off fields go to the new table
func (r SplitTableRequest) WithData() bool {
	return r.IncludeData == nil || *r.IncludeData
}

// SplitPreviewColumn is a field of the new table in a preview
type SplitPreviewColumn struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	UIDT  string `json:"uidt"`
}

// SplitPreviewTable is what the new table will hold
type SplitPreviewTable struct {
	Title       string                   `json:"title"`
	ColumnCount int                      `json:"column_count"`
	RowCount    int                      `json:"row_count"`
	Columns     []SplitPreviewColumn     `json:"columns"`
	SampleRows  []map[string]interface{} `json:"sample_rows"`
}

// SplitPreviewResponse is the dry run of a split: nothing is written. Errors stop the split; warnings do not.
type SplitPreviewResponse struct {
	Kind        string            `json:"kind"`
	TotalRows   int               `json:"total_rows"`
	MatchedRows int               `json:"matched_rows"`
	NewTable    SplitPreviewTable `json:"new_table"`
	Errors      []string          `json:"errors"`
	Warnings    []string          `json:"warnings"`
}

// SplitTableResponse is the result of a split
type SplitTableResponse struct {
	Kind string `json:"kind"`
	// Count is how many rows or fields were split off
	Count    int           `json:"count"`
	NewTable TableResponse `json:"new_table"`
	Warnings []string      `json:"warnings"`
}

// SplitTableError says why a split cannot be done, in words for the user
type SplitTableError struct {
	Problems []string
}

func (e *SplitTableError) Error() string {
	return "the table cannot be split: " + strings.Join(e.Problems, "; ")
}
