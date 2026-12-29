// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/utils/fieldrules"
	"github.com/aptlogica/sereni-base/internal/utils/helpers"
)

// normalizeRowID checks that a row key is given and returns it without surrounding spaces. Whether it fits the
// table's key columns is checked where it is used (rowkey.Key.Decode), because that depends on the table.
func normalizeRowID(id string) (string, error) {
	normalized, ok := helpers.NormalizeRowID(id)
	if !ok {
		return "", app_errors.RowIDInvalid
	}
	return normalized, nil
}

// UpdateRowValues saves several fields of one record (values by column ID) in one statement. Every value is
// checked first, including the record's primary key as a whole, so the record is either fully updated or left
// as it was.
func (s tableManagementService) UpdateRowValues(
	ctx context.Context,
	schemaName,
	modelID string,
	rowID string,
	values map[string]interface{},
	updatedBy string,
) (dto.RecordResponse, error) {
	rowID, err := normalizeRowID(rowID)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	if len(values) == 0 {
		return dto.RecordResponse{}, nil
	}

	byName, err := s.rowValuesByName(ctx, schemaName, values)
	if err != nil {
		return dto.RecordResponse{}, err
	}

	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return dto.RecordResponse{}, err
	}

	if err := s.checkAppUsers(ctx, schemaName, model.BaseID.String(), values); err != nil {
		return dto.RecordResponse{}, err
	}

	// Key fields: name the field when it is left empty and the record that already holds the key
	if err := s.checkKeyValues(ctx, schemaName, model, rowID, byName); err != nil {
		return dto.RecordResponse{}, err
	}

	data := make(map[string]interface{}, len(byName)+2)
	for name, value := range byName {
		data[fmt.Sprintf(QuotedColumnFormat, name)] = value
	}
	data["last_modified_by"] = updatedBy
	data["last_modified_time"] = time.Now().UTC()

	tableName := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	record, err := s.updateRowByKey(ctx, tableName, rowID, data)
	if err != nil {
		return dto.RecordResponse{}, s.keyWriteError(ctx, schemaName, model.Alias, err, "failed to update record for column")
	}
	return dto.RecordResponse{Record: record}, nil
}

// UpsertRowValues creates a record with values (column ID -> value) when rowID is empty, otherwise updates that
// record. Used by POST /row/data/insert.
func (s tableManagementService) UpsertRowValues(
	ctx context.Context,
	schemaName,
	modelID string,
	rowID string,
	values map[string]interface{},
	user string,
) (dto.RecordResponse, error) {
	if strings.TrimSpace(rowID) != "" {
		return s.UpdateRowValues(ctx, schemaName, modelID, rowID, values, user)
	}
	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	return s.insertRowValues(ctx, schemaName, model, values, user, user)
}

// rowValuesByName checks that every column (by ID) can be written and returns the values by column name
func (s tableManagementService) rowValuesByName(ctx context.Context, schemaName string, values map[string]interface{}) (map[string]interface{}, error) {
	// Column IDs in a fixed order, so errors and statements don't depend on map order
	columnIDs := make([]string, 0, len(values))
	for id := range values {
		columnIDs = append(columnIDs, id)
	}
	sort.Strings(columnIDs)

	byName := make(map[string]interface{}, len(values))
	for _, columnID := range columnIDs {
		columnData, err := s.GetColumnById(ctx, schemaName, columnID)
		if err != nil {
			return nil, err
		}
		// Link values must go through the link endpoint so both sides stay in sync; lookups are read-only.
		if columnData.UIDT == uidtLinks || columnData.UIDT == uidtLookup {
			return nil, app_errors.LinkColumnNotWritable
		}
		if !s.allowInsert(columnData) {
			return nil, app_errors.UpdateNotAllowed
		}
		if columnData.UIDT == constant.UIDTUUID {
			// Auto uuid fields are created by the system; manual ones must hold a valid UUID
			if cfg, _ := dto.IDGenerationFromMeta(columnData.Meta); cfg.Mode == constant.IDModeAuto {
				return nil, app_errors.UUIDReadOnly
			}
			value, err := UUIDCellValue(values[columnID])
			if err != nil {
				return nil, err
			}
			byName[columnData.ColumnName] = value
			continue
		}
		// The field's settings: its options, the email / phone / URL check, decimals, time input
		value, issue := fieldrules.CheckCell(fieldrules.FromMeta(columnData.UIDT, columnData.Meta), values[columnID])
		if issue != "" {
			return nil, app_errors.WithMessage(app_errors.InvalidFieldValue, fmt.Sprintf("%s: %s", columnData.Title, issue))
		}
		byName[columnData.ColumnName] = cellValue(columnData, value)
	}
	return byName, nil
}

// insertRowValues creates one record with its values (by column ID) in one statement. On a table with a custom
// primary key every key field must be given, and the key must not be used by another record.
func (s tableManagementService) insertRowValues(
	ctx context.Context,
	schemaName string,
	model tenant.Model,
	values map[string]interface{},
	createdBy,
	updatedBy string,
) (dto.RecordResponse, error) {
	byName, err := s.rowValuesByName(ctx, schemaName, values)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	if err := s.checkAppUsers(ctx, schemaName, model.BaseID.String(), values); err != nil {
		return dto.RecordResponse{}, err
	}
	// Generated before the key check, so an auto uuid key field counts as given
	autoCols, err := s.autoUUIDColumns(ctx, schemaName, model.ID.String())
	if err != nil {
		return dto.RecordResponse{}, err
	}
	if err := FillGeneratedUUIDs(autoCols, byName); err != nil {
		return dto.RecordResponse{}, err
	}
	if err := s.checkKeyValues(ctx, schemaName, model, "", byName); err != nil {
		return dto.RecordResponse{}, err
	}

	now := time.Now().UTC()
	data := make(map[string]interface{}, len(byName)+4)
	for name, value := range byName {
		data[fmt.Sprintf(QuotedColumnFormat, name)] = value
	}
	data["created_by"] = createdBy
	data["last_modified_by"] = updatedBy
	data["created_time"] = now
	data["last_modified_time"] = now

	tableName := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	record, err := s.repo.TableService.CreateRecord(tableName, data)
	if err != nil {
		return dto.RecordResponse{}, WithDatabaseReason(s.keyWriteError(ctx, schemaName, model.Alias, err, "failed to create row with values"), err)
	}
	key, err := s.tableKey(ctx, tableName)
	if err != nil {
		return dto.RecordResponse{}, err
	}
	withRowKey(key, record)
	return dto.RecordResponse{Record: record}, nil
}

// WithDatabaseReason adds the reason the database gave (for example `value "100021000410003" is out of range for
// type integer`) to a plain database error, which would otherwise say only "database error". The error stays a
// database error for errors.Is. An import uses the reason to tell the user why a row was refused; it holds Postgres'
// own message only, never the table or schema names of the full error.
func WithDatabaseReason(result, cause error) error {
	if result != app_errors.DatabaseError {
		return result
	}
	dbErr, ok := app_errors.DBError(cause)
	if !ok || strings.TrimSpace(dbErr.Message) == "" {
		return result
	}
	reason := strings.TrimSpace(dbErr.Message)
	if dbErr.Column != "" {
		reason += " (column " + dbErr.Column + ")"
	}
	return app_errors.WithMessage(result, reason)
}

// restorableSystemColumns are the system columns RestoreRowSystemValues may write
var restorableSystemColumns = map[string]struct{}{
	"created_time": {}, "last_modified_time": {}, "created_by": {}, "last_modified_by": {},
}

// RestoreRowSystemValues writes the created / modified time and user of a record exactly as given. It does not touch
// the modified time or user itself, unlike a normal update. Used by the base import to restore the source columns.
func (s tableManagementService) RestoreRowSystemValues(ctx context.Context, schemaName, modelID string, rowID string, values map[string]interface{}) error {
	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return err
	}
	data := make(map[string]interface{}, len(values))
	for name, value := range values {
		if _, ok := restorableSystemColumns[name]; !ok {
			return fmt.Errorf("%q is not a system column that can be restored", name)
		}
		data[name] = value
	}
	if len(data) == 0 {
		return nil
	}
	_, err = s.updateRowByKey(ctx, fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias), rowID, data)
	return err
}

// cellValue prepares a value for its column: array columns always get a slice
func cellValue(column dto.ColumnResponse, value interface{}) interface{} {
	if value == nil || column.DT == "" || !strings.HasSuffix(column.DT, "[]") {
		return value
	}
	switch value.(type) {
	case []interface{}, []map[string]interface{}:
		// Already a list; wrapping a list of objects again (attachment cells) would break the insert
		return value
	}
	return []interface{}{value}
}

// removeCreatedRows deletes rows created by a request that then failed, so no half-filled record is left behind
func (s tableManagementService) removeCreatedRows(ctx context.Context, tableName string, rowIDs []string) {
	for _, id := range rowIDs {
		if err := s.deleteRowByKey(ctx, tableName, id); err != nil {
			logger.Get().Error().Err(err).Str("table", tableName).Str("row_id", id).Msg("failed to remove row after a failed create")
		}
	}
}

// PeopleChecker finds the app users who can't be put in a base's user fields (appauth.Developer)
type PeopleChecker interface {
	UnknownAppUsers(ctx context.Context, schemaName, baseID string, ids []string) ([]string, error)
}

// SetPeopleChecker sets who checks app users in user fields. Without it no app user can be saved in one.
func (s *tableManagementService) SetPeopleChecker(p PeopleChecker) { s.people = p }

// checkAppUsers checks the app users in the user fields among the values (by column ID): the field must accept
// them, and they must be able to use the base's app. SereniBase users are saved as before, without a check.
func (s tableManagementService) checkAppUsers(ctx context.Context, schemaName, baseID string, values map[string]interface{}) error {
	for columnID, value := range values {
		ids := appUserIDs(value)
		if len(ids) == 0 {
			continue
		}
		column, err := s.GetColumnById(ctx, schemaName, columnID)
		if err != nil {
			return err
		}
		if !strings.EqualFold(column.UIDT, "user") {
			continue // a text that only looks like one
		}
		if source, _ := column.Meta[constant.UserSourceKey].(string); source != constant.UserSourceApp && source != constant.UserSourceBoth {
			return app_errors.WithMessage(app_errors.InvalidFieldValue,
				fmt.Sprintf("%s: this field takes SereniBase users only. Allow app users in the field's settings.", column.Title))
		}
		if s.people == nil {
			return app_errors.WithMessage(app_errors.InvalidFieldValue, fmt.Sprintf("%s: app users can't be checked on this server.", column.Title))
		}
		unknown, err := s.people.UnknownAppUsers(ctx, schemaName, baseID, ids)
		if err != nil {
			return err
		}
		if len(unknown) > 0 {
			return app_errors.WithMessage(app_errors.InvalidFieldValue,
				fmt.Sprintf("%s: this app user doesn't exist or has no access to this app.", column.Title))
		}
	}
	return nil
}

// appUserIDs reads the app users out of a user cell: one reference, several joined with commas, or a list
func appUserIDs(value interface{}) []string {
	var parts []string
	switch v := value.(type) {
	case string:
		parts = strings.Split(v, ",")
	case []string:
		parts = v
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
	}
	var ids []string
	for _, p := range parts {
		if id, ok := strings.CutPrefix(strings.TrimSpace(p), constant.AppUserMark); ok {
			ids = append(ids, id)
		}
	}
	return ids
}
