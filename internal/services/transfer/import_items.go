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
	kindView        = "View"
	kindPrimaryKey  = "Primary key"
	kindUniqueKey   = "Unique key"
	kindCheck       = "Check constraint"
	kindFunction    = "Trigger function"
	kindTrigger     = "Trigger"
	kindTable       = "Table"
	kindField       = "Field"
	kindLinkField   = "Link field"
	kindLookupField = "Lookup field"
	kindFieldValues = "Field values"
	kindLink        = "Link"
	kindAttachment  = "Attachment"
	kindStep        = "Step"
)

// logEntry is one error of the log: the sentence that says what was not created (and, when it is because of another
// part, which one, with the number of its entry) and, for a failure of its own, the cleaned reason
type logEntry struct {
	kind   string
	text   string
	reason string
}

// skippedPart is a table or a field the import could not create, with the number of the entry that says why. What
// depends on it points to that number.
type skippedPart struct {
	entry int
	title string
	// table is the title of the table of a field
	table string
}

// record adds an entry to the error log and returns its number (counted from 1)
func (r *importRun) record(kind, text, reason string) int {
	r.entries = append(r.entries, logEntry{kind: kind, text: text, reason: reason})
	return len(r.entries)
}

// leftOut records an item that was not created, with the reason it gives
func (r *importRun) leftOut(kind, table, name, reason string) int {
	return r.record(kind, notCreatedText(kind, table, name), reason)
}

// leftOutErr records an item that was not created because creating it failed; the reason is the message of the error,
// cleaned for the user (see describeFailure)
func (r *importRun) leftOutErr(kind, table, name string, err error) int {
	reason := describeFailure(err).reason
	if reason == "" {
		reason = "it could not be created"
	}
	return r.leftOut(kind, table, name, reason)
}

// leftOutBecause records an item that was not created because another part was not: cause says which part
// ("the field \"Region\" was not created") and entry is the number of the entry that says why that part failed
func (r *importRun) leftOutBecause(kind, table, name, cause string, entry int) int {
	text := strings.TrimSuffix(notCreatedText(kind, table, name), ".") + " because " + cause + fmt.Sprintf(" (see error [%d]).", entry)
	return r.record(kind, text, "")
}

// notCreatedText is the sentence for an item that was not created: `View "Open orders" of table "Customers" was not created.`
func notCreatedText(kind, table, name string) string {
	where := ""
	if table != "" {
		where = fmt.Sprintf(" of table %q", table)
	}
	switch kind {
	case kindPrimaryKey:
		return fmt.Sprintf("The primary key%s was not set.", where)
	case "Column":
		// a column the user's review left out
		return fmt.Sprintf("Field %q%s was not imported.", name, where)
	}
	subject := kind
	if name != "" {
		subject += fmt.Sprintf(" %q", name)
	}
	return subject + where + " was not created."
}

// tableCause is the cause text for a table that was not created
func tableCause(title string) string { return fmt.Sprintf("the table %q was not created", title) }

// fieldCause is the cause text for a field that was not created
func fieldCause(p skippedPart) string {
	return fmt.Sprintf("the field %q of table %q was not created", p.title, p.table)
}

// tableSkipped says whether a table of the file was not created, and the part that tells why
func (r *importRun) tableSkipped(key string) (skippedPart, bool) {
	p, ok := r.skippedTables[key]
	return p, ok
}

// fieldSkipped says whether a field of the file was not created, and the part that tells why
func (r *importRun) fieldSkipped(key string) (skippedPart, bool) {
	p, ok := r.skippedFields[key]
	return p, ok
}

// skippedRef finds out whether a "@key" of a meta (a table or a field) names a part that was not created, and gives the
// words and the entry number for a message
func (r *importRun) skippedRef(ref string) (cause string, entry int, ok bool) {
	key := strings.TrimPrefix(ref, "@")
	if p, hit := r.skippedFields[key]; hit {
		return fieldCause(p), p.entry, true
	}
	if p, hit := r.skippedTables[key]; hit {
		return tableCause(p.title), p.entry, true
	}
	// a relation is named by its key; it was not made when its source link field was not
	if src, isRelation := r.plan.relSource[key]; isRelation {
		if p, hit := r.skippedFields[src]; hit {
			return fieldCause(p), p.entry, true
		}
	}
	return "", 0, false
}

// writeErrors writes the entries of the log: one sentence each, with the reason when the part failed on its own
func (r *importRun) writeErrors(b *strings.Builder) {
	if len(r.entries) == 0 {
		return
	}
	b.WriteString("ERRORS (what could not be created, and why):\n\n")
	for i, e := range r.entries {
		b.WriteString(fmt.Sprintf("[%d] %s\n", i+1, e.text))
		if e.reason != "" {
			b.WriteString(fmt.Sprintf("Reason: %s\n", e.reason))
		}
		b.WriteString("\n")
	}
}

// entriesSummary says of which kinds the entries are ("2 views, 1 unique key")
func (r *importRun) entriesSummary() string {
	counts := map[string]int{}
	for _, e := range r.entries {
		counts[e.kind]++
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
		if n > 1 && !strings.HasSuffix(label, "s") {
			label += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, label))
	}
	return strings.Join(parts, ", ")
}

// constraintKind is the name of a constraint of a file in the log
func constraintKind(constraintType string) string {
	if constraintType == "check" {
		return kindCheck
	}
	return kindUniqueKey
}

// errLeftOut tells the caller that an item was recorded as not created, so the import goes on with the next one
var errLeftOut = errors.New("item not created")
