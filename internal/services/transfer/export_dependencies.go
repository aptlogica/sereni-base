// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// ExportDependencies lists the tables of a base and which table needs which. It applies the rules the export applies
// when a table is left out: a link field to a table that is not exported, a lookup or rollup read through such a
// link, and a trigger or function whose SQL uses the other table. includeAutomations says whether the triggers and
// functions are looked at (the user may not read them).
func (s *baseTransferService) ExportDependencies(ctx context.Context, schemaName, baseID string, includeAutomations bool) (*dto.ExportDependencies, error) {
	if _, err := s.baseService.GetBaseByID(ctx, schemaName, baseID); err != nil {
		return nil, err
	}
	responses, err := s.tableService.GetModelByBaseID(ctx, schemaName, baseID)
	if err != nil {
		return nil, err
	}
	tables, _, err := s.loadExportTables(ctx, schemaName, responses)
	if err != nil {
		return nil, err
	}

	out := &dto.ExportDependencies{Tables: []dto.ExportTableInfo{}, Dependencies: []dto.ExportDependency{}}
	byID := map[string]*exportTable{}
	for _, t := range tables {
		byID[t.model.ID.String()] = t
	}
	for _, t := range tables {
		out.Tables = append(out.Tables, auxTableInfo(t, byID))
	}
	add := auxDependencyAdder(out)

	// the table each link field points at, to follow the lookups and rollups built on it
	linkTarget := auxLinkTargets(tables, byID, add)
	auxAddLookupDependencies(tables, linkTarget, add)

	if includeAutomations && s.automations != nil {
		if err := s.auxAddAutomationDependencies(ctx, schemaName, tables, add); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// auxDependencyAdder returns a function that adds a dependency to out once, ignoring a table that needs itself.
func auxDependencyAdder(out *dto.ExportDependencies) func(from, to *exportTable, kind, item string) {
	seen := map[string]struct{}{}
	return func(from, to *exportTable, kind, item string) {
		if from == nil || to == nil || from == to {
			return
		}
		key := strings.Join([]string{from.model.ID.String(), to.model.ID.String(), kind, item}, "|")
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out.Dependencies = append(out.Dependencies, dto.ExportDependency{
			TableID:        from.model.ID.String(),
			TableTitle:     from.model.Title,
			DependsOnID:    to.model.ID.String(),
			DependsOnTitle: to.model.Title,
			Kind:           kind,
			Item:           item,
		})
	}
}

// auxTableInfo describes a table and its filterable fields.
func auxTableInfo(t *exportTable, byID map[string]*exportTable) dto.ExportTableInfo {
	info := dto.ExportTableInfo{ID: t.model.ID.String(), Title: t.model.Title, Fields: []dto.ExportFieldInfo{}}
	for _, c := range t.columns {
		if field, ok := auxFieldInfo(c, byID); ok {
			info.Fields = append(info.Fields, field)
		}
	}
	return info
}

// auxFieldInfo describes a field a row filter can use; ok is false for a field that cannot be filtered.
func auxFieldInfo(c dto.ColumnResponse, byID map[string]*exportTable) (dto.ExportFieldInfo, bool) {
	if !isFilterableField(c) {
		return dto.ExportFieldInfo{}, false
	}
	field := dto.ExportFieldInfo{ID: c.ID.String(), Title: c.Title, UIDT: c.UIDT, Options: filterOptions(c)}
	switch c.UIDT {
	case uidtLinks:
		auxAddLinkInfo(&field, c, byID)
	case uidtLookup:
		auxAddLookupInfo(&field, c, byID)
	}
	// like in a table view, a lookup of an attachment or a date time cannot be filtered
	return field, field.LookupType != lookupNotFilterable
}

// auxAddLinkInfo names the table a link field points at and the column of it the link shows.
func auxAddLinkInfo(field *dto.ExportFieldInfo, c dto.ColumnResponse, byID map[string]*exportTable) {
	if target := byID[idString(nestedString(c.Meta, "relation", "with"))]; target != nil {
		field.LinkedTable = target.model.Title
		field.LinkedTableID = target.model.ID.String()
		field.DisplayColumnID = idString(c.Meta["display_column_id"])
	}
}

// auxAddLookupInfo names what a lookup shows and the type it is filtered as; a lookup of a multi-select gets the
// options of that field.
func auxAddLookupInfo(field *dto.ExportFieldInfo, c dto.ColumnResponse, byID map[string]*exportTable) {
	source, owner, ok := lookupSourceColumn(c, byID)
	if !ok {
		return
	}
	field.LookupOf = owner.model.Title + "." + source.Title
	field.LookupType = lookupFilterType(source)
	if field.LookupType == lookupAsMultiSelect {
		field.Options = filterOptions(source)
	}
}

// lookupSourceColumn returns the field a lookup shows and its table (not found when the field it reads is gone).
func lookupSourceColumn(c dto.ColumnResponse, byID map[string]*exportTable) (dto.ColumnResponse, *exportTable, bool) {
	id := strings.TrimPrefix(idString(c.Meta["lookup_column_id"]), dto.BaseExportRefPrefix)
	for _, t := range byID {
		for _, col := range t.columns {
			if col.ID.String() == id {
				return col, t, true
			}
		}
	}
	return dto.ColumnResponse{}, nil, false
}

// auxLinkTargets maps every link field to the table it points at and records the link dependencies.
func auxLinkTargets(tables []*exportTable, byID map[string]*exportTable, add func(from, to *exportTable, kind, item string)) map[string]*exportTable {
	linkTarget := map[string]*exportTable{}
	for _, t := range tables {
		for _, c := range t.columns {
			if c.UIDT != uidtLinks {
				continue
			}
			if target := byID[idString(nestedString(c.Meta, "relation", "with"))]; target != nil {
				linkTarget[c.ID.String()] = target
				add(t, target, dto.ExportDependencyLink, c.Title)
			}
		}
	}
	return linkTarget
}

// auxAddLookupDependencies records the lookups and rollups read through a link to another table.
func auxAddLookupDependencies(tables []*exportTable, linkTarget map[string]*exportTable, add func(from, to *exportTable, kind, item string)) {
	for _, t := range tables {
		for _, c := range t.columns {
			if c.UIDT != uidtLookup && c.UIDT != "rollup" {
				continue
			}
			if target := linkTarget[idString(c.Meta["link_column_id"])]; target != nil {
				add(t, target, dto.ExportDependencyLookup, c.Title)
			}
		}
	}
}

// auxAddTableUses records the other tables whose alias the SQL of an automation uses.
func auxAddTableUses(t *exportTable, a tenant.Automation, tables []*exportTable, add func(from, to *exportTable, kind, item string)) {
	for _, other := range tables {
		if other != t && containsWord(a.Context, other.model.Alias) {
			add(t, other, dto.ExportDependencyTrigger, a.Title)
		}
	}
}

// auxAddAutomationDependencies records the triggers and functions whose SQL uses another table.
func (s *baseTransferService) auxAddAutomationDependencies(ctx context.Context, schemaName string, tables []*exportTable, add func(from, to *exportTable, kind, item string)) error {
	for _, t := range tables {
		list, err := s.automations.List(ctx, schemaName, t.model.ID.String())
		if err != nil {
			return err
		}
		for _, a := range list {
			if a.Type != tenant.AutomationTypeTrigger && a.Type != tenant.AutomationTypeFunction {
				continue
			}
			auxAddTableUses(t, a, tables, add)
		}
	}
	return nil
}
