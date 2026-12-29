// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/rowkey"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Record writes for the workspace public API (internal/platform). They run the same guards as the app's own
// writes (auto uuid fields, primary key, unique keys and check constraints), but write every record of a
// request in one transaction, so a request is saved completely or not at all.

// CreateRecordsForAPI inserts records (values by column name) with their links in one transaction and returns them
// as stored
func (s tableManagementService) CreateRecordsForAPI(ctx context.Context, schemaName string, model tenant.Model, records []map[string]interface{}, links [][]dto.APILinkWrite) ([]map[string]interface{}, error) {
	autoCols, err := s.autoUUIDColumns(ctx, schemaName, model.ID.String())
	if err != nil {
		return nil, err
	}
	// Every record is checked before anything is written
	for i, values := range records {
		if err := FillGeneratedUUIDs(autoCols, values); err != nil {
			return nil, &app_errors.RecordWriteError{Index: i, Err: err}
		}
		if err := s.checkKeyValues(ctx, schemaName, model, "", values); err != nil {
			return nil, &app_errors.RecordWriteError{Index: i, Err: err}
		}
	}

	table := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	key, err := s.tableKey(ctx, table)
	if err != nil {
		return nil, err
	}
	plans, err := s.apiLinkPlans(ctx, schemaName, model, links)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return s.inAPITransaction(ctx, schemaName, model, func(tx *sql.Tx) ([]map[string]interface{}, int, error) {
		out := make([]map[string]interface{}, 0, len(records))
		for i, values := range records {
			columns := sortedColumns(values)
			names := make([]string, 0, len(columns)+2)
			args := make([]interface{}, 0, len(columns)+2)
			for _, c := range columns {
				names = append(names, quoteIdentifier(c))
				args = append(args, values[c])
			}
			names = append(names, `"created_time"`, `"last_modified_time"`)
			args = append(args, now, now)
			placeholders := make([]string, len(args))
			for j := range args {
				placeholders[j] = fmt.Sprintf("$%d", j+1)
			}
			query := fmt.Sprintf(`INSERT INTO %s AS t (%s) VALUES (%s) RETURNING row_to_json(t)::text`,
				table, strings.Join(names, ", "), strings.Join(placeholders, ", "))
			row, err := scanAPIRow(tx.QueryRowContext(ctx, query, args...))
			if err != nil {
				return nil, i, err
			}
			out = append(out, withRowKey(key, row))
		}
		return s.writeAPILinks(ctx, tx, table, key, out, links, plans)
	})
}

// UpdateRecordsForAPI changes the given values and links of each record in one transaction and returns the
// records as stored. A record that doesn't exist fails the request with app_errors.ErrRecordNotFound, and one
// that was changed after its UnchangedSince with app_errors.ErrRecordChanged.
func (s tableManagementService) UpdateRecordsForAPI(ctx context.Context, schemaName string, model tenant.Model, updates []dto.APIRecordUpdate) ([]map[string]interface{}, error) {
	for i, u := range updates {
		if err := s.checkKeyValues(ctx, schemaName, model, u.RowID, u.Values); err != nil {
			return nil, &app_errors.RecordWriteError{Index: i, Err: err}
		}
	}

	table := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	key, err := s.tableKey(ctx, table)
	if err != nil {
		return nil, err
	}
	// Every row key is checked against the table's key columns before anything is written
	for i, u := range updates {
		if _, err := key.Decode(u.RowID); err != nil {
			return nil, &app_errors.RecordWriteError{Index: i, Err: rowKeyError(err)}
		}
	}
	links := make([][]dto.APILinkWrite, len(updates))
	for i, u := range updates {
		links[i] = u.Links
	}
	plans, err := s.apiLinkPlans(ctx, schemaName, model, links)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return s.inAPITransaction(ctx, schemaName, model, func(tx *sql.Tx) ([]map[string]interface{}, int, error) {
		out := make([]map[string]interface{}, 0, len(updates))
		// Checked before the first change, which could itself touch another record of the request through a link
		for i, u := range updates {
			if u.UnchangedSince == nil {
				continue
			}
			if err := s.checkUnchanged(ctx, tx, table, key, u); err != nil {
				return nil, i, err
			}
		}
		for i, u := range updates {
			var query string
			var args []interface{}
			if len(u.Values) == 0 && len(u.Add) == 0 {
				// Nothing to change: return the record as it is
				cond, condArgs, err := key.PredicateFor("t", u.RowID, 1)
				if err != nil {
					return nil, i, rowKeyError(err)
				}
				query = fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE %s`, table, cond)
				args = condArgs
			} else {
				columns := sortedColumns(u.Values)
				sets := make([]string, 0, len(columns)+1)
				for _, c := range columns {
					args = append(args, u.Values[c])
					sets = append(sets, fmt.Sprintf("%s = $%d", quoteIdentifier(c), len(args)))
				}
				for _, c := range sortedColumns(u.Add) {
					args = append(args, u.Add[c].By)
					col := quoteIdentifier(c)
					sum := fmt.Sprintf("COALESCE(t.%s, 0) + $%d::numeric", col, len(args))
					if places := u.Add[c].Places; places >= 0 {
						sum = fmt.Sprintf("round((%s)::numeric, %d)", sum, places)
					}
					sets = append(sets, col+" = "+sum)
				}
				args = append(args, now)
				sets = append(sets, fmt.Sprintf(`"last_modified_time" = $%d`, len(args)))
				cond, condArgs, err := key.PredicateFor("t", u.RowID, len(args)+1)
				if err != nil {
					return nil, i, rowKeyError(err)
				}
				args = append(args, condArgs...)
				query = fmt.Sprintf(`UPDATE %s AS t SET %s WHERE %s RETURNING row_to_json(t)::text`,
					table, strings.Join(sets, ", "), cond)
			}
			row, err := scanAPIRow(tx.QueryRowContext(ctx, query, args...))
			if errors.Is(err, sql.ErrNoRows) {
				return nil, i, app_errors.ErrRecordNotFound
			}
			if err != nil {
				if s.keyNamesNoRecord(table, key, u.RowID, err) {
					return nil, i, app_errors.ErrRecordNotFound
				}
				var pqErr *pq.Error
				if len(u.Add) > 0 && errors.As(err, &pqErr) && pqErr.Code == "22003" {
					return nil, i, app_errors.WithMessage(app_errors.InvalidFieldValue, "The result is too large for the field.")
				}
				return nil, i, err
			}
			out = append(out, withRowKey(key, row))
		}
		return s.writeAPILinks(ctx, tx, table, key, out, links, plans)
	})
}

// checkUnchanged locks the record and compares its last modified time with the one the caller read
func (s tableManagementService) checkUnchanged(ctx context.Context, tx *sql.Tx, table string, key rowkey.Key, u dto.APIRecordUpdate) error {
	cond, args, err := key.PredicateFor("t", u.RowID, 2)
	if err != nil {
		return rowKeyError(err)
	}
	var same bool
	err = tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT COALESCE(t."last_modified_time" = $1::timestamp, false) FROM %s AS t WHERE %s FOR UPDATE`, table, cond),
		append([]interface{}{u.UnchangedSince.UTC().Format("2006-01-02 15:04:05.999999")}, args...)...).Scan(&same)
	switch {
	case errors.Is(err, sql.ErrNoRows), err != nil && s.keyNamesNoRecord(table, key, u.RowID, err):
		return app_errors.ErrRecordNotFound
	case err != nil:
		return err
	case !same:
		return app_errors.ErrRecordChanged
	}
	return nil
}

// keyNamesNoRecord tells whether a write failed because its row key can't be a value of the key columns
// (rec_999999 on a table with uuid ids: 22P02), so no record has it. It runs only after a data exception, and
// outside the failed transaction: the key compared as text matches no row.
func (s tableManagementService) keyNamesNoRecord(table string, key rowkey.Key, rowKey string, err error) bool {
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) || pqErr.Code.Class() != "22" || s.repo.DB == nil {
		return false
	}
	cond, args, cErr := key.InPredicate("t", []string{rowKey}, 1)
	if cErr != nil {
		return true
	}
	var exists bool
	if qErr := s.repo.DB.QueryRow(fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s AS t WHERE %s)`, table, cond), args...).Scan(&exists); qErr != nil {
		return false
	}
	return !exists
}

// DeleteRecordsForAPI deletes records in one statement. ids are row keys. When some of the records don't exist,
// nothing is deleted and those row keys are returned.
func (s tableManagementService) DeleteRecordsForAPI(ctx context.Context, schemaName string, model tenant.Model, ids []string) ([]string, error) {
	if s.repo.DB == nil {
		return nil, app_errors.DatabaseError
	}
	table := fmt.Sprintf(SchemaTableFormat, schemaName, model.Alias)
	key, err := s.tableKey(ctx, table)
	if err != nil {
		return nil, err
	}
	cond, args, err := key.InPredicate("", ids, 1)
	if err != nil {
		return nil, rowKeyError(err)
	}
	tx, err := s.repo.DB.Begin()
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to start transaction")
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`DELETE FROM %s AS t WHERE %s RETURNING row_to_json(t)::text`, table, cond), args...)
	if err != nil {
		if stopped, ok := writeStoppedError(err); ok {
			return nil, stopped
		}
		return nil, app_errors.LogDatabaseError(err, "failed to delete records")
	}
	deleted := map[string]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, app_errors.LogDatabaseError(err, "failed to read deleted records")
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		var rec map[string]interface{}
		if err := dec.Decode(&rec); err != nil {
			rows.Close()
			return nil, app_errors.LogDatabaseError(err, "failed to read deleted records")
		}
		if rk, err := key.EncodeRow(rec); err == nil {
			deleted[canonicalRowKey(key, rk)] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		// An AFTER DELETE trigger runs while the rows are read
		if stopped, ok := writeStoppedError(err); ok {
			return nil, stopped
		}
		return nil, app_errors.LogDatabaseError(err, "failed to delete records")
	}

	var missing []string
	for _, id := range ids {
		// A row key is matched by the key values it holds, not by its spelling
		if !deleted[canonicalRowKey(key, id)] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		// Rolled back by the deferred call
		return missing, nil
	}
	if err := tx.Commit(); err != nil {
		// Deferred constraint triggers run at commit
		if stopped, ok := writeStoppedError(err); ok {
			return nil, stopped
		}
		return nil, app_errors.LogDatabaseError(err, "failed to commit deleted records")
	}
	return nil, nil
}

// canonicalRowKey spells a row key one way, so the key a client sent and the key read back from the database
// compare equal: key values that are uuids are written in lower case, as Postgres returns them.
func canonicalRowKey(key rowkey.Key, rowKey string) string {
	values, err := key.Decode(rowKey)
	if err != nil {
		return rowKey
	}
	for i, v := range values {
		if u, err := uuid.Parse(v); err == nil {
			values[i] = u.String()
		}
	}
	canonical, err := key.Encode(values)
	if err != nil {
		return rowKey
	}
	return canonical
}

// inAPITransaction runs write in a transaction and commits it when write succeeds. A failed write is rolled
// back and its error turned into the message the app shows (key or constraint violation), with the position
// of the record that failed.
func (s tableManagementService) inAPITransaction(ctx context.Context, schemaName string, model tenant.Model,
	write func(tx *sql.Tx) ([]map[string]interface{}, int, error)) ([]map[string]interface{}, error) {
	if s.repo.DB == nil {
		return nil, app_errors.DatabaseError
	}
	tx, err := s.repo.DB.Begin()
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to start transaction")
	}
	out, index, err := write(tx)
	if err != nil {
		_ = tx.Rollback()
		var link *app_errors.LinkWriteError
		if errors.Is(err, app_errors.ErrRecordNotFound) || errors.Is(err, app_errors.ErrRecordChanged) ||
			errors.Is(err, app_errors.InvalidFieldValue) || errors.As(err, &link) {
			return nil, &app_errors.RecordWriteError{Index: index, Err: err}
		}
		// Rolled back first: the messages below read the table's keys and constraints
		return nil, &app_errors.RecordWriteError{Index: index, Err: s.keyWriteError(ctx, schemaName, model.Alias, err, "failed to write records")}
	}
	if err := tx.Commit(); err != nil {
		if stopped, ok := writeStoppedError(err); ok {
			// Deferred triggers run at commit, so no single record can be named
			return nil, stopped
		}
		return nil, app_errors.LogDatabaseError(err, "failed to commit records")
	}
	return out, nil
}

// scanAPIRow reads a row returned as row_to_json text, keeping numbers exact
func scanAPIRow(row *sql.Row) (map[string]interface{}, error) {
	var raw string
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var out map[string]interface{}
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("failed to decode record: %w", err)
	}
	return out, nil
}

// sortedColumns returns the keys of values in a fixed order, so statements don't depend on map order
func sortedColumns[V any](values map[string]V) []string {
	columns := make([]string, 0, len(values))
	for c := range values {
		columns = append(columns, c)
	}
	slices.Sort(columns)
	return columns
}
