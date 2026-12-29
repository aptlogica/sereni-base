// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/aptlogica/sereni-base/internal/utils/helpers"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"
)

// keyDetailRegexp reads Postgres' unique violation detail: Key (code, dept)=(HR, IN) already exists.
var keyDetailRegexp = regexp.MustCompile(`^Key \((.+?)\)=\((.*)\) (?:already exists|is duplicated)\.?$`)

// keyField is a primary key column with its field title
type keyField struct {
	Column string
	Title  string
}

// primaryKeyColumns returns the primary key column names of a table, in key order
func (s tableManagementService) primaryKeyColumns(ctx context.Context, schemaName, alias string) ([]string, error) {
	return s.primaryKeyColumnsOfTable(ctx, fmt.Sprintf(SchemaTableFormat, schemaName, alias))
}

// keyFields returns the key columns of a table with their titles; titles fall back to column names
func (s tableManagementService) keyFields(ctx context.Context, schemaName string, model tenant.Model, keyCols []string) []keyField {
	titles := map[string]string{}
	if columns, err := s.columnsService.GetColumnByModelID(ctx, schemaName, model.ID.String()); err == nil {
		for _, col := range columns {
			titles[col.ColumnName] = col.Title
		}
	}
	fields := make([]keyField, len(keyCols))
	for i, c := range keyCols {
		fields[i] = keyField{Column: c, Title: titles[c]}
		if fields[i].Title == "" {
			fields[i].Title = c
		}
	}
	return fields
}

// checkKeyValues rejects saving key fields (new values by column name) that are empty or that make the record's
// key equal to another record's, naming the fields or the record that already holds the key. rowID 0 checks a
// new record, which must have every key field; id counts as one when people enter it (a manual uuid field). Other
// fields, and tables keyed by a generated id alone, are not checked.
func (s tableManagementService) checkKeyValues(ctx context.Context, schemaName string, model tenant.Model, rowID string, values map[string]interface{}) error {
	keyCols, err := s.primaryKeyColumns(ctx, schemaName, model.Alias)
	if err != nil || len(keyCols) == 0 {
		return err
	}
	insert := strings.TrimSpace(rowID) == ""
	// Generated ids are already in values, so only a missing one needs a look at the field's settings
	idMissing := insert && slices.Contains(keyCols, constant.PrimaryKeyIDColumn) &&
		isEmptyKeyValue(values[constant.PrimaryKeyIDColumn]) && s.idIsManual(ctx, schemaName, model)
	if !idMissing && slices.Equal(keyCols, []string{constant.PrimaryKeyIDColumn}) {
		return nil
	}
	changed := insert
	for _, c := range keyCols {
		if _, ok := values[c]; ok {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	fields := s.keyFields(ctx, schemaName, model, keyCols)

	// A new record needs every key field except an id the system assigns; an update only the ones it changes
	var empty []string
	for _, c := range keyCols {
		v, given := values[c]
		if c == constant.PrimaryKeyIDColumn && !given && !idMissing {
			continue
		}
		if (given || insert) && isEmptyKeyValue(v) {
			empty = append(empty, fieldTitle(fields, c))
		}
	}
	if len(empty) > 0 {
		return keyMissingError(empty, fields)
	}
	return s.checkKeyClash(ctx, schemaName, model, rowID, keyCols, fields, values)
}

// idIsManual reports whether people enter the table's id: a uuid field that is not auto-generated. The number id of
// older tables is assigned by the database.
func (s tableManagementService) idIsManual(ctx context.Context, schemaName string, model tenant.Model) bool {
	columns, err := s.columnsService.GetColumnByModelID(ctx, schemaName, model.ID.String())
	if err != nil {
		return false
	}
	for _, col := range columns {
		if col.ColumnName == constant.PrimaryKeyIDColumn {
			cfg, _ := dto.IDGenerationFromMeta(col.Meta)
			return col.UIDT == constant.UIDTUUID && cfg.Mode != constant.IDModeAuto
		}
	}
	return false
}

// checkKeyClash rejects a record whose key equals another record's, naming the record that already holds it
func (s tableManagementService) checkKeyClash(ctx context.Context, schemaName string, model tenant.Model, rowID string, keyCols []string, fields []keyField, values map[string]interface{}) error {
	insert := strings.TrimSpace(rowID) == ""
	// A new record's id is new, so a key that includes id can't be used by another record
	if s.repo.DB == nil || (insert && slices.Contains(keyCols, constant.PrimaryKeyIDColumn)) {
		return nil
	}

	// Another record with the same key: the new values where given, this record's values elsewhere
	table := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	conditions := make([]string, 0, len(keyCols))
	pairs := make([]string, 0, len(keyCols))
	args := []interface{}{}
	for _, c := range keyCols {
		col := quoteIdentifier(c)
		if v, ok := values[c]; ok {
			args = append(args, v)
			conditions = append(conditions, fmt.Sprintf("o.%s = $%d", col, len(args)))
		} else {
			conditions = append(conditions, fmt.Sprintf("o.%s = cur.%s", col, col))
		}
		pairs = append(pairs, fmt.Sprintf("'%s', o.%s", strings.ReplaceAll(c, "'", "''"), col))
	}
	label := s.recordLabelSQL(ctx, schemaName, model, "o")
	key := rowkey.Key(keyCols)
	var query string
	if insert {
		query = fmt.Sprintf(`SELECT %s, jsonb_build_object(%s) FROM %s o WHERE %s LIMIT 1`,
			label, strings.Join(pairs, ", "), table, strings.Join(conditions, " AND "))
	} else {
		// The record being changed is found by its key; the other record is any with the same new key but not it
		curCond, curArgs, err := key.PredicateFor("cur", rowID, len(args)+1)
		if err != nil {
			return rowKeyError(err)
		}
		args = append(args, curArgs...)
		sameCond, _, _ := key.PredicateFor("o", rowID, len(args)-len(curArgs)+1)
		query = fmt.Sprintf(
			`SELECT %s, jsonb_build_object(%s) FROM %s o JOIN %s cur ON %s WHERE NOT (%s) AND %s LIMIT 1`,
			label, strings.Join(pairs, ", "), table, table, curCond, sameCond, strings.Join(conditions, " AND "))
	}

	var otherTitle string
	var rawValues []byte
	if err := s.repo.DB.QueryRow(query, args...).Scan(&otherTitle, &rawValues); err != nil {
		// No clash, or a value Postgres can't compare (e.g. text in a number field): the write reports it
		return nil
	}
	var found map[string]interface{}
	dec := json.NewDecoder(bytes.NewReader(rawValues))
	dec.UseNumber()
	_ = dec.Decode(&found)
	otherID, _ := key.EncodeRow(found)
	return keyDuplicateError(fields, found, &dto.PrimaryKeyRecord{ID: otherID, Title: otherTitle})
}

// keyWriteError turns a Postgres key violation from a write to a user table into an exact error; other errors
// become the usual database error
func (s tableManagementService) keyWriteError(ctx context.Context, schemaName, alias string, err error, msg string) error {
	if stopped, ok := writeStoppedError(err); ok {
		return stopped
	}
	pqErr, ok := postgresWriteError(err)
	if !ok {
		var apiErr *app_errors.APIError
		if errors.As(err, &apiErr) {
			return err
		}
		// Layers that keep only the text of a duplicate: the constraint name tells the unique key
		return s.recordWriteError(ctx, schemaName, err, msg)
	}
	if _, ok := app_errors.CheckViolation(pqErr); ok {
		return s.checkViolationError(schemaName, pqErr.Constraint)
	}
	if pqErr.Code != "23505" && pqErr.Code != "23502" {
		return app_errors.LogDatabaseError(err, msg)
	}

	keyCols, _ := s.primaryKeyColumns(ctx, schemaName, alias)
	// A duplicate rejected by a unique key, not by the primary key, gets the unique key's message
	if pqErr.Code == "23505" && s.isUniqueKeyViolation(schemaName, pqErr, keyCols) {
		return s.recordWriteError(ctx, schemaName, pqErr, msg)
	}
	// An empty field outside the primary key that doesn't allow empty values (NOT NULL): name the field
	if pqErr.Code == "23502" && pqErr.Column != "" && !slices.Contains(keyCols, pqErr.Column) {
		title := fieldTitle(s.keyFieldsByAlias(ctx, schemaName, alias, []string{pqErr.Column}), pqErr.Column)
		return keyAPIError(responseConst.TableError.FieldValueRequired, http.StatusBadRequest,
			fmt.Sprintf("%s can't be empty.", title), map[string]interface{}{"field": title}, title)
	}

	fields := s.keyFieldsByAlias(ctx, schemaName, alias, keyCols)
	if pqErr.Code == "23502" {
		return keyEmptyError(fieldTitle(fields, pqErr.Column), fields)
	}
	return keyDuplicateFromDetail(fields, pqErr.Detail)
}

// postgresWriteError returns the Postgres error behind a write error, if there is one
func postgresWriteError(err error) (*dbModels.DBError, bool) {
	var violation *app_errors.KeyViolation
	if errors.As(err, &violation) {
		return violation.Postgres, true
	}
	return app_errors.DBError(err)
}

// recordLabelSQL is the SQL that reads the label of a record of the table, used to name it in messages:
// the value of its first text column, or an empty string when the table has none.
func (s tableManagementService) recordLabelSQL(ctx context.Context, schemaName string, model tenant.Model, rowAlias string) string {
	columns, err := s.columnsService.GetColumnByModelID(ctx, schemaName, model.ID.String())
	if err == nil {
		if col, ok := tenant.FirstTextColumn(columns); ok {
			return fmt.Sprintf("COALESCE(%s.%s::text, '')", rowAlias, quoteIdentifier(col.ColumnName))
		}
	}
	return "''::text"
}

// keyFieldsByAlias returns the key columns of a table with their titles; column names when the table is not found
func (s tableManagementService) keyFieldsByAlias(ctx context.Context, schemaName, alias string, keyCols []string) []keyField {
	if model, err := s.modelByAlias(schemaName, alias); err == nil {
		return s.keyFields(ctx, schemaName, model, keyCols)
	}
	fields := make([]keyField, 0, len(keyCols))
	for _, c := range keyCols {
		fields = append(fields, keyField{Column: c, Title: c})
	}
	return fields
}

// keyDuplicateFromDetail builds the duplicate key error from the detail Postgres gives, e.g. Key (a, b)=(1, 2) already exists
func keyDuplicateFromDetail(fields []keyField, detail string) error {
	match := keyDetailRegexp.FindStringSubmatch(detail)
	if match == nil {
		return keyDuplicateError(fields, nil, nil)
	}
	names := strings.Split(match[1], ", ")
	rawValues := splitKeyValues(match[2], len(names))
	values := map[string]interface{}{}
	for i, name := range names {
		name = strings.Trim(name, `"`)
		if rawValues != nil {
			values[name] = rawValues[i]
		}
	}
	if rawValues == nil {
		values = nil
	}
	return keyDuplicateError(fields, values, nil)
}

// isUniqueKeyViolation tells a duplicate rejected by a unique key from one rejected by the primary key: the
// constraint is a unique key of the table, or Postgres' detail names columns other than the key columns
func (s tableManagementService) isUniqueKeyViolation(schemaName string, pqErr *dbModels.DBError, keyCols []string) bool {
	if pqErr.Constraint != "" && s.constraintByName(schemaName, pqErr.Constraint) != nil {
		return true
	}
	match := keyDetailRegexp.FindStringSubmatch(pqErr.Detail)
	if match == nil || len(keyCols) == 0 {
		return false
	}
	names := strings.Split(match[1], ", ")
	for i, name := range names {
		names[i] = strings.Trim(name, `"`)
	}
	slices.Sort(names)
	sortedKey := slices.Sorted(slices.Values(keyCols))
	return !slices.Equal(names, sortedKey)
}

func (s tableManagementService) modelByAlias(schemaName, alias string) (tenant.Model, error) {
	rows, err := s.repo.TableService.GetTableData(tenant.Model{}.TableName(schemaName), dbModels.QueryParams{
		Filters: []dbModels.QueryFilter{{Column: "alias", Operator: "eq", Value: alias}},
	})
	if err != nil || len(rows) == 0 {
		return tenant.Model{}, app_errors.TableNotFound
	}
	var model tenant.Model
	if err := helpers.MapToStruct(rows[0], &model); err != nil {
		return tenant.Model{}, err
	}
	return model, nil
}

// splitQualifiedTable reads "schema"."table" back into its parts
func splitQualifiedTable(qualified string) (string, string) {
	parts := strings.SplitN(qualified, `"."`, 2)
	if len(parts) != 2 {
		return constant.MasterDatabase, strings.Trim(qualified, `"`)
	}
	return strings.Trim(parts[0], `"`), strings.Trim(parts[1], `"`)
}

func isEmptyKeyValue(value interface{}) bool {
	if value == nil {
		return true
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text) == ""
	}
	return false
}

func fieldTitle(fields []keyField, column string) string {
	for _, f := range fields {
		if f.Column == column {
			return f.Title
		}
	}
	return column
}

func keyTitles(fields []keyField) string {
	titles := make([]string, len(fields))
	for i, f := range fields {
		titles[i] = f.Title
	}
	return strings.Join(titles, " + ")
}

// splitKeyValues splits "HR, IN" into one value per key column; nil when a value itself contains ", "
func splitKeyValues(raw string, count int) []string {
	if count == 1 {
		return []string{raw}
	}
	parts := strings.Split(raw, ", ")
	if len(parts) != count {
		return nil
	}
	return parts
}

func formatWriteValue(v interface{}) string {
	switch val := v.(type) {
	case nil:
		return "(empty)"
	case string:
		if _, err := strconv.ParseFloat(val, 64); err == nil {
			return val
		}
		return strconv.Quote(val)
	default:
		return fmt.Sprint(val)
	}
}

// keyMissingError names every empty key field: "Code and Year can't be empty: they are part of the primary key
// (Code + Year)."
func keyMissingError(titles []string, fields []keyField) error {
	if len(titles) == 1 {
		return keyEmptyError(titles[0], fields)
	}
	list := strings.Join(titles[:len(titles)-1], ", ") + " and " + titles[len(titles)-1]
	message := fmt.Sprintf("%s can't be empty: they are part of the primary key (%s).", list, keyTitles(fields))
	return keyAPIError(responseConst.PrimaryKeyError.EmptyValue, http.StatusBadRequest, message, map[string]interface{}{"fields": titles}, titles...)
}

// keyEmptyError: "Code can't be empty: it is part of the primary key (Code + Dept)."
func keyEmptyError(title string, fields []keyField) error {
	message := fmt.Sprintf("%s can't be empty: it is part of the primary key.", title)
	if len(fields) > 1 {
		message = fmt.Sprintf("%s can't be empty: it is part of the primary key (%s).", title, keyTitles(fields))
	}
	return keyAPIError(responseConst.PrimaryKeyError.EmptyValue, http.StatusBadRequest, message, map[string]interface{}{"field": title}, title)
}

// keyDuplicateError: "The combination Code = "HR", Dept = "IN" is already used by record #4 (Acme). Each record
// needs a unique primary key (Code + Dept)."
func keyDuplicateError(fields []keyField, values map[string]interface{}, other *dto.PrimaryKeyRecord) error {
	subject := keyValuesSubject(fields, values)
	holder := "another record"
	if other != nil {
		switch {
		case len(fields) > 1 && other.Title != "":
			// A composite row key is encoded text, so the record is named by its label
			holder = fmt.Sprintf("the record %q", other.Title)
		case len(fields) > 1:
			// nothing to name it by: keep "another record"
		default:
			holder = fmt.Sprintf("record #%s", other.ID)
			if other.Title != "" {
				holder += fmt.Sprintf(" (%s)", other.Title)
			}
		}
	}
	message := fmt.Sprintf("%s is already used by %s. Each record needs a unique primary key", subject, holder)
	if len(fields) > 1 {
		message += fmt.Sprintf(" (%s)", keyTitles(fields))
	}
	details := map[string]interface{}{"fields": keyTitles(fields), "values": values}
	if other != nil {
		details["record_id"] = other.ID
	}
	titles := make([]string, len(fields))
	for i, f := range fields {
		titles[i] = f.Title
	}
	return keyAPIError(responseConst.PrimaryKeyError.DuplicateValue, http.StatusConflict, message+".", details, titles...)
}

// keyValuesSubject names the key values of an error: a single field, or the combination of several
func keyValuesSubject(fields []keyField, values map[string]interface{}) string {
	subject := "This primary key value"
	if values != nil {
		parts := make([]string, 0, len(fields))
		for _, f := range fields {
			if v, ok := values[f.Column]; ok {
				parts = append(parts, fmt.Sprintf("%s = %s", f.Title, formatWriteValue(v)))
			}
		}
		if len(parts) > 0 {
			subject = strings.Join(parts, ", ")
			if len(parts) > 1 {
				subject = "The combination " + subject
			}
		}
	}
	return subject
}

func keyAPIError(code responseConst.ResponseCode, status int, message string, details map[string]interface{}, fields ...string) error {
	raw, _ := json.Marshal(details)
	return &app_errors.APIError{Code: string(code), Message: message, Details: string(raw), StatusCode: status, Fields: fields}
}
