// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"fmt"
)

// expand=Customer,Customer.Company returns the linked records' fields inside the link objects, instead of
// only their IDs. Each expanded link field costs one query per page, however many records the page has.
const (
	maxExpandDepth     = 2    // Customer.Company, not Customer.Company.Owner
	maxExpandFields    = 5    // link fields expanded in one request, all levels together
	maxExpandPerRecord = 100  // linked records expanded per link cell; the rest keep only their id
	maxExpandTotal     = 5000 // linked records expanded in one request, all fields and levels; the rest keep only their id
	expandKey          = "fields"
)

// expandSet is the link fields to expand, each with what to expand inside its linked records
type expandSet map[*field]*expandNode

type expandNode struct {
	target   *tableContext // the linked table
	children expandSet
	budget   *int // linked records the request may still expand, shared by every node
}

// parseExpand reads expand: link field names or IDs, comma-separated, with a dot for the next level
func (a *API) parseExpand(ctx context.Context, tc *tableContext, values ...string) (expandSet, error) {
	var paths []string
	for _, v := range values {
		paths = append(paths, splitList(v)...)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	set := expandSet{}
	count, budget := 0, maxExpandTotal
	for _, path := range paths {
		if err := a.addExpand(ctx, tc.base, set, tc.fields, path, path, 1, &count, &budget); err != nil {
			return nil, err
		}
	}
	return set, nil
}

// addExpand adds one path to set. fields are the fields of the table the path starts in; full is the path as
// the client sent it, for errors.
func (a *API) addExpand(ctx context.Context, base baseRef, set expandSet, fields []*field, path, full string, depth int, count, budget *int) error {
	if depth > maxExpandDepth {
		return badRequest(fmt.Sprintf("expand: %q goes deeper than %d levels. Read the linked records' own links with another request.",
			full, maxExpandDepth))
	}
	f, rest, err := splitExpandPath(fields, path)
	if err != nil {
		return fieldLookupError(err, "expand", fields, path)
	}
	if f.Type != typeLinks {
		return badRequest(fmt.Sprintf("expand: %q is a %s field; only link fields can be expanded.", f.Name, f.APIType()))
	}
	node := set[f]
	if node == nil {
		if *count++; *count > maxExpandFields {
			return badRequest(fmt.Sprintf("expand: at most %d link fields in one request.", maxExpandFields))
		}
		target, err := a.linkedTable(ctx, base, f)
		if err != nil {
			return err
		}
		if target == nil {
			return badRequest(fmt.Sprintf("expand: the linked table of %q no longer exists.", f.Name))
		}
		if err := a.allowLinkedRead(ctx, base, target.table); err != nil {
			return err
		}
		node = &expandNode{target: target, children: expandSet{}, budget: budget}
		set[f] = node
	}
	if rest == "" {
		return nil
	}
	return a.addExpand(ctx, base, node.children, node.target.fields, rest, full, depth+1, count, budget)
}

// splitExpandPath finds the field a path starts with: the whole path when it names a field (names may hold
// dots), else the longest part before a dot that does. rest is what follows that field's dot.
func splitExpandPath(fields []*field, path string) (*field, string, error) {
	f, err := resolveField(fields, path)
	if err == nil {
		return f, "", nil
	}
	for i := len(path) - 1; i > 0; i-- {
		if path[i] != '.' {
			continue
		}
		if f, prefixErr := resolveField(fields, path[:i]); prefixErr == nil {
			return f, path[i+1:], nil
		}
	}
	return nil, "", err
}

// linkedTable returns the table a link field points to, with its fields; nil when it no longer exists
func (a *API) linkedTable(ctx context.Context, base baseRef, link *field) (*tableContext, error) {
	if link.LinkTargetModelID == "" {
		return nil, nil
	}
	table, err := a.tableByID(ctx, base, link.LinkTargetModelID)
	if err != nil || table == nil {
		return nil, err
	}
	fields, err := a.fields(ctx, base, table)
	if err != nil {
		return nil, err
	}
	return &tableContext{base: base, table: table, fields: fields}, nil
}

// expandedRecords reads the linked records of one expanded link field with one query and returns their fields
// by record ID: the first maxExpandPerRecord linked records of each cell, while the request's budget lasts. The
// node's own expand applies inside. Expanded records carry their link fields as IDs, without lookups.
func (a *API) expandedRecords(ctx context.Context, node *expandNode, linkIDs [][]string, keysByID bool) (map[string]orderedFields, error) {
	var ids []string
	seen := map[string]bool{}
	for _, list := range linkIDs {
		for i, id := range list {
			if i >= maxExpandPerRecord {
				break
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	ids = takeBudget(ids, node.budget)
	out := map[string]orderedFields{}
	if len(ids) == 0 {
		return out, nil
	}
	k, err := a.recordKeyOf(ctx, node.target)
	if err != nil {
		return nil, err
	}
	where, args, err := k.cols.InPredicate("x", ids, 1)
	if err != nil {
		return nil, err
	}
	rows, err := a.queryRows(ctx, fmt.Sprintf(`SELECT row_to_json(x)::text FROM %s AS x WHERE %s ORDER BY %s`,
		a.recordsTable(node.target.table), where, k.cols.OrderBy("x", false)), args...)
	if err != nil {
		return nil, err
	}
	records, err := a.buildRecords(ctx, node.target, rows, node.target.fields, keysByID, node.children, false)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		out[records[i].rowKey] = records[i].Fields
	}
	return out, nil
}

// takeBudget keeps the first IDs the request's expand budget still allows, and spends them
func takeBudget(ids []string, budget *int) []string {
	if len(ids) > *budget {
		ids = ids[:*budget]
	}
	*budget -= len(ids)
	return ids
}

// withExpanded returns the fields to return plus any expanded link field that select left out, in the
// table's field order, so an expanded field is always in the answer
func withExpanded(selected, all []*field, expand expandSet) []*field {
	if len(expand) == 0 {
		return selected
	}
	has := map[*field]bool{}
	for _, f := range selected {
		has[f] = true
	}
	out := selected
	for _, f := range all {
		if expand[f] != nil && !has[f] {
			out = append(out[:len(out):len(out)], f)
		}
	}
	return out
}
