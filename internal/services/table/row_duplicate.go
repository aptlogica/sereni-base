// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/aptlogica/go-postgres-rest/pkg/database/postgres"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
)

// duplicateColumnsQuery reads the columns a table really has: name, type, and whether a unique index (the primary
// key, a unique key, or one added outside the app) uses the column
const duplicateColumnsQuery = `SELECT a.attname, format_type(a.atttypid, NULL),
	EXISTS (SELECT 1 FROM pg_index i WHERE i.indrelid = a.attrelid AND i.indisunique AND a.attnum = ANY (i.indkey::int2[]))
	FROM pg_attribute a WHERE a.attrelid = to_regclass($1) AND a.attnum > 0 AND NOT a.attisdropped`

const duplicateNotSavedMessage = "The copy was not saved. The record may have just been deleted, or an automation stopped the new record."

// notDuplicatedTypes are the field types a copy starts without: links belong to two records, and the others are
// calculated or set by the system. They can't be given as a value of the copy either.
var notDuplicatedTypes = map[string]bool{
	uidtLinks: true, uidtLookup: true, uidtRollup: true, uidtFormula: true,
	"createdTime": true, "lastModifiedTime": true, "createdBy": true, "lastModifiedBy": true,
}

// tableColumn is a column as Postgres has it
type tableColumn struct {
	dataType string
	unique   bool
}

// DuplicateRow adds a copy of a record to its table. The values are copied inside the database, so they arrive exactly
// as they are; attachments keep pointing to the same stored files. Fields of the primary key and of unique keys are not
// copied: they are left empty unless req.Values (by column ID) gives them, as it must for a custom primary key. Other
// fields in req.Values replace the copied value.
func (s tableManagementService) DuplicateRow(ctx context.Context, schemaName string, req dto.DuplicateRowRequest) (dto.RecordResponse, error) {
	model, err := s.modelService.GetModelByID(ctx, schemaName, req.ModelID)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	columns, err := s.GetColumnsByModelID(ctx, schemaName, req.ModelID)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	if err := checkDuplicateValues(columns, req.Values); err != nil {
		return dto.RecordResponse{}, err
	}
	given, err := s.rowValuesByName(ctx, schemaName, req.Values)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	if err := FillGeneratedUUIDs(autoUUIDColumnsOf(columns), given); err != nil {
		return dto.RecordResponse{}, err
	}

	tableName := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	if _, err := s.getRowByID(ctx, tableName, req.RowId); err != nil {
		return dto.RecordResponse{}, err
	}
	if err := s.checkKeyValues(ctx, schemaName, model, 0, given); err != nil {
		return dto.RecordResponse{}, err
	}
	existing, err := s.tableColumns(ctx, tableName)
	if err != nil {
		return dto.RecordResponse{}, err
	}

	// An Id that is a UUID is made here, so it doesn't depend on the column having a default
	if existing[constant.PrimaryKeyIDColumn].dataType == "uuid" && given[constant.PrimaryKeyIDColumn] == nil {
		newUUID, err := NewUUID(constant.UUIDVersionDefault)
		if err != nil {
			return dto.RecordResponse{}, err
		}
		given[constant.PrimaryKeyIDColumn] = newUUID.String()
	}

	query, args := duplicateRowSQL(tableName, req, columns, existing, given)
	var newID string
	err = s.repo.DB.QueryRow(query, args...).Scan(&newID)
	if errors.Is(err, sql.ErrNoRows) {
		return dto.RecordResponse{}, app_errors.WithMessage(app_errors.DatabaseError, duplicateNotSavedMessage)
	}
	if err != nil {
		return dto.RecordResponse{}, WithDatabaseReason(s.keyWriteError(ctx, schemaName, model.Alias, err, "failed to duplicate record"), err)
	}

	record, err := s.getRowByID(ctx, tableName, newID)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	return dto.RecordResponse{Record: record}, nil
}

// checkDuplicateValues refuses values for fields of another table and for fields that can't be given to a copy.
// Attachments are refused because a cell holds the storage path of its files, which must never come from the client.
func checkDuplicateValues(columns []dto.ColumnResponse, values map[string]interface{}) error {
	types := make(map[string]string, len(columns))
	for _, c := range columns {
		types[c.ID.String()] = c.UIDT
	}
	for id := range values {
		uidt, ok := types[id]
		if !ok {
			return app_errors.ColumnNotFound
		}
		if notDuplicatedTypes[uidt] || uidt == uidtAttachment {
			return app_errors.UpdateNotAllowed
		}
	}
	return nil
}

// tableColumns returns the columns a table has in Postgres, by name
func (s tableManagementService) tableColumns(ctx context.Context, tableName string) (map[string]tableColumn, error) {
	rows, err := s.repo.DB.QueryContext(ctx, duplicateColumnsQuery, tableName)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read the columns of the table")
	}
	defer rows.Close()

	out := map[string]tableColumn{}
	for rows.Next() {
		var name string
		var c tableColumn
		if err := rows.Scan(&name, &c.dataType, &c.unique); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read a column of the table")
		}
		out[name] = c
	}
	if err := rows.Err(); err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read the columns of the table")
	}
	return out, nil
}

// duplicateRowSQL builds the statement that inserts the copy. Every field is listed, also the ones left empty, so
// Postgres doesn't fill in the default of a field that is blank in the copy.
func duplicateRowSQL(tableName string, req dto.DuplicateRowRequest, columns []dto.ColumnResponse, existing map[string]tableColumn, given map[string]interface{}) (string, []interface{}) {
	args := []interface{}{req.RowId, req.CreatedBy}
	to := []string{`"created_by"`, `"last_modified_by"`, `"created_time"`, `"last_modified_time"`}
	from := []string{"$2::text", "$2::text", "timezone('UTC', now())", "timezone('UTC', now())"}
	// A number Id always comes from the counter of the table
	if existing[constant.PrimaryKeyIDColumn].dataType == "uuid" {
		args = append(args, given[constant.PrimaryKeyIDColumn])
		to = append(to, quoteIdentifier(constant.PrimaryKeyIDColumn))
		from = append(from, fmt.Sprintf("$%d::uuid", len(args)))
	}

	for _, c := range columns {
		column, ok := existing[c.ColumnName]
		system := c.System != nil && *c.System && !isLegacyTitle(c)
		if !ok || system || c.ColumnName == constant.PrimaryKeyIDColumn || notDuplicatedTypes[c.UIDT] {
			continue
		}
		name := quoteIdentifier(c.ColumnName)
		value, isGiven := given[c.ColumnName]
		to = append(to, name)
		switch {
		case isGiven:
			args = append(args, postgres.ConvertToPostgresArray(value))
			from = append(from, fmt.Sprintf("$%d::%s", len(args), column.dataType))
		case column.unique:
			from = append(from, "NULL")
		default:
			from = append(from, name)
		}
	}
	return fmt.Sprintf(`INSERT INTO %[1]s (%[2]s) SELECT %[3]s FROM %[1]s WHERE "id" = $1 RETURNING "id"::text`,
		tableName, strings.Join(to, ", "), strings.Join(from, ", ")), args
}
