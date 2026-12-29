// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"fmt"

	"github.com/lib/pq"
)

// Own rows. A rule for own rows (<table>:read.own, <table>:write.own) lets an app user reach only the rows they
// own: those whose hidden OwnerColumn holds their user ID. Creating a record fills it; it is no field, so no
// request can read or change it. Reads get one more filter, and changes and deletes of rows owned by others
// answer as for a record that doesn't exist.

// OwnerColumn is the hidden column holding the app user who created a row
const OwnerColumn = "created_by_app_user"

// ownerOf is the user the request is limited to the rows of, when the rules give only own rows
func ownerOf(ctx context.Context) (string, bool) {
	who, ok := callerOf(ctx)
	if !ok || !who.rows.OwnOnly {
		return "", false
	}
	return who.rows.UserID, true
}

// ownerTerm is the filter that keeps the owner's rows; it is ANDed with the request's own filters
func ownerTerm(userID string) filterTerm {
	return filterTerm{key: "owner:" + userID, node: leaf(OwnerColumn, "eq", userID, "")}
}

// withOwner adds the owner filter for a caller limited to own rows, first making sure the table has the
// owner column
func (a *API) withOwner(ctx context.Context, table *tableInfo, filters []filterTerm) ([]filterTerm, error) {
	userID, ok := ownerOf(ctx)
	if !ok {
		return filters, nil
	}
	if err := a.ensureOwnerColumn(ctx, table); err != nil {
		return nil, err
	}
	return append(filters, ownerTerm(userID)), nil
}

// ensureOwnerColumn adds OwnerColumn (and its index) to a table that doesn't have it yet. Tables are checked
// once per process: the column is never dropped.
func (a *API) ensureOwnerColumn(ctx context.Context, table *tableInfo) error {
	name := a.recordsTable(table)
	if _, done := a.ownerColumns.Load(name); done {
		return nil
	}
	var exists bool
	err := a.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 AND column_name = $3)`,
		a.schema, table.Alias, OwnerColumn).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		index := table.Alias + "_" + OwnerColumn + "_idx"
		if len(index) > 63 {
			index = index[len(index)-63:]
		}
		// IF NOT EXISTS doesn't keep two requests from making the same index at once: one of them would fail. So
		// they take turns. Sent as one query without arguments, the three statements are one transaction, which
		// also holds the lock until its end.
		if _, err := a.db.ExecContext(ctx, fmt.Sprintf(
			`SELECT pg_advisory_xact_lock(hashtext(%[1]s)); ALTER TABLE %[2]s ADD COLUMN IF NOT EXISTS %[3]s text; CREATE INDEX IF NOT EXISTS %[4]s ON %[2]s (%[3]s)`,
			pq.QuoteLiteral(name+"."+OwnerColumn), name, pq.QuoteIdentifier(OwnerColumn), pq.QuoteIdentifier(index))); err != nil {
			return err
		}
	}
	a.ownerColumns.Store(name, true)
	return nil
}

// ownedRows keeps the row keys among ids that the owner's rows have; the others count as not found
func (a *API) ownedRows(ctx context.Context, tc *tableContext, userID string, ids []string) (map[string]bool, error) {
	if err := a.ensureOwnerColumn(ctx, tc.table); err != nil {
		return nil, err
	}
	pk, err := a.recordKeyOf(ctx, tc)
	if err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	where, args, err := pk.cols.InPredicate("t", ids, 1)
	if err != nil {
		return owned, nil // no row has such a key
	}
	args = append(args, userID)
	rows, err := a.queryRows(ctx, fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE (%s) AND t.%s = $%d`,
		a.recordsTable(tc.table), where, pq.QuoteIdentifier(OwnerColumn), len(args)), args...)
	if err != nil {
		if isDataException(err) {
			return owned, nil
		}
		return nil, err
	}
	for _, row := range rows {
		owned[pk.rowKey(row)] = true
	}
	return owned, nil
}

// notOwned returns the positions in ids of the rows a caller limited to own rows doesn't own (or that don't
// exist); none for any other caller. Changes and deletes check it first, so they never touch others' rows.
func (a *API) notOwned(ctx context.Context, tc *tableContext, ids []string) ([]int, error) {
	userID, own := ownerOf(ctx)
	if !own {
		return nil, nil
	}
	owned, err := a.ownedRows(ctx, tc, userID, ids)
	if err != nil {
		return nil, err
	}
	var missing []int
	for i, id := range ids {
		if !owned[id] {
			missing = append(missing, i)
		}
	}
	return missing, nil
}
