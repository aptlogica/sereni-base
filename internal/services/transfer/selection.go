// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// ApplySelection returns the file as the review of an import chose it: the tables and fields that were left out are
// removed, and so is everything that cannot exist without them. It follows the @key references of the file:
//   - a table left out takes its fields, views, constraints, functions, triggers and rows; a link to it in another table
//     goes too (and the other end of that link, and the lookups made through it);
//   - a field left out takes the fields whose meta refers to it, the constraints that use it and the other end of its link;
//   - a view stays and loses the field (what filters, sorts, groups or shows it);
//   - a trigger or function that names something removed is removed.
//
// The titles are applied last. The second result says, in words for the user, what was removed because of something else.
// The file given is not changed. An error says what the config asks for that cannot be done (a key that is not in the
// file, a table with no field left).
func ApplySelection(file *dto.BaseExportFile, cfg *dto.SbaseImportConfig) (*dto.BaseExportFile, []string, error) {
	if file == nil || cfg == nil || len(cfg.Tables) == 0 {
		return file, nil, nil
	}
	sel := &selection{file: file, cfg: cfg, tableOf: map[string]string{}, reasons: map[string]string{}, removed: map[string]struct{}{}}
	if err := sel.check(); err != nil {
		return nil, nil, err
	}
	sel.leaveOut()
	sel.cascade()
	if err := sel.checkResult(); err != nil {
		return nil, nil, err
	}
	out := sel.build()
	out.NotImported = append(sel.fieldItems(), sel.items...)
	return out, sel.notes(), nil
}

type selection struct {
	file *dto.BaseExportFile
	cfg  *dto.SbaseImportConfig
	// tableOf is the table key of each field key
	tableOf map[string]string
	// removed holds "@key" of every table, field, and relation that is not imported
	removed map[string]struct{}
	// reasons says why a field or table that was not chosen is removed: key -> reason
	reasons map[string]string
	// order keeps the removed keys in the order they were removed, for the notes
	order []string
	// removedFunctions are the function keys that are removed
	removedFunctions map[string]struct{}
	// relation members: relation key -> keys of its link fields
	relations map[string][]string
	titles    map[string]string
	// extraNotes are the notes about what is not a field: views, constraints, triggers and functions
	extraNotes []string
	// emptyRows and duplicateRows count the rows the cleaning left out
	emptyRows, duplicateRows int
	// items are what was left out and goes to the error log as an entry of its own
	items []dto.NotImportedItem
	// types is what the review chose for the types of the fields (see selection_types.go)
	types *typeState
	// convertErrors are the rows with a value that does not fit the type the review gave a field (table key -> _rid -> why)
	convertErrors map[string]map[string]string
}

const (
	kindColumn                = "Column"
	reasonColumnNotImported   = "it uses the column %q, which is not imported"
	reasonColumnTypeChanged   = "it uses the column %q, whose type changed from %s to %s, so its filters, sorts, groups or settings no longer work"
	reasonUsesRemovedSomewhat = "it uses a table or column that is not imported"
)

func ref(key string) string { return dto.BaseExportRefPrefix + key }

func (s *selection) isRemoved(key string) bool { _, ok := s.removed[ref(key)]; return ok }

// remove marks a table or field as not imported; because says why (empty when the user chose it)
func (s *selection) remove(key, because string) bool {
	if s.isRemoved(key) {
		return false
	}
	s.removed[ref(key)] = struct{}{}
	if because != "" {
		s.reasons[key] = because
		s.order = append(s.order, key)
	}
	return true
}

// check refuses a config that names what is not in the file, or asks for what cannot be done
func (s *selection) check() error {
	s.titles = map[string]string{}
	tables := map[string]dto.BaseExportTable{}
	for _, t := range s.file.Schema.Tables {
		tables[t.Key] = t
		s.titles[t.Key] = t.Title
		for _, f := range t.Fields {
			s.tableOf[f.Key] = t.Key
			s.titles[f.Key] = f.Title
		}
	}
	for _, key := range sortedKeys(s.cfg.Tables) {
		tc := s.cfg.Tables[key]
		t, ok := tables[key]
		if !ok {
			return fmt.Errorf("the settings name table %q, which is not in the file", key)
		}
		if err := checkTitle(tc.Title, "table "+key); err != nil {
			return err
		}
		if err := checkTableFields(t, tc); err != nil {
			return err
		}
	}
	return nil
}

// checkTableFields refuses a config for the fields of a table that names what is not in it, or asks for what cannot be done
func checkTableFields(t dto.BaseExportTable, tc dto.SbaseTableConfig) error {
	fields := map[string]dto.BaseExportField{}
	for _, f := range t.Fields {
		fields[f.Key] = f
	}
	for _, fkey := range sortedKeys(tc.Fields) {
		fc := tc.Fields[fkey]
		f, ok := fields[fkey]
		if !ok {
			return fmt.Errorf("the settings name field %q, which is not in table %q", fkey, t.Key)
		}
		if err := checkTitle(fc.Title, "field "+fkey); err != nil {
			return err
		}
		if err := checkType(f, fc); err != nil {
			return err
		}
		if fc.Include != nil && !*fc.Include {
			if f.System {
				return fmt.Errorf("field %q is a system column: use the system columns option to import it or not", f.Title)
			}
		}
	}
	return nil
}

func checkTitle(title *string, what string) error {
	if title != nil && strings.TrimSpace(*title) == "" {
		return fmt.Errorf("the title of %s cannot be empty", what)
	}
	return nil
}

// leaveOut marks what the user unchecked
func (s *selection) leaveOut() {
	s.removedFunctions = map[string]struct{}{}
	for _, t := range s.file.Schema.Tables {
		tc, named := s.cfg.Tables[t.Key]
		if named && tc.Include != nil && !*tc.Include {
			s.remove(t.Key, "")
			for _, f := range t.Fields {
				s.remove(f.Key, "")
			}
			continue
		}
		for fkey, fc := range tc.Fields {
			if fc.Include != nil && !*fc.Include {
				s.remove(fkey, "")
			}
		}
		s.failTableOfKey(t)
	}
}

// failTableOfKey leaves out a table whose primary key has a field that is not imported: the key cannot be made, so the table
// is not imported (as if it was left out), and it is listed in the error log of the import with the reason. What depends on
// the table goes with it, as for any table that is left out.
func (s *selection) failTableOfKey(t dto.BaseExportTable) {
	for _, k := range t.PrimaryKey {
		if !s.isRemoved(k) {
			continue
		}
		s.remove(t.Key, "")
		for _, f := range t.Fields {
			s.remove(f.Key, "")
		}
		s.leave(kindTable, "", t.Title, fmt.Sprintf("its primary key column %q is not imported", s.titles[k]))
		return
	}
}

// cascade removes what refers to something removed, until nothing more goes
func (s *selection) cascade() {
	s.relations = map[string][]string{}
	for _, t := range s.file.Schema.Tables {
		for _, f := range t.Fields {
			if rel := idString(f.Meta[metaRelationID]); rel != "" && f.UIDT == uidtLinks {
				relKey := strings.TrimPrefix(rel, dto.BaseExportRefPrefix)
				s.relations[relKey] = append(s.relations[relKey], f.Key)
			}
		}
	}
	for changed := true; changed; {
		changed = s.cascadeRelations()
		if s.cascadeFields() {
			changed = true
		}
	}
}

// cascadeRelations removes a relation with a member removed: the other end and the lookups go with it
func (s *selection) cascadeRelations() bool {
	changed := false
	for rel, members := range s.relations {
		if s.isRemoved(rel) {
			continue
		}
		if slices.ContainsFunc(members, s.isRemoved) {
			s.removed[ref(rel)] = struct{}{}
			changed = true
		}
	}
	return changed
}

// cascadeFields removes the fields whose meta refers to something removed
func (s *selection) cascadeFields() bool {
	changed := false
	for _, t := range s.file.Schema.Tables {
		if s.isRemoved(t.Key) {
			continue
		}
		for _, f := range t.Fields {
			if f.System || s.isRemoved(f.Key) {
				continue
			}
			if gone := s.firstRemovedRef(f.Meta); gone != "" {
				s.remove(f.Key, "it uses "+s.describe(gone)+", which is not imported")
				changed = true
			}
		}
	}
	return changed
}

// firstRemovedRef is the first "@key" in meta that is removed, or ""
func (s *selection) firstRemovedRef(meta map[string]any) string {
	refs := map[string]struct{}{}
	collectRefs(meta, refs)
	found := []string{}
	for r := range refs {
		if _, gone := s.removed[r]; gone {
			found = append(found, r)
		}
	}
	sort.Strings(found)
	if len(found) == 0 {
		return ""
	}
	// a table or field says more than a relation, so it is named first
	for _, r := range found {
		if _, named := s.titles[strings.TrimPrefix(r, dto.BaseExportRefPrefix)]; named {
			return r
		}
	}
	return found[0]
}

// describe names what a "@key" is, for a note
func (s *selection) describe(r string) string {
	key := strings.TrimPrefix(r, dto.BaseExportRefPrefix)
	if title, ok := s.titles[key]; ok {
		if _, isField := s.tableOf[key]; isField {
			return fmt.Sprintf("the column %q", title)
		}
		return fmt.Sprintf("the table %q", title)
	}
	return "the other end of this link"
}

// checkResult refuses a selection that leaves a table without fields, or the file without tables
func (s *selection) checkResult() error {
	kept := 0
	for _, t := range s.file.Schema.Tables {
		if s.isRemoved(t.Key) {
			continue
		}
		kept++
		if err := s.checkKeptTable(t); err != nil {
			return err
		}
	}
	if kept == 0 {
		return errors.New("no table is left: include at least one table")
	}
	return nil
}

// checkKeptTable refuses a table that is imported with no field left
func (s *selection) checkKeptTable(t dto.BaseExportTable) error {
	fields := 0
	for _, f := range t.Fields {
		if !f.System && !s.isRemoved(f.Key) {
			fields++
		}
	}
	if fields == 0 {
		return fmt.Errorf("table %q has no field left: include a field or leave the table out", t.Title)
	}
	return nil
}

// notes lists what was removed only because of something else
func (s *selection) notes() []string {
	var out []string
	for _, key := range s.order {
		if title, ok := s.titles[key]; ok {
			table := ""
			if tk, isField := s.tableOf[key]; isField {
				table = fmt.Sprintf(" of table %q", s.titles[tk])
			}
			out = append(out, fmt.Sprintf("field %q%s was not imported: %s", title, table, s.reasons[key]))
		}
	}
	out = append(out, s.extraNotes...)
	for _, it := range s.items {
		out = append(out, it.Note())
	}
	return out
}

// fieldItems lists the fields that were left out only because of something else, each with its reason
func (s *selection) fieldItems() []dto.NotImportedItem {
	var out []dto.NotImportedItem
	for _, key := range s.order {
		if title, ok := s.titles[key]; ok {
			table := ""
			if tk, isField := s.tableOf[key]; isField {
				table = s.titles[tk]
			}
			out = append(out, dto.NotImportedItem{Kind: kindColumn, Table: table, Name: title, Reason: s.reasons[key]})
		}
	}
	return out
}

func (s *selection) leave(kind, table, name, reason string) {
	s.items = append(s.items, dto.NotImportedItem{Kind: kind, Table: table, Name: name, Reason: reason})
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func containsKey(list []string, key string) bool {
	return slices.Contains(list, key)
}

// plainKeys are the keys of what is removed, without the "@"
func (s *selection) plainKeys() []string {
	keys := make([]string, 0, len(s.removed))
	for r := range s.removed {
		keys = append(keys, strings.TrimPrefix(r, dto.BaseExportRefPrefix))
	}
	sort.Strings(keys)
	return keys
}

// mentions reports whether SQL with {key} placeholders names one of the keys
func mentions(sql string, keys []string) bool {
	for _, k := range keys {
		if strings.Contains(sql, "{"+k+"}") {
			return true
		}
	}
	return false
}

// build makes the file that is imported: a copy without what is removed, with the new titles
func (s *selection) build() *dto.BaseExportFile {
	out := *s.file
	out.Schema = dto.BaseExportSchema{}
	out.ConvertErrors = nil
	s.planTypes()
	removedFields := map[string]struct{}{}
	keptTables := map[string]struct{}{}
	for _, t := range s.file.Schema.Tables {
		for _, f := range t.Fields {
			if s.isRemoved(f.Key) {
				removedFields[f.Key] = struct{}{}
			}
		}
		if !s.isRemoved(t.Key) {
			keptTables[t.Key] = struct{}{}
		}
	}
	s.removeAutomations()
	keys := s.plainKeys()

	for _, t := range s.file.Schema.Tables {
		if s.isRemoved(t.Key) {
			continue
		}
		out.Schema.Tables = append(out.Schema.Tables, s.buildTable(t, keys))
	}
	out.Schema.Views = s.keepTopViews(keptTables)
	out.Data = s.buildData(keptTables, removedFields)
	out.ConvertErrors = s.convertErrors
	out.EmptyRows, out.DuplicateRows = s.emptyRows, s.duplicateRows
	return &out
}

// keepTopViews gives the views of the file (format 1.0.0) that belong to a table that is imported and do not use a field that is not
func (s *selection) keepTopViews(keptTables map[string]struct{}) []dto.BaseExportView {
	var views []dto.BaseExportView
	for _, v := range s.file.Schema.Views {
		if _, kept := keptTables[v.Table]; !kept {
			continue
		}
		if field, uses := s.viewUses(v.Meta); uses {
			s.leave(kindView, s.titles[v.Table], v.Title, fmt.Sprintf(reasonColumnNotImported, field))
			continue
		}
		if field, from, to, broken := s.viewBrokenByType(v.Meta); broken {
			s.leave(kindView, s.titles[v.Table], v.Title, fmt.Sprintf(reasonColumnTypeChanged, field, typeLabel(from), typeLabel(to)))
			continue
		}
		v.Meta = cleanViewMeta(v.Meta, s.removed)
		views = append(views, v)
	}
	return views
}

func (s *selection) buildTable(t dto.BaseExportTable, keys []string) dto.BaseExportTable {
	tc := s.cfg.Tables[t.Key]
	title := t.Title
	if tc.Title != nil {
		title = strings.TrimSpace(*tc.Title)
	}
	nt := t
	nt.Title = title
	nt.Fields = nil
	for _, f := range t.Fields {
		if s.isRemoved(f.Key) {
			continue
		}
		fc, hasConfig := tc.Fields[f.Key]
		if hasConfig && fc.Title != nil {
			f.Title = strings.TrimSpace(*fc.Title)
		}
		nt.Fields = append(nt.Fields, s.retype(f, fc, hasConfig))
	}
	nt.Views = s.keepViews(t)
	nt.Constraints = s.keepConstraints(t, keys)
	nt.Functions = nil
	for _, fn := range t.Functions {
		if _, gone := s.removedFunctions[fn.Key]; !gone {
			nt.Functions = append(nt.Functions, fn)
		}
	}
	nt.Triggers = nil
	for _, tr := range t.Triggers {
		if mentions(tr.Context, s.plainKeys()) {
			s.leave(kindTrigger, t.Title, tr.Title, reasonUsesRemovedSomewhat)
			continue
		}
		nt.Triggers = append(nt.Triggers, tr)
	}
	return nt
}

// keepViews gives the views of a table that stay, without the fields that are not imported
func (s *selection) keepViews(t dto.BaseExportTable) []dto.BaseExportView {
	var views []dto.BaseExportView
	for _, v := range t.Views {
		// a view that works from a column that is not imported is not imported either
		if field, uses := s.viewUses(v.Meta); uses {
			s.leave(kindView, t.Title, v.Title, fmt.Sprintf(reasonColumnNotImported, field))
			continue
		}
		if field, from, to, broken := s.viewBrokenByType(v.Meta); broken {
			s.leave(kindView, t.Title, v.Title, fmt.Sprintf(reasonColumnTypeChanged, field, typeLabel(from), typeLabel(to)))
			continue
		}
		cleaned := cleanViewMeta(v.Meta, s.removed)
		if len(cleaned) != len(v.Meta) || !sameViewMeta(cleaned, v.Meta) {
			s.extraNotes = append(s.extraNotes, fmt.Sprintf("view %q of table %q was changed: it no longer uses the fields that are not imported", v.Title, t.Title))
		}
		v.Meta = cleaned
		views = append(views, v)
	}
	return views
}

// keepConstraints gives the constraints of a table that stay
func (s *selection) keepConstraints(t dto.BaseExportTable, keys []string) []dto.BaseExportConstraint {
	var constraints []dto.BaseExportConstraint
	for _, c := range t.Constraints {
		gone := mentions(c.Condition, keys) || slices.ContainsFunc(c.FieldKeys, s.isRemoved)
		// a check written for the old type of a field is not imported; a unique constraint is kept
		if !gone && c.Condition != "" && mentions(c.Condition, s.changedKeys()) {
			s.leave(constraintKind(c.Type), t.Title, c.Title, "it checks a column whose type was changed in the review, and it was written for the old type")
			continue
		}
		if gone {
			s.leave(constraintKind(c.Type), t.Title, c.Title, "it uses a column that is not imported")
			continue
		}
		constraints = append(constraints, c)
	}
	return constraints
}

// sameViewMeta reports whether cleaning left the meta of a view as it was
func sameViewMeta(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if list, ok := v.([]any); ok {
			if old, isList := b[k].([]any); !isList || len(old) != len(list) {
				return false
			}
		}
	}
	return true
}

// removeAutomations removes the functions that use something removed (and the functions of removed tables), and
// the triggers that use a removed function, until nothing more goes
func (s *selection) removeAutomations() {
	for changed := true; changed; {
		changed = false
		keys := s.plainKeys()
		for _, t := range s.file.Schema.Tables {
			if s.removeTableFunctions(t, keys) {
				changed = true
			}
		}
	}
}

// removeTableFunctions removes the functions of a table that use something removed, or all of them when the table is removed;
// it reports whether it removed any
func (s *selection) removeTableFunctions(t dto.BaseExportTable, keys []string) bool {
	changed := false
	for _, fn := range t.Functions {
		if _, done := s.removedFunctions[fn.Key]; done {
			continue
		}
		if s.isRemoved(t.Key) || mentions(fn.Context, keys) {
			s.removedFunctions[fn.Key] = struct{}{}
			s.removed[ref(fn.Key)] = struct{}{}
			if !s.isRemoved(t.Key) {
				s.leave(kindFunction, t.Title, fn.Title, reasonUsesRemovedSomewhat)
			}
			changed = true
		}
	}
	return changed
}

// buildData keeps the rows of the tables that are imported, without the values of the fields that are not, and cleaned by
// the switches of each table
func (s *selection) buildData(keptTables map[string]struct{}, removedFields map[string]struct{}) *dto.BaseExportData {
	if s.file.Data == nil {
		return nil
	}
	data := *s.file.Data
	convertErrors := map[string]map[string]string{}
	defer func() {
		if len(convertErrors) > 0 {
			s.convertErrors = convertErrors
		}
	}()
	data.RowCounts = map[string]int{}
	data.Tables = map[string]dto.BaseExportTableRow{}
	// rows that were cleaned away: the _rid of a repeated row maps to the row that is kept, and the _rid of an empty row to ""
	redirect := map[string]string{}
	tables := map[string]dto.BaseExportTable{}
	for _, t := range s.file.Schema.Tables {
		tables[t.Key] = t
	}
	for k, t := range s.file.Data.Tables {
		if _, kept := keptTables[k]; !kept {
			continue
		}
		rows := s.keepRows(k, t, removedFields, convertErrors)
		if settings := s.cfg.Tables[k].Settings; settings != nil {
			rows = s.cleanRows(tables[k], rows, settings, redirect)
		}
		data.Tables[k] = dto.BaseExportTableRow{Rows: rows}
		data.RowCounts[k] = len(rows)
	}
	for k, n := range s.file.Data.RowCounts {
		_, kept := keptTables[k]
		if _, has := data.RowCounts[k]; kept && !has {
			data.RowCounts[k] = n
		}
	}
	if len(redirect) > 0 {
		s.redirectLinks(&data, tables, redirect)
	}
	return &data
}

// keepRows gives the rows of a table without the values of the fields that are not imported, converted to the new types
func (s *selection) keepRows(key string, t dto.BaseExportTableRow, removedFields map[string]struct{}, convertErrors map[string]map[string]string) []dto.BaseExportRow {
	rows := make([]dto.BaseExportRow, 0, len(t.Rows))
	for _, row := range t.Rows {
		values := make(map[string]any, len(row.Values))
		for fk, v := range row.Values {
			if _, gone := removedFields[fk]; !gone {
				values[fk] = v
			}
		}
		if len(s.changedKeys()) > 0 {
			s.loadRows()
			s.convertRow(key, row, values, convertErrors)
		}
		rows = append(rows, dto.BaseExportRow{RID: row.RID, Values: values})
	}
	return rows
}

// cleanRows applies the cleaning switches of a table to its rows, looking at the fields that are imported only: trim the
// text cells (with "remove empty rows" runs of spaces inside a cell become one, as in the CSV review), then leave out the
// rows that are empty, then the rows that repeat an earlier row. redirect says what happened to a row that was left out.
func (s *selection) cleanRows(t dto.BaseExportTable, rows []dto.BaseExportRow, settings *dto.ImportSettings, redirect map[string]string) []dto.BaseExportRow {
	var fields []string
	for _, f := range t.Fields {
		if !f.System && !s.isRemoved(f.Key) {
			fields = append(fields, f.Key)
		}
	}
	out := make([]dto.BaseExportRow, 0, len(rows))
	seen := map[string]string{}
	empty, dup := 0, 0
	for _, row := range rows {
		if settings.TrimSpaces {
			trimCells(row, fields, settings.RemoveEmptyRows)
		}
		if settings.RemoveEmptyRows && rowIsEmpty(row, fields) {
			redirect[row.RID] = ""
			empty++
			continue
		}
		if settings.RemoveDuplicateRecords && repeatsRow(row, fields, seen, redirect) {
			dup++
			continue
		}
		out = append(out, row)
	}
	// they are only counted, as the flat formats count them: blank and repeated rows are not an error
	s.emptyRows += empty
	s.duplicateRows += dup
	return out
}

// repeatsRow reports whether a row repeats an earlier one (and says where it went in redirect); otherwise it notes the row as seen
func repeatsRow(row dto.BaseExportRow, fields []string, seen, redirect map[string]string) bool {
	sig := rowSignature(row, fields)
	if kept, repeated := seen[sig]; repeated {
		redirect[row.RID] = kept
		return true
	}
	seen[sig] = row.RID
	return false
}

// trimCells trims the text cells of a row; collapse also turns runs of spaces inside a cell into one
func trimCells(row dto.BaseExportRow, fields []string, collapse bool) {
	for _, k := range fields {
		if text, ok := row.Values[k].(string); ok {
			text = strings.TrimSpace(text)
			if collapse {
				text = strings.Join(strings.Fields(text), " ")
			}
			row.Values[k] = text
		}
	}
}

// rowIsEmpty reports whether every imported field of a row is empty: no value, empty text or an empty list
func rowIsEmpty(row dto.BaseExportRow, fields []string) bool {
	for _, k := range fields {
		if !cellIsEmpty(row.Values[k]) {
			return false
		}
	}
	return true
}

// cellIsEmpty reports whether a cell has no value, empty text or an empty list
func cellIsEmpty(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	default:
		return false
	}
}

// rowSignature identifies a row by the values of its imported fields, to find a row that repeats an earlier one
func rowSignature(row dto.BaseExportRow, fields []string) string {
	values := make([]any, len(fields))
	for i, k := range fields {
		values[i] = row.Values[k]
	}
	raw, _ := json.Marshal(values)
	return string(raw)
}

// redirectLinks rewrites the link cells of the rows: a link to a row that was left out as empty goes, and a link to a row
// that was left out as a repeat points at the row that was kept (once)
func (s *selection) redirectLinks(data *dto.BaseExportData, tables map[string]dto.BaseExportTable, redirect map[string]string) {
	for tkey, rows := range data.Tables {
		for _, f := range tables[tkey].Fields {
			if f.UIDT != uidtLinks {
				continue
			}
			for i := range rows.Rows {
				cell, ok := rows.Rows[i].Values[f.Key].([]any)
				if !ok {
					continue
				}
				rows.Rows[i].Values[f.Key] = redirectCell(cell, redirect)
			}
		}
	}
}

// redirectCell rewrites one link cell: a link to a row that is gone is dropped or pointed at the row that was kept (once)
func redirectCell(cell []any, redirect map[string]string) []any {
	seen := map[string]bool{}
	next := make([]any, 0, len(cell))
	for _, c := range cell {
		rid, isText := c.(string)
		if isText {
			if to, moved := redirect[rid]; moved {
				rid = to
			}
			if rid == "" || seen[rid] {
				continue
			}
			seen[rid] = true
			c = rid
		}
		next = append(next, c)
	}
	return next
}

// layoutKeys are the entries of a view's meta that only lay fields out (which are shown, their order and width): a field that
// is not imported is just left out of them, and the view stays
var layoutKeys = map[string]struct{}{"fieldConfig": {}, "columnWidths": {}, "hidden": {}}

// viewUses says whether the meta of a view works from a field that is not imported (a filter, sort or group on it, the field
// a kanban stacks by, the date field of a calendar, ...) and gives the title of the first one
func (s *selection) viewUses(meta map[string]any) (string, bool) {
	refs := map[string]struct{}{}
	for k, v := range meta {
		if _, layout := layoutKeys[k]; !layout {
			collectRefs(v, refs)
		}
	}
	var gone []string
	for r := range refs {
		key := strings.TrimPrefix(r, dto.BaseExportRefPrefix)
		if _, isField := s.tableOf[key]; isField && s.isRemoved(key) {
			gone = append(gone, s.titles[key])
		}
	}
	if len(gone) == 0 {
		return "", false
	}
	sort.Strings(gone)
	return gone[0], true
}
