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
	"slices"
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

// copyLinksQuery gives the copy the links of the original in one link field
const copyLinksQuery = `SELECT ` + constant.MasterDatabase + `.link_copy_row($1, $2, $3, $4, $5, $6, $7)`

// notDuplicatedTypes are the field types the insert leaves empty: links are copied after it, because they hold the key
// of the new record, and the others are calculated or set by the system. They can't be given as a value of the copy either.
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
// fields in req.Values replace the copied value. Links are copied where the original can keep them too (linkIsCopied);
// the record and its links are saved together or not at all.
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

	links, err := s.linksToCopy(ctx, schemaName, req.ModelID, tableName, columns, existing)
	if err != nil {
		return dto.RecordResponse{}, err
	}

	query, args := duplicateRowSQL(tableName, req, columns, existing, given)
	newID, err := s.insertCopy(ctx, query, args, links, req)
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

// insertCopy adds the copy and its links in one transaction and returns the Id of the copy. Its errors are the ones of
// the database; the transaction has ended when it returns, so the caller can run queries to explain them.
func (s tableManagementService) insertCopy(ctx context.Context, query string, args []interface{}, links []copiedLink, req dto.DuplicateRowRequest) (string, error) {
	tx, err := s.repo.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after the commit

	var newID string
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&newID); err != nil {
		return "", err
	}
	for _, l := range links {
		if _, err := tx.ExecContext(ctx, copyLinksQuery, l.source.TableName, l.source.ColumnName,
			l.target.TableName, l.targetColumn(), req.RowId, newID, req.CreatedBy); err != nil {
			return "", err
		}
	}
	return newID, tx.Commit()
}

// copiedLink is a link field whose links the copy gets too
type copiedLink struct {
	source, target linkSide
	oneWay         bool // a link inside one table, stored only on the record that has it
}

// targetColumn is the link field of the linked table, nil when the linked records don't store the link
func (l copiedLink) targetColumn() interface{} {
	if l.oneWay {
		return nil
	}
	return l.target.ColumnName
}

// linkIsCopied reports whether a copy gets the links of a field: only when a linked record can hold many links, as
// otherwise the original would lose them.
func linkIsCopied(info linkColumnInfo) bool {
	return constant.LinkIsMulti(oppositeEntityRole(info.EntityRole), info.RelationType)
}

// linksToCopy finds the link fields the copy gets, with both of their sides. Fields with incomplete settings are left
// out, and so are links from or to a table whose Id is not a number, which linking doesn't support.
func (s tableManagementService) linksToCopy(ctx context.Context, schemaName, modelID, tableName string, columns []dto.ColumnResponse, existing map[string]tableColumn) ([]copiedLink, error) {
	tables := map[string]map[string]tableColumn{tableName: existing}
	var out []copiedLink
	for _, c := range columns {
		info, ok := parseLinkMeta(c.Meta)
		if c.UIDT != uidtLinks || !ok || !linkIsCopied(info) || !canHoldLinks(existing, c.ColumnName) {
			continue
		}
		link, ok, err := s.copiedLinkOf(ctx, schemaName, modelID, c.ID.String(), info)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		target, read := tables[link.target.TableName]
		if !read {
			if target, err = s.tableColumns(ctx, link.target.TableName); err != nil {
				return nil, err
			}
			tables[link.target.TableName] = target
		}
		if canHoldLinks(target, link.target.ColumnName) {
			out = append(out, link)
		}
	}
	// Every copy locks the linked tables in the same order
	slices.SortStableFunc(out, func(a, b copiedLink) int { return strings.Compare(a.target.TableName, b.target.TableName) })
	return out, nil
}

// copiedLinkOf reads both sides of a link field; ok is false when its relation, or the other side, no longer exists
func (s tableManagementService) copiedLinkOf(ctx context.Context, schemaName, modelID, columnID string, info linkColumnInfo) (link copiedLink, ok bool, err error) {
	// Checked first, because resolveLinkSides reports a missing relation as a failure of the database
	_, err = s.relationshipService.GetRelationByID(ctx, info.RelationID, schemaName)
	if errors.Is(err, app_errors.InvalidPayload) {
		return copiedLink{}, false, nil
	}
	if err != nil {
		return copiedLink{}, false, err
	}
	source, target, relation, err := s.resolveLinkSides(ctx, schemaName, dto.UpdateRowDataLinksRequest{ModelID: modelID, ColumnId: columnID})
	if errors.Is(err, app_errors.TableNotFound) || errors.Is(err, app_errors.ColumnNotFound) {
		return copiedLink{}, false, nil
	}
	if err != nil {
		return copiedLink{}, false, err
	}
	return copiedLink{source: source, target: target, oneWay: isSingleColumnRelation(relation)}, true, nil
}

// canHoldLinks reports whether a table has the link column, and an Id that links can use
func canHoldLinks(table map[string]tableColumn, column string) bool {
	switch table[constant.PrimaryKeyIDColumn].dataType {
	case "bigint", "integer", "smallint":
		return table[column].dataType == "jsonb" && !table[column].unique
	}
	return false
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
