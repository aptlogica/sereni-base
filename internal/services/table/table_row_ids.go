// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"

	"github.com/lib/pq"
)

// Split and merge find rows by their id. New tables have uuid ids and older ones have numbers, so ids are handled as
// text and turned back into the type of the id column by the database.

// isRowIDColumn tells whether a field is the id of the table. In new tables it is not a system field, but every table
// has its own, so split and merge never treat it as data.
func isRowIDColumn(c dto.ColumnResponse) bool {
	return c.ColumnName == constant.PrimaryKeyIDColumn
}

// isDataColumn tells whether a field holds data that a split or merge can move
func isDataColumn(c dto.ColumnResponse) bool {
	return (c.System == nil || !*c.System) && !isRowIDColumn(c)
}

// rowIDText is the text form of a row id; false when there is none
func rowIDText(v interface{}) (string, bool) {
	var id string
	switch x := v.(type) {
	case nil:
		return "", false
	case float64:
		id = strconv.FormatFloat(x, 'f', -1, 64)
	case []byte:
		id = string(x)
	default:
		id = fmt.Sprint(x)
	}
	id = strings.TrimSpace(id)
	return id, id != ""
}

// rowIDs returns the ids of the rows, in the order of the rows. Every row needs an id of its own, or rows would be
// lost or mixed up; problem says so for the user.
func rowIDs(title string, rows []map[string]interface{}) (ids []string, problem string) {
	ids = make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		id, ok := rowIDText(r[constant.PrimaryKeyIDColumn])
		if !ok {
			return nil, fmt.Sprintf("Some rows of “%s” have no Id. Every row needs one.", title)
		}
		if seen[id] {
			return nil, fmt.Sprintf("Several rows of “%s” have the Id “%s”. Every row needs its own.", title, id)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, ""
}

// compareRows orders rows the way they were added: by number ids, or by creation time when the ids are not numbers
func compareRows(a, b map[string]interface{}) int {
	idA, _ := rowIDText(a[constant.PrimaryKeyIDColumn])
	idB, _ := rowIDText(b[constant.PrimaryKeyIDColumn])
	numA, errA := strconv.ParseInt(idA, 10, 64)
	numB, errB := strconv.ParseInt(idB, 10, 64)
	if errA == nil && errB == nil {
		return cmp.Compare(numA, numB)
	}
	timeA, okA := a["created_time"].(time.Time)
	timeB, okB := b["created_time"].(time.Time)
	switch {
	case okA && okB:
		if c := timeA.Compare(timeB); c != 0 {
			return c
		}
	case okA:
		return -1
	case okB:
		return 1
	}
	return cmp.Compare(idA, idB)
}

// newRowIDs makes n ids for new rows. They are v7, like the ids of rows added one by one, so they follow the row order.
func newRowIDs(n int) ([]string, error) {
	ids := make([]string, n)
	for i := range ids {
		u, err := NewUUID(constant.UUIDVersionDefault)
		if err != nil {
			return nil, err
		}
		ids[i] = u.String()
	}
	return ids, nil
}

// rowIDType is the database type of the id column of a table
func (s tableManagementService) rowIDType(schemaName, alias string) (string, error) {
	var t string
	err := s.repo.DB.QueryRow(`SELECT format_type(atttypid, NULL) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = $2 AND NOT attisdropped`,
		formatQualifiedTable(schemaName, alias), constant.PrimaryKeyIDColumn).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("the table %q has no id column", alias)
	}
	if err != nil {
		return "", app_errors.LogDatabaseError(err, "failed to read the type of the id column")
	}
	return t, nil
}

// deleteRowsByID deletes the rows with these ids
func (s tableManagementService) deleteRowsByID(schemaName, alias string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	idType, err := s.rowIDType(schemaName, alias)
	if err != nil {
		return err
	}
	q := fmt.Sprintf(`DELETE FROM %s WHERE "id" = ANY($1::%s[])`, formatQualifiedTable(schemaName, alias), idType)
	for start := 0; start < len(ids); start += splitBatchSize {
		end := min(start+splitBatchSize, len(ids))
		if _, err := s.repo.DB.Exec(q, pq.Array(ids[start:end])); err != nil {
			return app_errors.LogDatabaseError(err, "failed to delete rows")
		}
	}
	return nil
}

// ofTable puts the alias of a table before every quoted column; expressions such as clock_timestamp() stay as they are
func ofTable(alias string, cols []string) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		if strings.HasPrefix(c, `"`) {
			c = alias + "." + c
		}
		out[i] = c
	}
	return out
}
