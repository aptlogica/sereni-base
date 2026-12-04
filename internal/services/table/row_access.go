// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"errors"
	"fmt"

	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/rowkey"
)

// Records of a user table are found only through the table's primary key columns. A record is named by its
// row key (see package rowkey); nothing here assumes a column named id.

// RowKeyField is the field added to every record returned to clients: the record's row key
const RowKeyField = "row_key"

// primaryKeyColumnsOfTable reads the key columns of a table given as "schema"."table"
func (s tableManagementService) primaryKeyColumnsOfTable(ctx context.Context, qualifiedTable string) ([]string, error) {
	rows, err := s.repo.TableService.GetByFunction(ctx, fmt.Sprintf("%s.%s", constant.MasterDatabase, keyColumnsFunctionName),
		map[string]interface{}{"p_table": qualifiedTable})
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read primary key")
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return textArray(rows[0][keyColumnsFunctionName]), nil
}

// tableKey returns the primary key of a table ("schema"."table"); a table without one is an error
func (s tableManagementService) tableKey(ctx context.Context, qualifiedTable string) (rowkey.Key, error) {
	cols, err := s.primaryKeyColumnsOfTable(ctx, qualifiedTable)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, app_errors.LogDatabaseError(rowkey.ErrEmptyKey, "table has no primary key")
	}
	return rowkey.Key(cols), nil
}

// rowKeyError turns a rowkey decoding failure into the invalid row id error
func rowKeyError(err error) error {
	if errors.Is(err, rowkey.ErrInvalid) {
		return app_errors.RowIDInvalid
	}
	return err
}

// keyFilter is the filter that selects the record with the given row key
func keyFilter(key rowkey.Key, rowKey string) (dbModels.ComplexFilter, error) {
	values, err := key.Decode(rowKey)
	if err != nil {
		return dbModels.ComplexFilter{}, rowKeyError(err)
	}
	filters := make([]dbModels.QueryFilter, len(key))
	for i, col := range key {
		filters[i] = dbModels.QueryFilter{Column: col, Operator: "eq", Value: values[i]}
	}
	return dbModels.ComplexFilter{Filters: filters, Logic: "AND"}, nil
}

// withRowKey adds the record's row key to the record; a record without its key values is returned as it is
func withRowKey(key rowkey.Key, record map[string]interface{}) map[string]interface{} {
	if record == nil {
		return record
	}
	if rk, err := key.EncodeRow(record); err == nil {
		record[RowKeyField] = rk
	}
	return record
}


// withRowKeys adds the row key to every record
func withRowKeys(key rowkey.Key, records []map[string]interface{}) []map[string]interface{} {
	for _, r := range records {
		withRowKey(key, r)
	}
	return records
}

// getRowByKey reads the record with the given row key; the record carries its row_key
func (s tableManagementService) getRowByKey(ctx context.Context, tableName string, rowKey string) (map[string]interface{}, error) {
	key, err := s.tableKey(ctx, tableName)
	if err != nil {
		return nil, err
	}
	where, err := keyFilter(key, rowKey)
	if err != nil {
		return nil, err
	}
	limit := 1
	records, err := s.repo.TableService.GetTableData(tableName, dbModels.QueryParams{Filters: where.Filters, Limit: &limit})
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to get row by key")
	}
	if len(records) == 0 {
		return nil, app_errors.RowNotFound
	}
	return withRowKey(key, records[0]), nil
}

// updateRowByKey writes data to the record with the given row key and returns the stored record with its row_key
func (s tableManagementService) updateRowByKey(ctx context.Context, tableName string, rowKey string, data map[string]interface{}) (map[string]interface{}, error) {
	key, err := s.tableKey(ctx, tableName)
	if err != nil {
		return nil, err
	}
	where, err := keyFilter(key, rowKey)
	if err != nil {
		return nil, err
	}
	updated, err := s.repo.TableService.UpdateByColumns(tableName, where, data)
	if err != nil {
		return nil, err
	}
	return withRowKey(key, updated), nil
}

// deleteRowByKey deletes the record with the given row key
func (s tableManagementService) deleteRowByKey(ctx context.Context, tableName string, rowKey string) error {
	key, err := s.tableKey(ctx, tableName)
	if err != nil {
		return err
	}
	where, err := keyFilter(key, rowKey)
	if err != nil {
		return err
	}
	_, err = s.repo.TableService.DeleteByColumns(tableName, where)
	return err
}

// deleteRowsByKeys deletes the records with the given row keys in one statement and returns how many were deleted
func (s tableManagementService) deleteRowsByKeys(ctx context.Context, tableName string, rowKeys []string) (int64, error) {
	key, err := s.tableKey(ctx, tableName)
	if err != nil {
		return 0, err
	}
	if len(key) == 1 {
		// One key column: the bulk delete of the data layer, matching the column's values
		ids := make([]interface{}, len(rowKeys))
		for i, rk := range rowKeys {
			values, err := key.Decode(rk)
			if err != nil {
				return 0, rowKeyError(err)
			}
			ids[i] = values[0]
		}
		return s.repo.BulkService.BulkDelete(tableName, ids, key[0])
	}
	cond, args, err := key.InPredicate("", rowKeys, 1)
	if err != nil {
		return 0, rowKeyError(err)
	}
	if s.repo.DB == nil {
		return 0, app_errors.DatabaseError
	}
	res, err := s.repo.DB.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s", tableName, cond), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
