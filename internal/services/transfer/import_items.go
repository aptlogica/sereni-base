// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Kinds of what an import can leave out besides rows, as the error log names them
const (
	kindView       = "View"
	kindPrimaryKey = "Primary key"
	kindUniqueKey  = "Unique key"
	kindCheck      = "Check constraint"
	kindFunction   = "Trigger function"
	kindTrigger    = "Trigger"
)

// leftOutItem is something of the file that was not imported (a view, a key, a constraint, a trigger or a function), and why.
// It does not stop the import: the base is created without it, and the error log says what is missing and why.
type leftOutItem struct {
	kind, table, name, reason string
}

// leftOut records an item that was not imported
func (r *importRun) leftOut(kind, table, name, reason string) {
	r.leftOutItems = append(r.leftOutItems, leftOutItem{kind: kind, table: table, name: name, reason: reason})
}

// leftOutErr records an item that was not imported because creating it failed; the reason is the message of the error, cleaned
// for the user (see describeFailure)
func (r *importRun) leftOutErr(kind, table, name string, err error) {
	reason := describeFailure(err).reason
	if reason == "" {
		reason = "it could not be created"
	}
	r.leftOut(kind, table, name, reason)
}

// constraintKind is the name of a constraint of a file in the log
func constraintKind(constraintType string) string {
	if constraintType == "check" {
		return kindCheck
	}
	return kindUniqueKey
}

// writeLeftOut writes the items that were not imported, one entry each, with where they were and why they are missing
func (r *importRun) writeLeftOut(b *strings.Builder) {
	if len(r.leftOutItems) == 0 {
		return
	}
	b.WriteString("NOT IMPORTED (views, keys, constraints, triggers and functions that were left out, and why):\n\n")
	for i, it := range r.leftOutItems {
		name := ""
		if it.name != "" {
			name = fmt.Sprintf(" %q", it.name)
		}
		where := ""
		if it.table != "" {
			where = fmt.Sprintf(" in table %q", it.table)
		}
		b.WriteString(fmt.Sprintf("[%d] %s%s%s\n", i+1, it.kind, name, where))
		b.WriteString(fmt.Sprintf("Reason: %s\n\n", it.reason))
	}
}

// leftOutSummary says of which kinds the items left out are ("2 views, 1 unique key")
func (r *importRun) leftOutSummary() string {
	counts := map[string]int{}
	for _, it := range r.leftOutItems {
		counts[it.kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		n := counts[k]
		label := strings.ToLower(k)
		if n > 1 {
			label += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, label))
	}
	return strings.Join(parts, ", ")
}

// errLeftOut tells the caller that an item was recorded as not imported, so the import goes on with the next one
var errLeftOut = errors.New("item not imported")
