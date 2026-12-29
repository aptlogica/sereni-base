// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com
package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/rowkey"
)

// Link fields in the public API's record writes. They are written by the same link_rows function as in the app,
// inside the transaction that writes the records, so a record is never saved without its links.

// apiLinkPlan is a link field as link_rows needs it, read before the transaction starts
type apiLinkPlan struct {
	source, target linkSide
	relation       tenant.Relation
	targetKey      rowkey.Key
}

// apiLinkPlans reads the plan of every link field in links, by column ID
func (s tableManagementService) apiLinkPlans(ctx context.Context, schemaName string, model tenant.Model, links [][]dto.APILinkWrite) (map[string]apiLinkPlan, error) {
	plans := map[string]apiLinkPlan{}
	for _, record := range links {
		for _, l := range record {
			if _, known := plans[l.ColumnID]; known {
				continue
			}
			var p apiLinkPlan
			var err error
			p.source, p.target, p.relation, err = s.resolveLinkSides(ctx, schemaName, dto.UpdateRowDataLinksRequest{ModelID: model.ID.String(), ColumnId: l.ColumnID})
			if err != nil {
				return nil, err
			}
			if p.targetKey, err = s.tableKey(ctx, p.target.TableName); err != nil {
				return nil, err
			}
			plans[l.ColumnID] = p
		}
	}
	return plans, nil
}

// writeAPILinks makes the link fields of the written records hold exactly the records asked for. rows are the
// records as written, in the order of links. It returns them as they are after all links are set; on an error,
// the position of the record that failed.
func (s tableManagementService) writeAPILinks(ctx context.Context, tx *sql.Tx, table string, key rowkey.Key, rows []map[string]interface{},
	links [][]dto.APILinkWrite, plans map[string]apiLinkPlan) ([]map[string]interface{}, int, error) {
	if len(plans) == 0 {
		return rows, 0, nil
	}
	rowKeys := make([]string, len(rows))
	for i, row := range rows {
		var err error
		if rowKeys[i], err = key.EncodeRow(row); err != nil {
			return nil, i, rowKeyError(err)
		}
	}
	for i, record := range links {
		for _, l := range record {
			if err := s.writeAPILink(ctx, tx, table, key, rowKeys[i], l, plans[l.ColumnID]); err != nil {
				return nil, i, err
			}
		}
	}
	// Setting one record's links can change others of the request, so all are read again at the end
	for i := range rows {
		row, err := lockAPIRow(ctx, tx, table, key, rowKeys[i])
		if err != nil {
			return nil, i, err
		}
		rows[i] = withRowKey(key, row)
	}
	return rows, 0, nil
}

func (s tableManagementService) writeAPILink(ctx context.Context, tx *sql.Tx, table string, key rowkey.Key, rowKey string, l dto.APILinkWrite, p apiLinkPlan) error {
	row, err := lockAPIRow(ctx, tx, table, key, rowKey)
	if err != nil {
		return err
	}
	have, err := linkedRowKeys(ctx, tx, row[p.source.ColumnName], p)
	if err != nil {
		return err
	}
	want := make([]string, len(l.Targets))
	keep := map[string]bool{}
	for i, t := range l.Targets {
		want[i] = canonicalRowKey(p.targetKey, t)
		keep[want[i]] = true
	}
	had := map[string]bool{}
	for _, t := range have {
		had[t] = true
		if keep[t] {
			continue
		}
		if err := callLinkRows(ctx, tx, p, linkActionUnlink, rowKey, t, l); err != nil {
			return err
		}
	}
	for _, t := range want {
		if had[t] {
			continue
		}
		if isSelfRelation(p.relation) && t == canonicalRowKey(key, rowKey) {
			return &app_errors.LinkWriteError{ColumnID: l.ColumnID, Target: t, Err: app_errors.SelfReferenceNotAllowed}
		}
		had[t] = true
		if err := callLinkRows(ctx, tx, p, linkActionLink, rowKey, t, l); err != nil {
			return err
		}
	}
	return nil
}

// lockAPIRow reads a record inside the transaction and locks it until the end
func lockAPIRow(ctx context.Context, tx *sql.Tx, table string, key rowkey.Key, rowKey string) (map[string]interface{}, error) {
	cond, args, err := key.PredicateFor("t", rowKey, 1)
	if err != nil {
		return nil, rowKeyError(err)
	}
	return scanAPIRow(tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT row_to_json(t)::text FROM %s AS t WHERE %s FOR UPDATE`, table, cond), args...))
}

// linkedRowKeys reads the row keys of the linked records from a link cell. The cell holds their key values; an
// object with other values, written by an older version, is looked up in the linked table.
func linkedRowKeys(ctx context.Context, tx *sql.Tx, cell interface{}, p apiLinkPlan) ([]string, error) {
	list, _ := cell.([]interface{})
	out := make([]string, 0, len(list))
	for _, item := range list {
		obj, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		rk, err := p.targetKey.EncodeRow(obj)
		if err != nil {
			raw, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			row, err := scanAPIRow(tx.QueryRowContext(ctx, fmt.Sprintf(
				`SELECT row_to_json(x)::text FROM %s AS x WHERE to_jsonb(x) @> $1::jsonb LIMIT 1`, p.target.TableName), string(raw)))
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return nil, err
			}
			if rk, err = p.targetKey.EncodeRow(row); err != nil {
				return nil, rowKeyError(err)
			}
		}
		out = append(out, canonicalRowKey(p.targetKey, rk))
	}
	return out, nil
}

// callLinkRows is linkRows inside a transaction
func callLinkRows(ctx context.Context, tx *sql.Tx, p apiLinkPlan, action, sourceRow, targetRow string, l dto.APILinkWrite) error {
	var status string
	err := tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s.%s(p_relation_type => $1, p_single_column => $2, p_is_self => $3, p_action => $4,
		p_source_table => $5, p_source_column => $6, p_source_is_array => $7, p_target_table => $8, p_target_column => $9,
		p_target_is_array => $10, p_source_row => $11, p_target_row => $12, p_updated_by => $13)`, constant.MasterDatabase, linkRowsFunctionName),
		p.relation.RelationType, isSingleColumnRelation(p.relation), isSelfRelation(p.relation), action,
		p.source.TableName, p.source.ColumnName, p.source.IsMulti, p.target.TableName, p.target.ColumnName, p.target.IsMulti,
		strings.TrimSpace(sourceRow), strings.TrimSpace(targetRow), l.UpdatedBy).Scan(&status)
	if err != nil {
		return err
	}
	if err := linkStatusError(status); err != nil {
		return &app_errors.LinkWriteError{ColumnID: l.ColumnID, Target: targetRow, Err: err}
	}
	return nil
}
