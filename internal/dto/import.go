// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import (
	"context"
)

type ImportSettings struct {
	RemoveDuplicateRecords bool `json:"remove_duplicate_records"`
	TrimSpaces             bool `json:"trim_extra_spaces"`
	RemoveEmptyRows        bool `json:"remove_empty_rows"`
}

type ColumnConfig struct {
	// Column identification
	ColumnName string `json:"column_name" mapstructure:"column_name"` // CSV column header / Database column name
	Title      string `json:"title" mapstructure:"title"`             // Display column name for the table

	// Data type information
	UIDT string `json:"uidt" mapstructure:"uidt"` // UI data type (text, number, email, date, etc.)

	// Optional metadata for the column (arbitrary JSON)
	Meta map[string]interface{} `json:"meta,omitempty" mapstructure:"meta"`
}

// CSVImportConfig is what the review of a csv import chose, by the name of each uploaded file. A file that is named has
// only the columns it lists imported (the ones left out were unchecked); a file that is not named is imported whole, with
// the detected types.
type CSVImportConfig struct {
	Tables map[string]CSVTableConfig `json:"tables"`
}

// CSVTableConfig is the columns chosen for one file of a csv import: the same fields the Single import sends
// (column_name, title, uidt, meta)
type CSVTableConfig struct {
	Columns []ColumnConfig `json:"columns"`
	// Settings are the cleaning switches of this file (the same three the Single import has). Without them the file is
	// read as before: blank rows are left out and repeated rows are kept
	Settings *ImportSettings `json:"settings,omitempty"`
}

type ImportConfig struct {
	Settings ImportSettings `json:"settings"`
	Columns  []ColumnConfig `json:"columns"`
}

type ImportTableRequest struct {
	BaseID      string `form:"base_id" json:"base_id" binding:"required"`
	WorkspaceID string `form:"workspace_id" json:"workspace_id" binding:"required"`
	TableName   string `form:"table_name" json:"table_name" binding:"required"`
	OrderIndex  int    `form:"order_index" json:"order_index"`
	CreatedBy   string `form:"created_by" json:"created_by,omitempty"`
}

type ImportTableResponse struct {
	ImportStats *ImportStatistics `json:"import_stats,omitempty"`
	TableModelViewResponse
}

type ImportStatistics struct {
	TotalRows            int    `json:"total_rows"`
	TotalColumns         int    `json:"total_columns"`
	ErrorRows            int    `json:"error_rows"`
	EmptyRows            int    `json:"empty_rows"`
	DuplicateRows        int    `json:"duplicate_rows"`
	EmptyRowsSkipped     int    `json:"empty_rows_skipped"`
	DuplicatesRemoved    int    `json:"duplicates_removed"`
	ErrorRowsFileContent string `json:"error_rows_file_content,omitempty"`
}

type ImportWithConfigRequest struct {
	BaseID      string       `form:"base_id" json:"base_id" binding:"required"`
	WorkspaceID string       `form:"workspace_id" json:"workspace_id" binding:"required"`
	Title       string       `form:"title" json:"title"`
	Description string       `form:"description" json:"description"`
	OrderIndex  float64      `form:"order_index" json:"order_index"`
	Config      ImportConfig `form:"config" json:"config"`
	CreatedBy   string       `form:"created_by" json:"created_by,omitempty"`
}

// Parameter objects to reduce function parameter counts (go:S107)
type AddColumnsWithConfigParams struct {
	Ctx           context.Context
	SchemaName    string
	Req           CreateTableRequest
	Headers       []string
	ColumnConfigs []ColumnConfig
	TableResp     TableResponse
}

type BuildRecordsWithConfigAndErrorsParams struct {
	DataRows      [][]string
	ColumnConfigs []ColumnConfig
	ColumnMap     map[int]ColumnResponse
	Req           CreateTableRequest
	Headers       []string
	Settings      ImportSettings
}
