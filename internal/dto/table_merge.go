// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "strings"

// Kinds of a table merge
const (
	MergeKindRows    = "rows"
	MergeKindColumns = "columns"
)

// Values of a MergeTableInput.ColumnMap entry besides the id of a column of the base table
const (
	MergeMapNew  = "new"  // the column is added to the result as a new column
	MergeMapSkip = "skip" // the column is not merged
)

// Values of MergeTablesRequest.Unmatched (the kind of join of a columns merge into a new table)
const (
	MergeUnmatchedKeep = "keep" // all rows of the base table; one without a partner has empty values (LEFT JOIN)
	MergeUnmatchedDrop = "drop" // only rows that have a partner (INNER JOIN)
	MergeUnmatchedAll  = "all"  // all rows of both tables (FULL JOIN)
)

// Values of MergeMatch.Mode
const (
	MergeMatchPosition = "position" // first row with first row, second with second… (default)
	MergeMatchColumn   = "column"   // rows with the same value in two columns go together
)

// MergeMatch says how the rows of the two tables are put together in a columns merge
type MergeMatch struct {
	// Mode is "position" (default) or "column"
	Mode string `json:"mode,omitempty"`
	// BaseColumnID is the field of the base table that is compared (mode "column")
	BaseColumnID string `json:"base_column_id,omitempty"`
	// ColumnID is the field of the other table that is compared with it (mode "column")
	ColumnID string `json:"column_id,omitempty"`
}

// MergeTableInput is one table that takes part in a merge, with what is taken from it
type MergeTableInput struct {
	TableID string `json:"table_id" binding:"required"`
	// Filter chooses the rows of this table that are merged (default: all rows)
	Filter *ExportTableFilter `json:"filter,omitempty"`
	// ColumnIDs chooses the fields that are merged (default: all that can be merged). For a columns merge these are the
	// fields brought into the base table.
	ColumnIDs []string `json:"column_ids,omitempty"`
	// ColumnMap (rows merge, tables other than the base): field id -> the id of the base field it goes to, "new" or
	// "skip". A field that is not listed goes to the base field with the same name and type, or becomes a new field.
	ColumnMap map[string]string `json:"column_map,omitempty"`
}

// MergeTablesRequest is the body of POST /table/:id/merge and /table/:id/merge/preview. :id is "this table"; it must be
// one of Tables.
type MergeTablesRequest struct {
	// Kind is "rows" (stack the rows) or "columns" (add the fields of the other tables next to the base table's)
	Kind string `json:"kind" binding:"required,oneof=rows columns"`
	// Tables are every table that is merged, this table included (at least two)
	Tables []MergeTableInput `json:"tables" binding:"required"`
	// NewTableTitle is the name of the new table everything is merged into when there is no TargetTableID (3 to 50
	// characters, not used in the base yet); its fields are the base table's (this table's). Left out, the next free name
	// is generated: "<table> – merged 1", "<table> – merged 2" ...
	NewTableTitle string `json:"new_table_title,omitempty"`
	// NameOnly (preview only): just give or check the name of the new table, without reading any rows
	NameOnly bool `json:"name_only,omitempty"`
	// TargetTableID merges into one of Tables instead of a new table; that table is the base and keeps its rows
	TargetTableID string `json:"target_table_id,omitempty"`
	// Match (columns merge): how the rows of the two tables are put together (default: by position)
	Match *MergeMatch `json:"match,omitempty"`
	// Unmatched (columns merge): "keep" (default: all rows of the base table), "drop" (only rows that have a partner)
	// or "all" (all rows of both tables). "drop" and "all" need a new table.
	Unmatched string `json:"unmatched,omitempty" binding:"omitempty,oneof=keep drop all"`
	// DeleteData deletes what was merged from the tables it came from (never from the target). Default false.
	DeleteData bool `json:"delete_data,omitempty"`
}

// MergePreviewColumn is a field of the result in a preview. ID indexes the sample rows.
type MergePreviewColumn struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	UIDT      string `json:"uidt"`
	FromTable string `json:"from_table"`
	// New is true for a field that does not exist in the base table yet
	New bool `json:"new"`
}

// MergePreviewResult is what the target will hold
type MergePreviewResult struct {
	Title string `json:"title"`
	// Existing is true when the target is an existing table
	Existing    bool `json:"existing"`
	ColumnCount int  `json:"column_count"`
	// RowCount is how many rows the target has after the merge; AddedRows how many of them are new
	RowCount   int                      `json:"row_count"`
	AddedRows  int                      `json:"added_rows"`
	Columns    []MergePreviewColumn     `json:"columns"`
	SampleRows []map[string]interface{} `json:"sample_rows"`
	// SampleRowTables says which table each sample row comes from (same order as SampleRows)
	SampleRowTables []string `json:"sample_row_tables"`
}

// MergePreviewResponse is the dry run of a merge: nothing is written. Errors stop the merge; warnings do not.
type MergePreviewResponse struct {
	Kind     string             `json:"kind"`
	Result   MergePreviewResult `json:"result"`
	Errors   []string           `json:"errors"`
	Warnings []string           `json:"warnings"`
}

// MergeTablesResponse is the result of a merge
type MergeTablesResponse struct {
	Kind string `json:"kind"`
	// Table is the new table, or the target with its new fields
	Table     TableResponse `json:"table"`
	RowCount  int           `json:"row_count"`
	AddedRows int           `json:"added_rows"`
	Warnings  []string      `json:"warnings"`
}

// MergeTablesError says why a merge cannot be done, in words for the user
type MergeTablesError struct {
	Problems []string
}

func (e *MergeTablesError) Error() string {
	return "the tables cannot be merged: " + strings.Join(e.Problems, "; ")
}
