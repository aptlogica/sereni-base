// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"fmt"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// typeState is what the review chose for the type and default of the fields, and what that means for the rest of the file
type typeState struct {
	// newType: field key -> the type it is created with, for the fields whose type is not the one of the file
	newType map[string]string
	// fields: every field of the file by key
	fields map[string]dto.BaseExportField
	// rows: table key -> row _rid -> values, of the file as it is (before anything is removed or converted)
	rows map[string]map[string]map[string]interface{}
	// files: attachment ref -> file name
	files map[string]string
}

func trimRef(r string) string { return strings.TrimPrefix(r, dto.BaseExportRefPrefix) }

// checkType refuses a type the review may not give a field: it must be one of the types of the other reviews, or the type
// the file gives it
func checkType(f dto.BaseExportField, fc dto.SbaseFieldConfig) error {
	if fc.UIDT == nil {
		return nil
	}
	want := strings.TrimSpace(*fc.UIDT)
	switch {
	case want == "" || want == f.UIDT:
		return nil
	case f.System:
		return fmt.Errorf("field %q is a system column and its type cannot be changed", f.Title)
	case !isImportFieldType(want):
		return fmt.Errorf("field %q cannot become %q: the types offered are %s", f.Title, want, strings.Join(importFieldTypes, ", "))
	}
	return nil
}

// planTypes works out which fields change type: the ones the review changed, and what depends on them. A link that changes
// takes its other end, and the lookups made through it, as text, because without the link there is nothing to read through.
// Every change is told in the notes; nothing is removed.
func (s *selection) planTypes() {
	st := &typeState{newType: map[string]string{}, fields: map[string]dto.BaseExportField{}}
	s.types = st
	tableTitle := map[string]string{}
	for _, t := range s.file.Schema.Tables {
		tableTitle[t.Key] = t.Title
		for _, f := range t.Fields {
			st.fields[f.Key] = f
		}
	}
	s.chooseTypes(st)
	if len(st.newType) == 0 {
		return
	}
	note := func(f dto.BaseExportField, format string, args ...interface{}) {
		s.extraNotes = append(s.extraNotes, fmt.Sprintf("field %q of table %q "+format, append([]interface{}{f.Title, tableTitle[s.tableOf[f.Key]]}, args...)...))
	}
	for s.propagateTypes(st, note) {
	}
	s.noteTypeUses(st, note)
	// a change of type is not a note by itself: only what depends on the field is told
}

// chooseTypes records the types the review gave to the fields that are imported and whose type is not the one of the file
func (s *selection) chooseTypes(st *typeState) {
	for _, tkey := range sortedKeys(s.cfg.Tables) {
		if s.isRemoved(tkey) {
			continue
		}
		for _, fkey := range sortedKeys(s.cfg.Tables[tkey].Fields) {
			fc := s.cfg.Tables[tkey].Fields[fkey]
			if fc.UIDT == nil || s.isRemoved(fkey) {
				continue
			}
			if want := strings.TrimSpace(*fc.UIDT); want != "" && want != st.fields[fkey].UIDT {
				st.newType[fkey] = want
			}
		}
	}
}

type typeNoter func(f dto.BaseExportField, format string, args ...interface{})

// propagateTypes makes text of the links, lookups and rollups that depend on a field that changed type; it reports whether
// any was found, so that it is run again until nothing more changes
func (s *selection) propagateTypes(st *typeState, note typeNoter) bool {
	changed := false
	for _, t := range s.file.Schema.Tables {
		if s.isRemoved(t.Key) {
			continue
		}
		for _, f := range t.Fields {
			if f.System || s.isRemoved(f.Key) {
				continue
			}
			if _, done := st.newType[f.Key]; done {
				continue
			}
			if s.dependsOnChanged(f, st, note) {
				changed = true
			}
		}
	}
	return changed
}

// dependsOnChanged makes a link, lookup or rollup text when what it reads changed type, and reports whether it did
func (s *selection) dependsOnChanged(f dto.BaseExportField, st *typeState, note typeNoter) bool {
	switch f.UIDT {
	case uidtLinks:
		// the other end of a link that changed
		rel := trimRef(idString(f.Meta[metaRelationID]))
		for _, m := range s.relations[rel] {
			if _, ch := st.newType[m]; ch && m != f.Key {
				st.newType[f.Key] = textFieldType
				note(f, "becomes text: the other end of the link %q changed type", st.fields[m].Title)
				return true
			}
		}
	case uidtLookup, uidtRollup:
		for r := range collectRefsOf(f.Meta) {
			key := trimRef(r)
			if _, ch := st.newType[key]; ch || s.anyMemberChanged(key, st) {
				st.newType[f.Key] = textFieldType
				note(f, "becomes text: it reads through a link or a field whose type changed")
				return true
			}
		}
	}
	return false
}

// anyMemberChanged reports whether a link field of the relation changed type
func (s *selection) anyMemberChanged(relation string, st *typeState) bool {
	for _, m := range s.relations[relation] {
		if _, ch := st.newType[m]; ch {
			return true
		}
	}
	return false
}

// noteTypeUses tells what is kept but was written for the old type: formulas, views, triggers and functions
func (s *selection) noteTypeUses(st *typeState, note typeNoter) {
	var changedKeys []string
	for k := range st.newType {
		changedKeys = append(changedKeys, k)
	}
	for _, t := range s.file.Schema.Tables {
		if s.isRemoved(t.Key) {
			continue
		}
		s.noteFormulas(t, st, changedKeys, note)
		s.noteTableUses(t, st, changedKeys)
	}
}

// noteFormulas tells the formulas of a table that use a field that changed type
func (s *selection) noteFormulas(t dto.BaseExportTable, st *typeState, changedKeys []string, note typeNoter) {
	for _, f := range t.Fields {
		if _, ch := st.newType[f.Key]; ch || f.System || s.isRemoved(f.Key) || f.UIDT != "formula" {
			continue
		}
		formula, _ := f.Meta["formula"].(string)
		if mentions(formula, changedKeys) || refsAny(f.Meta, st.newType) {
			note(f, "uses a field whose type changed: check that the formula still works")
		}
	}
}

// typeFamilies group the field types whose values read the same, so that a change inside a family keeps what was built on
// the field (a view that filters on it): the numbers, and the texts. A change from one family to another, or to or from any
// other type, may break it.
var typeFamilies = map[string]string{
	"number": "numbers", "decimal": "numbers", "currency": "numbers", "percent": "numbers",
	"text": "texts", "longText": "texts",
}

// sameTypeFamily says whether a field that changes from one type to the other keeps the meaning of its values
func sameTypeFamily(from, to string) bool {
	a, ok := typeFamilies[from]
	b, ok2 := typeFamilies[to]
	return ok && ok2 && a == b
}

// viewBrokenByType says whether a view works from a field whose type changed to one that does not read like the old one (a
// filter, sort or group on it, the field a gantt, calendar or kanban view is built on). It gives the title of the first such
// field (by title) and the old and the new type. Only the layout of a view (which fields are shown, their order and width) is
// left alone: it cannot break.
func (s *selection) viewBrokenByType(meta map[string]any) (title, from, to string, broken bool) {
	if s.types == nil || len(s.types.newType) == 0 {
		return "", "", "", false
	}
	refs := map[string]struct{}{}
	for k, v := range meta {
		if _, layout := layoutKeys[k]; !layout {
			collectRefs(v, refs)
		}
	}
	for r := range refs {
		key := trimRef(r)
		now, changed := s.types.newType[key]
		if !changed {
			continue
		}
		was := s.types.fields[key]
		if sameTypeFamily(was.UIDT, now) {
			continue
		}
		if !broken || was.Title < title {
			title, from, to, broken = was.Title, was.UIDT, now, true
		}
	}
	return title, from, to, broken
}

// noteTableUses tells the keys, triggers and functions of a table that use a field that changed type. A view is not told: it is
// either still good (the new type reads like the old one) or it is left out and listed (see viewBrokenByType).
func (s *selection) noteTableUses(t dto.BaseExportTable, st *typeState, changedKeys []string) {
	for _, c := range t.Constraints {
		if c.Condition == "" && anyKeyChanged(c.FieldKeys, st.newType) {
			s.extraNotes = append(s.extraNotes, fmt.Sprintf("unique key %q of table %q uses a field whose type changed: check that its values are still unique", c.Title, t.Title))
		}
	}
	if anyKeyChanged(t.PrimaryKey, st.newType) {
		s.extraNotes = append(s.extraNotes, fmt.Sprintf("the primary key of table %q uses a field whose type changed: check that its values are still unique", t.Title))
	}
	for _, tr := range t.Triggers {
		if mentions(tr.Context, changedKeys) {
			s.extraNotes = append(s.extraNotes, fmt.Sprintf("trigger %q of table %q uses a field whose type changed: it was written for the old type", tr.Title, t.Title))
		}
	}
	for _, fn := range t.Functions {
		if mentions(fn.Context, changedKeys) {
			s.extraNotes = append(s.extraNotes, fmt.Sprintf("function %q of table %q uses a field whose type changed: it was written for the old type", fn.Title, t.Title))
		}
	}
}

func anyKeyChanged(keys []string, changed map[string]string) bool {
	for _, k := range keys {
		if _, ok := changed[k]; ok {
			return true
		}
	}
	return false
}

func collectRefsOf(meta map[string]interface{}) map[string]struct{} {
	refs := map[string]struct{}{}
	collectRefs(meta, refs)
	return refs
}

// refsAny reports whether a meta refers to a field in the set
func refsAny(meta map[string]interface{}, set map[string]string) bool {
	for r := range collectRefsOf(meta) {
		if _, ok := set[trimRef(r)]; ok {
			return true
		}
	}
	return false
}

// retype gives a field the type and default the review chose: the meta of the old type is dropped for the meta of the new
// one, and the default goes into it as the other reviews put it
func (s *selection) retype(f dto.BaseExportField, fc dto.SbaseFieldConfig, hasConfig bool) dto.BaseExportField {
	if s.types == nil {
		return f
	}
	if to, ok := s.types.newType[f.Key]; ok {
		f.Meta = metaForType(f.Meta, to)
		f.UIDT = to
		f.DT = ""
	}
	if hasConfig && fc.DefaultValue != nil {
		f.Meta = withDefault(f.Meta, f.UIDT, *fc.DefaultValue)
	}
	return f
}

// changedKeys are the keys of the fields that change type
func (s *selection) changedKeys() []string {
	if s.types == nil {
		return nil
	}
	return sortedKeys(s.types.newType)
}

// loadRows indexes the rows of the file by table and _rid, for the fields that read other rows
func (s *selection) loadRows() {
	st := s.types
	if st.rows != nil || s.file.Data == nil {
		return
	}
	st.rows = map[string]map[string]map[string]interface{}{}
	for tkey, t := range s.file.Data.Tables {
		byRID := make(map[string]map[string]interface{}, len(t.Rows))
		for _, row := range t.Rows {
			byRID[row.RID] = row.Values
		}
		st.rows[tkey] = byRID
	}
	st.files = map[string]string{}
	for _, a := range s.file.Data.Attachments {
		st.files[a.Ref] = a.Filename
	}
}

// displayKey is the field a link shows from the table it points at: the one the link names, or the first plain field
func (s *selection) displayKey(linkMeta map[string]interface{}, target string) string {
	if k := trimRef(idString(linkMeta["display_column_id"])); k != "" {
		return k
	}
	for _, t := range s.file.Schema.Tables {
		if t.Key != target {
			continue
		}
		for _, f := range t.Fields {
			if !f.System && f.UIDT != uidtLinks && f.UIDT != uidtLookup && f.UIDT != uidtAttachment {
				return f.Key
			}
		}
	}
	return ""
}

// asText writes the value of a field as text: a link as what its rows show, an attachment as its file names, a lookup as the
// values it reads; any other value as its text. row is the row as it is in the file.
func (s *selection) asText(f dto.BaseExportField, row map[string]interface{}, depth int) string {
	st := s.types
	val := row[f.Key]
	switch f.UIDT {
	case uidtLinks:
		target := trimRef(nestedString(f.Meta, "relation", "with"))
		display := s.displayKey(f.Meta, target)
		return s.rowsText(toList(val), target, func(values map[string]interface{}, rid string) string {
			if shown, ok := st.fields[display]; ok && depth < 2 {
				return s.asText(shown, values, depth+1)
			}
			return rid
		})
	case uidtLookup, uidtRollup:
		link, ok := st.fields[trimRef(idString(f.Meta["link_column_id"]))]
		column, found := st.fields[trimRef(idString(f.Meta["lookup_column_id"]))]
		if !ok || !found || depth >= 2 {
			return ""
		}
		target := trimRef(nestedString(link.Meta, "relation", "with"))
		return s.rowsText(toList(row[link.Key]), target, func(values map[string]interface{}, _ string) string {
			return s.asText(column, values, depth+1)
		})
	case uidtAttachment:
		var names []string
		for _, ref := range toList(val) {
			if name := st.files[cellKey(ref)]; name != "" {
				names = append(names, name)
			}
		}
		return strings.Join(names, plainTextSeparator)
	}
	return cellText(val)
}

// rowsText joins what each of the rows of a table shows
func (s *selection) rowsText(rids []interface{}, table string, show func(map[string]interface{}, string) string) string {
	var parts []string
	for _, r := range rids {
		rid := cellKey(r)
		values, ok := s.types.rows[table][rid]
		if !ok {
			continue
		}
		if text := show(values, rid); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, plainTextSeparator)
}

// convertRow writes the values of the fields that change type, for the new type. raw is the row as it is in the file; a
// value that does not fit leaves the cell empty and says why in ConvertErrors, so the row is skipped or the import stops.
func (s *selection) convertRow(tkey string, raw dto.BaseExportRow, values map[string]interface{}, errs map[string]map[string]string) {
	st := s.types
	for _, fk := range s.changedKeys() {
		if s.tableOf[fk] != tkey || s.isRemoved(fk) {
			continue
		}
		f := st.fields[fk]
		out, err := convertCell(st.newType[fk], s.sourceValue(f, raw))
		if err != nil {
			noteConvertError(errs, tkey, raw.RID, f.Title, err)
			out = nil
		}
		if out == nil {
			delete(values, fk)
		} else {
			values[fk] = out
		}
	}
}

// sourceValue gives the value of a field in a row as it is in the file; links, lookups, rollups and attachments are read as text
func (s *selection) sourceValue(f dto.BaseExportField, raw dto.BaseExportRow) interface{} {
	switch f.UIDT {
	case uidtLinks, uidtLookup, uidtRollup, uidtAttachment:
		if text := s.asText(f, raw.Values, 0); text != "" {
			return text
		}
		return nil
	}
	return raw.Values[f.Key]
}

// noteConvertError says why a row cannot be converted; the first reason of a row is the one kept
func noteConvertError(errs map[string]map[string]string, tkey, rid, title string, err error) {
	if errs[tkey] == nil {
		errs[tkey] = map[string]string{}
	}
	if _, has := errs[tkey][rid]; !has {
		errs[tkey][rid] = fmt.Sprintf("field %q: %s", title, err.Error())
	}
}
