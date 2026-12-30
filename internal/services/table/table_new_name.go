// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// The name of the table a split or a merge makes. The limits are the ones of Create Table.
const (
	newTableTitleMin = 3
	newTableTitleMax = 50

	// The word in a generated name: "Projects – split 1", "Projects – merged 1"
	newTableWordSplit = "split"
	newTableWordMerge = "merged"
)

// newTableTitle is the name the new table gets, and what is wrong with it ("" when it can be used). With no name asked
// for, the next free one is generated; a name that was asked for is only checked.
func newTableTitle(asked, source, word string, existing []string) (title, problem string) {
	taken := make(map[string]bool, len(existing))
	for _, t := range existing {
		taken[strings.ToLower(strings.TrimSpace(t))] = true
	}
	title = strings.TrimSpace(asked)
	if title == "" {
		return nextFreeTitle(source, word, taken), ""
	}
	switch n := len([]rune(title)); {
	case n < newTableTitleMin:
		problem = fmt.Sprintf("The name of the new table must have at least %d characters.", newTableTitleMin)
	case n > newTableTitleMax:
		problem = fmt.Sprintf("The name of the new table is longer than %d characters.", newTableTitleMax)
	case taken[strings.ToLower(title)]:
		problem = "A table with this name already exists."
	}
	return title, problem
}

// nextFreeTitle is "<source> – <word> <n>" with the first n that is free. A source name that is too long is cut; the
// number never is. The keys of taken are lower case.
func nextFreeTitle(source, word string, taken map[string]bool) string {
	name := []rune(strings.TrimSpace(source))
	for n := 1; ; n++ {
		ending := fmt.Sprintf(" – %s %d", word, n)
		start := name
		if room := newTableTitleMax - len([]rune(ending)); len(start) > room {
			start = start[:room]
		}
		title := strings.TrimSpace(string(start)) + ending
		if !taken[strings.ToLower(title)] {
			return title
		}
	}
}

// resolveNewTableTitle reads the names in use in the base of the source table and works out the name of the new table.
// When the names cannot be read it returns an error, so a name is never used without being checked.
func (s tableManagementService) resolveNewTableTitle(ctx context.Context, schemaName string, source tenant.Model, asked, word string) (title, problem string, err error) {
	tables, err := s.GetModelByBaseID(ctx, schemaName, source.BaseID.String())
	if err != nil {
		return "", "", fmt.Errorf("read the table names of the base: %w", err)
	}
	existing := make([]string, 0, len(tables))
	for _, t := range tables {
		existing = append(existing, t.Model.Title)
	}
	title, problem = newTableTitle(asked, source.Title, word, existing)
	return title, problem, nil
}
