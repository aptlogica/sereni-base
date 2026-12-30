// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
	"github.com/aptlogica/sereni-base/internal/utils/helpers"
	"github.com/lib/pq"
)

const mergeSampleRows = 100

// mergeTable is one table that takes part in a merge
type mergeTable struct {
	in    dto.MergeTableInput
	model tenant.Model
	// live holds the fields that are not deleted, user the ones that are not system fields
	live, user []dto.ColumnResponse
	// chosen are the fields taken from the table (a columns merge: the fields brought into the base table)
	chosen []dto.ColumnResponse
	// rows are the rows that are merged (after the filter); ids are their ids
	rows []map[string]interface{}
	ids  []int64
	// total is how many rows the table has, whatever the filter
	total int
}

// mergeField is a field of the result
type mergeField struct {
	key       string
	title     string
	uidt      string
	fromTable string
	isNew     bool
	meta      map[string]interface{}
	desc      string
	// column is the existing field of the base table, nil for a new field; columnName is its name in the result table
	column     *dto.ColumnResponse
	columnName string
	// optionsAdded is true when select options were added to an existing field
	optionsAdded bool
}

// mergePair is one row of a columns merge: a row of the base table and a row of the other table (either can be missing)
type mergePair struct {
	baseID  int64
	hasBase bool
	inc     map[string]interface{}
}

// mergePlan is everything a merge needs, worked out before anything is written
type mergePlan struct {
	req      dto.MergeTablesRequest
	baseTbl  *mergeTable
	tables   []*mergeTable
	incoming []*mergeTable
	thisID   string
	// newTable is true when the result is a new table
	newTable bool
	// title is the name of the new table: the one asked for, or a generated one
	title  string
	fields []*mergeField
	// rowsMap (rows merge): for an incoming table, the result field of each of its fields, by field id
	rowsMap map[*mergeTable]map[string]*mergeField
	// brought (columns merge): for an incoming table, the new field of each field it brings, by field id
	brought map[*mergeTable]map[string]*mergeField
	// pairs (columns merge): the rows of the result, in order. A pair holds a row of the base table and/or a row of the
	// other table.
	pairs       []mergePair
	existingRow int
	addedRows   int
	rowCount    int
	errors      []string
	warnings    []string
}

func (p *mergePlan) fail(msg string) { p.errors = append(p.errors, msg) }
func (p *mergePlan) warn(msg string) { p.warnings = append(p.warnings, msg) }

// mergeTypesFit tells whether values of one field type can go into a field of another type
func mergeTypesFit(from, to string) bool {
	if from == to {
		return true
	}
	text := func(u string) bool { return u == uidtText || u == "longText" }
	return text(from) && text(to)
}

func (s tableManagementService) PreviewMergeTables(ctx context.Context, schemaName, modelID string, req dto.MergeTablesRequest) (dto.MergePreviewResponse, error) {
	if req.NameOnly {
		return s.previewMergeName(ctx, schemaName, modelID, req)
	}
	plan, err := s.planMerge(ctx, schemaName, modelID, req)
	if err != nil {
		return dto.MergePreviewResponse{}, err
	}
	return plan.preview(), nil
}

// previewMergeName only works out or checks the name of the new table; the tables to merge are not looked at
func (s tableManagementService) previewMergeName(ctx context.Context, schemaName, modelID string, req dto.MergeTablesRequest) (dto.MergePreviewResponse, error) {
	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return dto.MergePreviewResponse{}, app_errors.TableNotFound
	}
	p := &mergePlan{req: req, thisID: modelID, newTable: true}
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, model, req.NewTableTitle, newTableWordMerge)
	if err != nil {
		return dto.MergePreviewResponse{}, err
	}
	p.title = title
	if problem != "" {
		p.fail(problem)
	}
	return p.preview(), nil
}

func (s tableManagementService) MergeTables(ctx context.Context, schemaName, modelID, userID string, req dto.MergeTablesRequest) (dto.MergeTablesResponse, error) {
	plan, err := s.planMerge(ctx, schemaName, modelID, req)
	if err != nil {
		return dto.MergeTablesResponse{}, err
	}
	if len(plan.errors) > 0 {
		return dto.MergeTablesResponse{}, &dto.MergeTablesError{Problems: plan.errors}
	}

	// 1. The target: a new table with its fields, or the new fields added to the existing one
	target, undo, err := s.prepareMergeTarget(ctx, schemaName, userID, plan)
	if err != nil {
		return dto.MergeTablesResponse{}, err
	}
	rollback := func(cause error) (dto.MergeTablesResponse, error) {
		undo()
		return dto.MergeTablesResponse{}, cause
	}

	// 2. The data, then a check that every row arrived
	if plan.req.Kind == dto.MergeKindRows {
		err = s.copyMergedRows(ctx, schemaName, plan, target)
	} else {
		err = s.copyMergedColumns(ctx, schemaName, plan, target)
	}
	if err != nil {
		return rollback(err)
	}
	count, err := s.countRows(schemaName, target.Model.Alias)
	if err != nil {
		return rollback(err)
	}
	if count != plan.rowCount {
		return rollback(fmt.Errorf("merge check failed: %d rows were planned but the table has %d", plan.rowCount, count))
	}

	// 3. Only now is anything deleted from the tables it came from (when asked to)
	if plan.req.DeleteData {
		if err := s.deleteMergedData(ctx, schemaName, plan); err != nil {
			logger.Get().Error().Err(err).Str("table", modelID).Msg("A merge was done but the merged data could not be deleted from its tables")
			return dto.MergeTablesResponse{}, fmt.Errorf("the tables were merged into %q, but deleting the merged data failed: %w", target.Model.Title, err)
		}
	}
	final, err := s.GetTableByID(ctx, target.Model.ID.String(), schemaName)
	if err == nil {
		target = final
	}
	target.Records = nil
	return dto.MergeTablesResponse{Kind: plan.req.Kind, Table: target, RowCount: plan.rowCount, AddedRows: plan.addedRows, Warnings: plan.warnings}, nil
}

// planMerge checks the request against the tables and works out what the merge would do
func (s tableManagementService) planMerge(ctx context.Context, schemaName, modelID string, req dto.MergeTablesRequest) (*mergePlan, error) {
	p := &mergePlan{req: req, thisID: modelID, newTable: req.TargetTableID == "", rowsMap: map[*mergeTable]map[string]*mergeField{}, brought: map[*mergeTable]map[string]*mergeField{}}
	if err := s.loadMergeTables(ctx, schemaName, p); err != nil {
		return nil, err
	}
	if len(p.errors) > 0 && p.baseTbl == nil {
		return p, nil
	}
	if err := s.checkMergeTitle(ctx, schemaName, p); err != nil {
		return nil, err
	}
	for _, t := range p.tables {
		s.pickMergeColumns(p, t)
	}
	var err error
	if req.Kind == dto.MergeKindRows {
		err = s.planRowsMerge(ctx, schemaName, p)
	} else {
		err = s.planColumnsMerge(ctx, schemaName, p)
	}
	if err != nil {
		return nil, err
	}
	if req.DeleteData && len(p.errors) == 0 {
		err = s.planMergeDelete(ctx, schemaName, p)
	}
	return p, err
}

// loadMergeTables reads the tables of the request and checks the request as a whole
func (s tableManagementService) loadMergeTables(ctx context.Context, schemaName string, p *mergePlan) error {
	if len(p.req.Tables) != 2 {
		p.fail("Merge works with exactly two tables.")
		return nil
	}
	p.checkMergeRequest()
	seen := map[string]bool{}
	for _, in := range p.req.Tables {
		if seen[in.TableID] {
			p.fail("The same table is chosen twice.")
			continue
		}
		seen[in.TableID] = true
		t, err := s.loadMergeTable(ctx, schemaName, in)
		if err != nil {
			return err
		}
		if t.model.MM {
			p.fail(fmt.Sprintf("“%s” only links two other tables and cannot be merged.", t.model.Title))
		}
		if len(p.tables) > 0 && t.model.BaseID != p.tables[0].model.BaseID {
			p.fail("The tables are not in the same base.")
		}
		p.tables = append(p.tables, t)
	}
	p.assignMergeTables(seen)
	return nil
}

// checkMergeRequest checks that the options of the request go together
func (p *mergePlan) checkMergeRequest() {
	if p.newTable {
		return
	}
	req := p.req
	if strings.TrimSpace(req.NewTableTitle) != "" {
		p.fail("Choose where to merge: into a new table or into one of the tables.")
	}
	if req.Kind == dto.MergeKindColumns && (req.Unmatched == dto.MergeUnmatchedDrop || req.Unmatched == dto.MergeUnmatchedAll) {
		p.fail("Leaving rows out, or adding the rows of the other table, only works when merging into a new table.")
	}
}

// loadMergeTable reads one table of the request with its fields
func (s tableManagementService) loadMergeTable(ctx context.Context, schemaName string, in dto.MergeTableInput) (*mergeTable, error) {
	model, err := s.modelService.GetModelByID(ctx, schemaName, in.TableID)
	if err != nil {
		return nil, app_errors.TableNotFound
	}
	columns, err := s.GetColumnsByModelID(ctx, schemaName, in.TableID)
	if err != nil {
		return nil, err
	}
	t := &mergeTable{in: in, model: model}
	for _, c := range columns {
		if c.Deleted != nil && *c.Deleted {
			continue
		}
		t.live = append(t.live, c)
		if c.System == nil || !*c.System {
			t.user = append(t.user, c)
		}
	}
	sortByOrder(t.live)
	sortByOrder(t.user)
	return t, nil
}

// assignMergeTables decides which table is the base table and which ones come in; seen holds the ids of the chosen tables
func (p *mergePlan) assignMergeTables(seen map[string]bool) {
	if !seen[p.thisID] {
		p.fail("This table must be one of the tables to merge.")
	}
	baseID := p.thisID
	if !p.newTable {
		baseID = p.req.TargetTableID
		if !seen[baseID] {
			p.fail("The table to merge into must be one of the tables to merge.")
		}
	}
	for _, t := range p.tables {
		if t.model.ID.String() == baseID {
			p.baseTbl = t
		} else {
			p.incoming = append(p.incoming, t)
		}
	}
}

// checkMergeTitle works out or checks the name of the new table
func (s tableManagementService) checkMergeTitle(ctx context.Context, schemaName string, p *mergePlan) error {
	if !p.newTable || p.baseTbl == nil {
		return nil
	}
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, p.baseTbl.model, p.req.NewTableTitle, newTableWordMerge)
	if err != nil {
		return err
	}
	p.title = title
	if problem != "" {
		p.fail(problem)
	}
	return nil
}

// pickMergeColumns works out which fields are taken from a table
func (s tableManagementService) pickMergeColumns(p *mergePlan, t *mergeTable) {
	if p.baseTbl == nil {
		return
	}
	isExistingBase := t == p.baseTbl && !p.newTable
	if t.in.ColumnIDs == nil {
		var left []string
		t.chosen, left = splitRowColumns(t.user)
		if len(left) > 0 && !isExistingBase {
			p.warn(fmt.Sprintf("Link, lookup and formula columns (%s) of “%s” are not merged.", strings.Join(left, ", "), t.model.Title))
		}
	} else {
		p.pickAskedColumns(t)
	}
	if len(t.chosen) == 0 && !isExistingBase {
		p.fail(fmt.Sprintf("Choose at least one column of “%s”.", t.model.Title))
	}
}

// pickAskedColumns takes the fields the request names from a table
func (p *mergePlan) pickAskedColumns(t *mergeTable) {
	byID := map[string]dto.ColumnResponse{}
	for _, c := range t.user {
		byID[c.ID.String()] = c
	}
	seen := map[string]bool{}
	for _, id := range t.in.ColumnIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		c, ok := byID[id]
		if !ok {
			p.fail(fmt.Sprintf("A chosen column does not exist in “%s”.", t.model.Title))
			continue
		}
		if what, bad := splitUnsupportedUIDT[c.UIDT]; bad {
			p.fail(fmt.Sprintf("“%s” is %s and cannot be merged.", c.Title, what))
		}
		t.chosen = append(t.chosen, c)
	}
	sortByOrder(t.chosen)
}

// readMergeRows reads the rows of a table and keeps the ones that match its filter
func (s tableManagementService) readMergeRows(schemaName string, p *mergePlan, t *mergeTable, filter bool) error {
	sp := &splitPlan{model: t.model}
	if err := s.readSourceRows(schemaName, sp); err != nil {
		return err
	}
	t.total = sp.totalRows
	t.rows = sp.rows
	if filter && t.in.Filter != nil && len(t.in.Filter.Conditions) > 0 {
		fp := &splitPlan{req: dto.SplitTableRequest{Filter: t.in.Filter}, live: t.live}
		fp.failUnsupportedFilterColumns()
		if len(fp.errors) == 0 {
			fp.errors = transfer.ValidateRowFilter(t.model.Title, t.live, *t.in.Filter)
		}
		if len(fp.errors) > 0 {
			p.errors = append(p.errors, fp.errors...)
			t.rows = nil
			return nil
		}
		t.rows = transfer.FilterRecordsByConditions(t.rows, t.live, *t.in.Filter)
	}
	// The copy keeps the order of the ids, so the preview shows them in that order too
	sort.SliceStable(t.rows, func(i, j int) bool {
		a, _ := toInt64(t.rows[i]["id"])
		b, _ := toInt64(t.rows[j]["id"])
		return a < b
	})
	for _, r := range t.rows {
		id, ok := toInt64(r["id"])
		if !ok {
			return fmt.Errorf("a row has no id")
		}
		t.ids = append(t.ids, id)
	}
	return nil
}

// addField puts a field in the result, giving a new field a title that is not used yet
func (p *mergePlan) addField(f *mergeField) *mergeField {
	if f.isNew {
		base := f.title
		for n := 2; p.titleTaken(f.title); n++ {
			f.title = fmt.Sprintf("%s (%d)", base, n)
		}
	}
	p.fields = append(p.fields, f)
	return f
}

func (p *mergePlan) titleTaken(title string) bool {
	for _, f := range p.fields {
		if strings.EqualFold(f.title, title) {
			return true
		}
	}
	if !p.newTable && p.baseTbl != nil {
		for _, c := range p.baseTbl.user {
			if strings.EqualFold(c.Title, title) {
				return true
			}
		}
	}
	return false
}

func newFieldOf(c dto.ColumnResponse, from string) *mergeField {
	meta := map[string]interface{}{}
	maps.Copy(meta, c.Meta)
	return &mergeField{key: c.ID.String(), title: c.Title, uidt: c.UIDT, fromTable: from, meta: meta, desc: c.Description}
}

// baseFields puts the fields of the base table in the result
func (p *mergePlan) baseFields() {
	b := p.baseTbl
	cols := b.chosen
	if !p.newTable {
		cols = nil
		for _, c := range b.user {
			if _, bad := splitUnsupportedUIDT[c.UIDT]; !bad {
				cols = append(cols, c)
			}
		}
	}
	for _, c := range cols {
		f := newFieldOf(c, b.model.Title)
		if !p.newTable {
			cc := c
			f.column = &cc
			f.columnName = c.ColumnName
		}
		p.addField(f)
	}
}

func (p *mergePlan) fieldByKey(key string) *mergeField {
	for _, f := range p.fields {
		if f.key == key && !f.isNew {
			return f
		}
	}
	return nil
}

// addMissingOptions adds the select options of src that the result field does not have
func addMissingOptions(f *mergeField, src dto.ColumnResponse) {
	if f.uidt != "select" && f.uidt != "multiSelect" {
		return
	}
	have := map[string]bool{}
	for _, n := range optionNames(f.meta) {
		have[n] = true
	}
	list, _ := f.meta[metaOptionsKey].([]interface{})
	srcList, _ := src.Meta[metaOptionsKey].([]interface{})
	for _, o := range srcList {
		name := ""
		switch v := o.(type) {
		case string:
			name = v
		case map[string]interface{}:
			name, _ = v["option"].(string)
		}
		if name != "" && !have[name] {
			have[name] = true
			list = append(list, o)
			f.optionsAdded = true
		}
	}
	if len(list) > 0 {
		f.meta[metaOptionsKey] = list
	}
}

func (s tableManagementService) planRowsMerge(ctx context.Context, schemaName string, p *mergePlan) error {
	if p.baseTbl == nil {
		return nil
	}
	b := p.baseTbl
	p.baseFields()
	// the rows of the base table are read in both cases: the preview shows them with the added rows
	if err := s.readMergeRows(schemaName, p, b, p.newTable); err != nil {
		return err
	}
	if p.newTable {
		p.rowCount += len(b.ids)
	} else {
		p.existingRow = len(b.ids)
		p.rowCount = p.existingRow
	}
	newFields := map[string]*mergeField{}
	for _, t := range p.incoming {
		if err := s.readMergeRows(schemaName, p, t, true); err != nil {
			return err
		}
		p.rowsMap[t] = p.mapMergeColumns(t, newFields)
		p.addedRows += len(t.ids)
		if len(t.ids) == 0 && len(p.errors) == 0 {
			p.fail(fmt.Sprintf("No rows of “%s” are merged.", t.model.Title))
		}
	}
	if p.newTable {
		p.addedRows += len(b.ids)
	}
	p.rowCount = p.existingRow + p.addedRows
	if p.newTable && len(b.ids) == 0 && len(p.errors) == 0 {
		p.fail(fmt.Sprintf("No rows of “%s” are merged.", b.model.Title))
	}
	return nil
}

// mapMergeColumns decides which result field each chosen field of an incoming table goes to
func (p *mergePlan) mapMergeColumns(t *mergeTable, newFields map[string]*mergeField) map[string]*mergeField {
	out := map[string]*mergeField{}
	used := map[*mergeField]string{}
	for _, c := range t.chosen {
		target := p.mergeTargetOf(c, t, used, newFields)
		if target == nil {
			continue
		}
		if !mergeTypesFit(c.UIDT, target.uidt) {
			p.fail(fmt.Sprintf("“%s” of “%s” (%s) cannot go into “%s” (%s): the column types do not match.", c.Title, t.model.Title, c.UIDT, target.title, target.uidt))
			continue
		}
		if other := used[target]; other != "" {
			p.fail(fmt.Sprintf("“%s” and “%s” of “%s” both go to “%s”.", other, c.Title, t.model.Title, target.title))
			continue
		}
		used[target] = c.Title
		addMissingOptions(target, c)
		out[c.ID.String()] = target
	}
	return out
}

// mergeTargetOf is the result field a field goes to: the one asked for, else one of the same name, else a new one. It is
// nil when the field is skipped or when the field asked for does not exist.
func (p *mergePlan) mergeTargetOf(c dto.ColumnResponse, t *mergeTable, used map[*mergeField]string, newFields map[string]*mergeField) *mergeField {
	switch choice := t.in.ColumnMap[c.ID.String()]; choice {
	case dto.MergeMapSkip:
		return nil
	case dto.MergeMapNew:
		return p.newFieldFor(c, t, newFields)
	case "":
		if f := p.unusedFieldLike(c, used); f != nil {
			return f
		}
		return p.newFieldFor(c, t, newFields)
	default:
		target := p.fieldByKey(choice)
		if target == nil {
			p.fail(fmt.Sprintf("“%s” of “%s” goes to a column that does not exist.", c.Title, t.model.Title))
		}
		return target
	}
}

// unusedFieldLike finds an existing result field with the name of c and a type that fits, that no other field goes to yet
func (p *mergePlan) unusedFieldLike(c dto.ColumnResponse, used map[*mergeField]string) *mergeField {
	for _, f := range p.fields {
		if !f.isNew && strings.EqualFold(f.title, c.Title) && mergeTypesFit(c.UIDT, f.uidt) && used[f] == "" {
			return f
		}
	}
	return nil
}

// newFieldFor gives a field a new column in the result; fields of the same name and type from several tables share one
func (p *mergePlan) newFieldFor(c dto.ColumnResponse, t *mergeTable, newFields map[string]*mergeField) *mergeField {
	k := strings.ToLower(c.Title) + "|" + c.UIDT
	if f, ok := newFields[k]; ok {
		return f
	}
	f := newFieldOf(c, t.model.Title)
	f.key = "new:" + c.ID.String()
	f.isNew = true
	newFields[k] = p.addField(f)
	return newFields[k]
}

func (s tableManagementService) planColumnsMerge(ctx context.Context, schemaName string, p *mergePlan) error {
	if p.baseTbl == nil {
		return nil
	}
	b := p.baseTbl
	p.baseFields()
	if err := s.readMergeRows(schemaName, p, b, p.newTable); err != nil {
		return err
	}
	for _, t := range p.incoming {
		if err := s.readMergeRows(schemaName, p, t, true); err != nil {
			return err
		}
		s.planMatch(p, b, t)
	}
	p.rowCount = len(p.pairs)
	if p.newTable {
		p.addedRows = p.rowCount
		if p.rowCount == 0 && len(p.errors) == 0 {
			p.fail("No rows are left to merge.")
		}
	} else {
		p.existingRow = p.rowCount
	}
	return nil
}

// mergeKey is the text two values are compared by when rows are matched on a column; "" never matches
func mergeKey(v interface{}) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// planMatch puts the rows of the base table and of an incoming table together, by position or on a column, and keeps or
// leaves out the rows that have no partner (the join type)
func (s tableManagementService) planMatch(p *mergePlan, b, t *mergeTable) {
	m := p.req.Match
	var raw []mergePair
	if m != nil && m.Mode == dto.MergeMatchColumn {
		var ok bool
		if raw, ok = p.pairOnColumn(b, t, m); !ok {
			return
		}
	} else {
		raw = pairByPosition(b, t)
	}
	p.pairs = nil
	for _, pair := range raw {
		if p.keepsPair(pair) {
			p.pairs = append(p.pairs, pair)
		}
	}
	p.bringFields(t)
}

// pairByPosition pairs the first row of one table with the first row of the other, and so on
func pairByPosition(b, t *mergeTable) []mergePair {
	var raw []mergePair
	for i, id := range b.ids {
		pair := mergePair{baseID: id, hasBase: true}
		if i < len(t.rows) {
			pair.inc = t.rows[i]
		}
		raw = append(raw, pair)
	}
	for i := len(b.ids); i < len(t.rows); i++ {
		raw = append(raw, mergePair{inc: t.rows[i]})
	}
	return raw
}

// keepsPair applies the join type to a pair that lacks a row of the other table, or of this one
func (p *mergePlan) keepsPair(pair mergePair) bool {
	if !pair.hasBase {
		return p.req.Unmatched == dto.MergeUnmatchedAll
	}
	return pair.inc != nil || p.req.Unmatched != dto.MergeUnmatchedDrop
}

// pairOnColumn pairs the rows that have the same value in the two chosen columns. A base row whose value is found in
// several rows of the other table is repeated, once for each of them (a new table only: an existing table cannot get
// more rows). The rows of the other table that no base row found come last.
func (p *mergePlan) pairOnColumn(b, t *mergeTable, m *dto.MergeMatch) ([]mergePair, bool) {
	bc, tc, ok := p.matchColumns(b, t, m)
	if !ok {
		return nil, false
	}
	byKey := rowsByMergeKey(t.rows, tc.ColumnName)
	used := map[int]bool{}
	var raw []mergePair
	for i, id := range b.ids {
		k := mergeKey(b.rows[i][bc.ColumnName])
		// an empty value is never in byKey, so it has no hits
		hits := byKey[k]
		if len(hits) == 0 {
			raw = append(raw, mergePair{baseID: id, hasBase: true})
			continue
		}
		if len(hits) > 1 && !p.newTable {
			p.fail(fmt.Sprintf("“%s” has %d rows with the value “%s” in “%s”, so “%s” would need extra rows. Merge into a new table, or choose a column with different values.", t.model.Title, len(hits), k, tc.Title, b.model.Title))
			return nil, false
		}
		for _, h := range hits {
			used[h] = true
			raw = append(raw, mergePair{baseID: id, hasBase: true, inc: t.rows[h]})
		}
	}
	for i, r := range t.rows {
		if !used[i] {
			raw = append(raw, mergePair{inc: r})
		}
	}
	return raw, true
}

// matchColumns finds the two columns the rows are matched on and checks that they can be compared
func (p *mergePlan) matchColumns(b, t *mergeTable, m *dto.MergeMatch) (bc, tc *dto.ColumnResponse, ok bool) {
	if m.BaseColumnID == "" || m.ColumnID == "" {
		p.fail(fmt.Sprintf("Choose the columns that match the rows of “%s” with the rows of “%s”.", t.model.Title, b.model.Title))
		return nil, nil, false
	}
	bc, tc = b.userColumn(m.BaseColumnID), t.userColumn(m.ColumnID)
	if bc == nil || tc == nil {
		p.fail("A column chosen to match the rows does not exist.")
		return nil, nil, false
	}
	for _, c := range []*dto.ColumnResponse{bc, tc} {
		if what, bad := splitUnsupportedUIDT[c.UIDT]; bad {
			p.fail(fmt.Sprintf("“%s” is %s and cannot be used to match rows.", c.Title, what))
			return nil, nil, false
		}
	}
	if !mergeTypesFit(tc.UIDT, bc.UIDT) {
		p.fail(fmt.Sprintf("“%s” (%s) and “%s” (%s) cannot be matched: the column types are different.", bc.Title, bc.UIDT, tc.Title, tc.UIDT))
		return nil, nil, false
	}
	return bc, tc, true
}

// userColumn finds a field of the table that is not a system field, nil when there is none with that id
func (t *mergeTable) userColumn(id string) *dto.ColumnResponse {
	for i := range t.user {
		if t.user[i].ID.String() == id {
			return &t.user[i]
		}
	}
	return nil
}

// rowsByMergeKey holds, for each value of a column, the positions of the rows that have it; empty values are left out
func rowsByMergeKey(rows []map[string]interface{}, columnName string) map[string][]int {
	byKey := map[string][]int{}
	for i, r := range rows {
		if k := mergeKey(r[columnName]); k != "" {
			byKey[k] = append(byKey[k], i)
		}
	}
	return byKey
}

// bringFields adds the chosen columns of t as new fields of the result
func (p *mergePlan) bringFields(t *mergeTable) {
	fields := map[string]*mergeField{}
	for _, c := range t.chosen {
		f := newFieldOf(c, t.model.Title)
		f.key = "new:" + c.ID.String()
		f.isNew = true
		fields[c.ID.String()] = p.addField(f)
	}
	p.brought[t] = fields
	if len(fields) == 0 {
		p.fail(fmt.Sprintf("Choose at least one column of “%s” to bring.", t.model.Title))
	}
}

// planMergeDelete checks that what was merged can be deleted from the tables it came from
func (s tableManagementService) planMergeDelete(ctx context.Context, schemaName string, p *mergePlan) error {
	var names []string
	for _, t := range p.deletableTables() {
		names = append(names, "“"+t.model.Title+"”")
	}
	if len(names) == 0 {
		return nil
	}
	if p.req.Kind == dto.MergeKindRows {
		p.warn(fmt.Sprintf("All data merged from %s will be deleted from %s.", strings.Join(names, ", "), pluralTables(len(names))))
		return nil
	}
	for _, t := range p.deletableTables() {
		if err := s.planColumnsDelete(ctx, schemaName, p, t); err != nil {
			return err
		}
	}
	return nil
}

// planColumnsDelete checks that the columns brought from a table can be deleted from it
func (s tableManagementService) planColumnsDelete(ctx context.Context, schemaName string, p *mergePlan, t *mergeTable) error {
	gone, titles := p.columnsGoneFrom(t)
	if len(gone) >= len(t.user) {
		p.fail(fmt.Sprintf("At least one column must stay in “%s”.", t.model.Title))
	}
	keyCols, err := s.primaryKeyColumns(ctx, schemaName, t.model.Alias)
	if err != nil {
		return err
	}
	for _, c := range t.chosen {
		if gone[strings.ToLower(c.Title)] && slices.Contains(keyCols, c.ColumnName) {
			p.fail(fmt.Sprintf("“%s” is part of the primary key of “%s”. Remove it from the key first.", c.Title, t.model.Title))
		}
	}
	p.checkFormulasKept(t, gone)
	p.warn(fmt.Sprintf("All data of the columns (%s) will be deleted from “%s”.", strings.Join(titles, ", "), t.model.Title))
	return nil
}

// columnsGoneFrom are the columns that would be deleted from a table: their titles in lower case, and as they are written.
// The display column cannot be one of them.
func (p *mergePlan) columnsGoneFrom(t *mergeTable) (gone map[string]bool, titles []string) {
	gone = map[string]bool{}
	for _, c := range t.chosen {
		if _, ok := p.brought[t][c.ID.String()]; !ok {
			continue
		}
		gone[strings.ToLower(c.Title)] = true
		titles = append(titles, c.Title)
		if len(t.user) > 0 && c.ID == t.user[0].ID {
			p.fail(fmt.Sprintf("“%s” is the display column of “%s” and cannot be deleted from it. Do not bring it, or keep the data.", c.Title, t.model.Title))
		}
	}
	return gone, titles
}

// checkFormulasKept fails a merge that would leave a formula in a table without a field it uses
func (p *mergePlan) checkFormulasKept(t *mergeTable, gone map[string]bool) {
	for _, c := range t.user {
		if c.UIDT != uidtFormula || gone[strings.ToLower(c.Title)] {
			continue
		}
		for _, ref := range formulaRefs(c) {
			if gone[strings.ToLower(ref)] {
				p.fail(fmt.Sprintf("The formula “%s” in “%s” uses “%s”, which would be deleted from it. Keep the data, or do not bring “%s”.", c.Title, t.model.Title, ref, ref))
				break
			}
		}
	}
}

func pluralTables(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// deletableTables are the tables the merged data is deleted from: never the target (a new table has none)
func (p *mergePlan) deletableTables() []*mergeTable {
	var out []*mergeTable
	if p.req.Kind == dto.MergeKindColumns {
		return append(out, p.incoming...)
	}
	if p.newTable {
		out = append(out, p.baseTbl)
	}
	return append(out, p.incoming...)
}

func (p *mergePlan) preview() dto.MergePreviewResponse {
	title := p.title
	if !p.newTable && p.baseTbl != nil {
		title = p.baseTbl.model.Title
	}
	res := dto.MergePreviewResult{
		Title: title, Existing: !p.newTable, ColumnCount: len(p.fields), RowCount: p.rowCount, AddedRows: p.addedRows,
		Columns: []dto.MergePreviewColumn{}, SampleRows: []map[string]interface{}{}, SampleRowTables: []string{},
	}
	for _, f := range p.fields {
		res.Columns = append(res.Columns, dto.MergePreviewColumn{ID: f.key, Title: f.title, UIDT: f.uidt, FromTable: f.fromTable, New: f.isNew})
	}
	if p.baseTbl != nil && len(p.errors) == 0 {
		p.sample(&res)
	}
	return dto.MergePreviewResponse{Kind: p.req.Kind, Result: res, Errors: nonNil(p.errors), Warnings: nonNil(p.warnings)}
}

// sample puts the first rows of the result in the preview
func (p *mergePlan) sample(res *dto.MergePreviewResult) {
	add := func(row map[string]interface{}, from string) bool {
		if len(res.SampleRows) >= mergeSampleRows {
			return false
		}
		res.SampleRows = append(res.SampleRows, row)
		res.SampleRowTables = append(res.SampleRowTables, from)
		return true
	}
	if p.req.Kind == dto.MergeKindRows {
		p.sampleRowsMerge(add)
		return
	}
	idx := map[int64]int{}
	for i, id := range p.baseTbl.ids {
		idx[id] = i
	}
	for _, pair := range p.pairs {
		row := map[string]interface{}{}
		from := p.incoming[0].model.Title
		if pair.hasBase {
			from = p.baseTbl.model.Title
			p.sampleBaseValues(row, p.baseTbl.rows[idx[pair.baseID]])
		}
		if pair.inc != nil {
			p.sampleBroughtValues(row, pair.inc)
		}
		if !add(row, from) {
			return
		}
	}
}

// sampleBaseValues puts the values of a row of the base table in a preview row
func (p *mergePlan) sampleBaseValues(row, base map[string]interface{}) {
	for _, f := range p.fields {
		if !f.isNew {
			row[f.key] = base[p.baseColumnName(f.key)]
		}
	}
}

// sampleBroughtValues puts the brought values of a row of the other table in a preview row
func (p *mergePlan) sampleBroughtValues(row, inc map[string]interface{}) {
	for _, t := range p.incoming {
		for _, c := range t.chosen {
			if f, isBrought := p.brought[t][c.ID.String()]; isBrought {
				row[f.key] = inc[c.ColumnName]
			}
		}
	}
}

func (p *mergePlan) baseColumnName(key string) string {
	for _, c := range p.baseTbl.user {
		if c.ID.String() == key {
			return c.ColumnName
		}
	}
	return ""
}

func (s tableManagementService) countRows(schemaName, alias string) (int, error) {
	var n int
	if err := s.repo.DB.QueryRow("SELECT COUNT(*) FROM " + formatQualifiedTable(schemaName, alias)).Scan(&n); err != nil {
		return 0, app_errors.LogDatabaseError(err, "failed to count the rows of a table")
	}
	return n, nil
}

// prepareMergeTarget makes the new table, or adds the new fields to the existing one. It returns the target and a
// function that undoes it.
func (s tableManagementService) prepareMergeTarget(ctx context.Context, schemaName, userID string, p *mergePlan) (dto.TableResponse, func(), error) {
	open := s.openMergeTarget
	if p.newTable {
		open = s.createMergeTarget
	}
	mt, err := open(ctx, schemaName, userID, p)
	if err != nil {
		return dto.TableResponse{}, nil, err
	}
	if err := s.addMergeFields(ctx, schemaName, userID, p, mt); err != nil {
		mt.undo()
		return dto.TableResponse{}, nil, err
	}
	return mt.table, mt.undo, nil
}

// mergeTarget is the table a merge writes to
type mergeTarget struct {
	table dto.TableResponse
	// order is the place of the next new field
	order float64
	// added are the ids of the fields that were added
	added []string
	undo  func()
}

// createMergeTarget makes the new table, without the merged fields; undoing it deletes the table
func (s tableManagementService) createMergeTarget(ctx context.Context, schemaName, userID string, p *mergePlan) (*mergeTarget, error) {
	b := p.baseTbl
	o := 0.0
	if b.model.OrderIndex != nil {
		o = *b.model.OrderIndex + 0.5
	}
	// The rows were read since the name was checked, so the names in use are read again
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, b.model, p.req.NewTableTitle, newTableWordMerge)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return nil, &dto.MergeTablesError{Problems: []string{problem}}
	}
	table, err := s.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{
		BaseID: b.model.BaseID.String(), WorkspaceID: b.model.WorkspaceID.String(), Title: title,
		Description: descriptionOf(b.model), OrderIndex: o, CreatedBy: userID,
	}, schemaName)
	if err != nil {
		return nil, err
	}
	undo := func() {
		if err := s.DeleteTable(ctx, schemaName, table.Model.ID.String()); err != nil {
			logger.Get().Error().Err(err).Msg("Could not remove the new table of a failed merge")
		}
	}
	return &mergeTarget{table: table, order: 1, undo: undo}, nil
}

// openMergeTarget reads the existing table that is merged into; undoing it takes out the added rows and fields
func (s tableManagementService) openMergeTarget(ctx context.Context, schemaName, _ string, p *mergePlan) (*mergeTarget, error) {
	b := p.baseTbl
	table, err := s.GetTableByID(ctx, b.model.ID.String(), schemaName)
	if err != nil {
		return nil, err
	}
	mt := &mergeTarget{table: table, order: 1}
	var maxIDBefore int64
	_ = s.repo.DB.QueryRow("SELECT COALESCE(MAX(id), 0) FROM " + formatQualifiedTable(schemaName, b.model.Alias)).Scan(&maxIDBefore)
	for _, c := range b.user {
		if c.OrderIndex != nil && *c.OrderIndex >= mt.order {
			mt.order = *c.OrderIndex + 1
		}
	}
	mt.undo = func() { s.undoMergeInto(ctx, schemaName, p, mt.added, maxIDBefore) }
	return mt, nil
}

// undoMergeInto takes the rows after maxIDBefore (a rows merge) and the added fields out of an existing table
func (s tableManagementService) undoMergeInto(ctx context.Context, schemaName string, p *mergePlan, added []string, maxIDBefore int64) {
	if p.req.Kind == dto.MergeKindRows {
		q := fmt.Sprintf("DELETE FROM %s WHERE \"id\" > %d", formatQualifiedTable(schemaName, p.baseTbl.model.Alias), maxIDBefore)
		if _, err := s.repo.DB.Exec(q); err != nil {
			logger.Get().Error().Err(err).Msg("Could not remove the added rows of a failed merge")
		}
	}
	for _, id := range added {
		if err := s.DeleteColumn(ctx, schemaName, id); err != nil {
			logger.Get().Error().Err(err).Msg("Could not remove the added column of a failed merge")
		}
	}
}

// addMergeFields adds the new fields to the target, and the new select options to its existing fields
func (s tableManagementService) addMergeFields(ctx context.Context, schemaName, userID string, p *mergePlan, mt *mergeTarget) error {
	for _, f := range p.fields {
		if f.column != nil {
			if err := s.saveAddedOptions(ctx, schemaName, userID, f); err != nil {
				return err
			}
			continue
		}
		col, err := s.AddColumn(ctx, schemaName, dto.AddColumnRequest{
			ModelID: mt.table.Model.ID, BaseID: mt.table.Model.BaseID, Title: f.title, Description: f.desc, UIDT: f.uidt, Meta: f.meta,
			OrderIndex: helpers.Float64Ptr(mt.order), Virtual: helpers.BoolPtr(false), System: helpers.BoolPtr(false), CreatedBy: userID,
		})
		if err != nil {
			return fmt.Errorf("create the column %q: %w", f.title, err)
		}
		mt.order++
		f.columnName = col.ColumnName
		mt.added = append(mt.added, col.ID.String())
		mt.table.Columns = append(mt.table.Columns, col)
	}
	return nil
}

// saveAddedOptions saves the select options that were added to an existing field, if any
func (s tableManagementService) saveAddedOptions(ctx context.Context, schemaName, userID string, f *mergeField) error {
	if !f.optionsAdded {
		return nil
	}
	meta := f.meta
	if _, err := s.UpdateColumn(ctx, schemaName, f.column.ID.String(), dto.ColumnUpdate{Meta: &meta, UpdatedBy: userID}); err != nil {
		return fmt.Errorf("add the new options to %q: %w", f.title, err)
	}
	return nil
}

// created_by / last_modified_by are copied. The two times are set to "now" in the order the rows are copied: the table view
// orders rows by them, so copying the old times would put rows of an older table above the rows of a newer one, and the
// result would not look like the preview (this table first, then the other).
var mergeSystemColumns = []string{"created_by", "last_modified_by"}
var mergeTimeColumns = []string{"created_time", "last_modified_time"}

// systemPairs are the system fields that exist in a source and in the target
func systemPairs(src []dto.ColumnResponse, target dto.TableResponse) (from, to []string) {
	in := map[string]bool{}
	for _, c := range src {
		in[c.ColumnName] = true
	}
	out := map[string]bool{}
	for _, c := range target.Columns {
		out[c.ColumnName] = true
	}
	for _, n := range mergeSystemColumns {
		if in[n] && out[n] {
			from, to = append(from, quoteIdentifier(n)), append(to, quoteIdentifier(n))
		}
	}
	for _, n := range mergeTimeColumns {
		if out[n] {
			from, to = append(from, "clock_timestamp()"), append(to, quoteIdentifier(n))
		}
	}
	return from, to
}

// mergeInsertError turns a failed insert into a merge error: a value that would repeat in a unique column is explained
func mergeInsertError(err error, title string) error {
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return &dto.MergeTablesError{Problems: []string{fmt.Sprintf("Rows of “%s” cannot be added: a value would repeat in a column that must be unique (%s).", title, pgErr.Detail)}}
	}
	return app_errors.LogDatabaseError(err, "failed to copy rows into the merged table")
}

// insertRows copies rows of a table into the target, keeping the order of their ids
func (s tableManagementService) insertRows(schemaName string, t *mergeTable, target dto.TableResponse, from, to []string, ids []int64) error {
	src := formatQualifiedTable(schemaName, t.model.Alias)
	dst := formatQualifiedTable(schemaName, target.Model.Alias)
	for start := 0; start < len(ids); start += splitBatchSize {
		end := min(start+splitBatchSize, len(ids))
		q := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s WHERE \"id\" IN (%s) ORDER BY \"id\"",
			dst, strings.Join(to, ", "), strings.Join(from, ", "), src, joinIDs(ids[start:end]))
		if _, err := s.repo.DB.Exec(q); err != nil {
			return mergeInsertError(err, t.model.Title)
		}
	}
	return nil
}

func (s tableManagementService) copyMergedRows(_ context.Context, schemaName string, p *mergePlan, target dto.TableResponse) error {
	if p.newTable {
		b := p.baseTbl
		from, to := systemPairs(b.live, target)
		for _, c := range b.chosen {
			if f := p.fieldByKey(c.ID.String()); f != nil {
				from, to = append(from, quoteIdentifier(c.ColumnName)), append(to, quoteIdentifier(f.columnName))
			}
		}
		if err := s.insertRows(schemaName, b, target, from, to, b.ids); err != nil {
			return err
		}
	}
	for _, t := range p.incoming {
		from, to := systemPairs(t.live, target)
		for _, c := range t.chosen {
			if f, ok := p.rowsMap[t][c.ID.String()]; ok {
				from, to = append(from, quoteIdentifier(c.ColumnName)), append(to, quoteIdentifier(f.columnName))
			}
		}
		if err := s.insertRows(schemaName, t, target, from, to, t.ids); err != nil {
			return err
		}
	}
	return nil
}

func (s tableManagementService) copyMergedColumns(_ context.Context, schemaName string, p *mergePlan, target dto.TableResponse) error {
	if p.newTable {
		return s.insertMergedPairs(schemaName, p, target)
	}
	return s.fillBroughtColumns(schemaName, p, target)
}

// insertMergedPairs fills a new table, one INSERT per batch: every pair is a line of VALUES that is joined with its row of
// each table
func (s tableManagementService) insertMergedPairs(schemaName string, p *mergePlan, target dto.TableResponse) error {
	t := p.incoming[0]
	dst := formatQualifiedTable(schemaName, target.Model.Alias)
	src := formatQualifiedTable(schemaName, t.model.Alias)
	bsrc := formatQualifiedTable(schemaName, p.baseTbl.model.Alias)
	from, to := p.pairColumns(t, target)
	for start := 0; start < len(p.pairs); start += splitBatchSize {
		end := min(start+splitBatchSize, len(p.pairs))
		q := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM (VALUES %s) AS m(n, bid, iid) LEFT JOIN %s b ON b.\"id\" = m.bid LEFT JOIN %s i ON i.\"id\" = m.iid ORDER BY m.n",
			dst, strings.Join(to, ", "), strings.Join(from, ", "), strings.Join(pairLines(p.pairs[start:end]), ","), bsrc, src)
		if _, err := s.repo.DB.Exec(q); err != nil {
			return mergeInsertError(err, t.model.Title)
		}
	}
	return nil
}

// pairColumns are the values a pair gives to a new table ("b" is the base table, "i" the other one) and the columns they
// go to
func (p *mergePlan) pairColumns(t *mergeTable, target dto.TableResponse) (from, to []string) {
	b := p.baseTbl
	sysFrom, sysTo := systemPairs(b.live, target)
	for i, f := range sysFrom {
		if strings.HasPrefix(f, `"`) {
			f = "b." + f
		}
		from, to = append(from, f), append(to, sysTo[i])
	}
	for _, c := range b.chosen {
		if f := p.fieldByKey(c.ID.String()); f != nil {
			from, to = append(from, "b."+quoteIdentifier(c.ColumnName)), append(to, quoteIdentifier(f.columnName))
		}
	}
	for _, c := range t.chosen {
		if f, ok := p.brought[t][c.ID.String()]; ok {
			from, to = append(from, "i."+quoteIdentifier(c.ColumnName)), append(to, quoteIdentifier(f.columnName))
		}
	}
	return from, to
}

// pairLines writes pairs as lines of VALUES: the position, the id of the base row and the id of the other row
func pairLines(pairs []mergePair) []string {
	lines := make([]string, 0, len(pairs))
	for n, pair := range pairs {
		bid, iid := "NULL", "NULL"
		if pair.hasBase {
			bid = fmt.Sprint(pair.baseID)
		}
		if pair.inc != nil {
			if rid, ok := toInt64(pair.inc["id"]); ok {
				iid = fmt.Sprint(rid)
			}
		}
		lines = append(lines, fmt.Sprintf("(%d,%s::bigint,%s::bigint)", n, bid, iid))
	}
	return lines
}

// fillBroughtColumns merges into an existing table: its rows stay, the brought fields are filled from the partner row
func (s tableManagementService) fillBroughtColumns(schemaName string, p *mergePlan, target dto.TableResponse) error {
	t := p.incoming[0]
	dst := formatQualifiedTable(schemaName, target.Model.Alias)
	src := formatQualifiedTable(schemaName, t.model.Alias)
	var set []string
	for _, c := range t.chosen {
		if f, ok := p.brought[t][c.ID.String()]; ok {
			set = append(set, fmt.Sprintf("%s = i.%s", quoteIdentifier(f.columnName), quoteIdentifier(c.ColumnName)))
		}
	}
	pairs := fullPairLines(p.pairs)
	for start := 0; start < len(pairs); start += splitBatchSize {
		end := min(start+splitBatchSize, len(pairs))
		q := fmt.Sprintf("UPDATE %s t SET %s FROM %s i, (VALUES %s) AS m(bid, iid) WHERE t.\"id\" = m.bid AND i.\"id\" = m.iid",
			dst, strings.Join(set, ", "), src, strings.Join(pairs[start:end], ","))
		if _, err := s.repo.DB.Exec(q); err != nil {
			return app_errors.LogDatabaseError(err, "failed to fill the new columns of the merged table")
		}
	}
	return nil
}

// fullPairLines writes the pairs that have a row of both tables as lines of VALUES: the two ids
func fullPairLines(pairs []mergePair) []string {
	var lines []string
	for _, pair := range pairs {
		if !pair.hasBase || pair.inc == nil {
			continue
		}
		if rid, ok := toInt64(pair.inc["id"]); ok {
			lines = append(lines, fmt.Sprintf("(%d,%d)", pair.baseID, rid))
		}
	}
	return lines
}

// deleteMergedData deletes what was merged from the tables it came from
func (s tableManagementService) deleteMergedData(ctx context.Context, schemaName string, p *mergePlan) error {
	for _, t := range p.deletableTables() {
		if p.req.Kind == dto.MergeKindColumns {
			for _, c := range t.chosen {
				if _, ok := p.brought[t][c.ID.String()]; !ok {
					continue
				}
				if err := s.DeleteColumn(ctx, schemaName, c.ID.String()); err != nil {
					return fmt.Errorf("delete the column %q of %q: %w", c.Title, t.model.Title, err)
				}
			}
			continue
		}
		src := formatQualifiedTable(schemaName, t.model.Alias)
		for start := 0; start < len(t.ids); start += splitBatchSize {
			end := min(start+splitBatchSize, len(t.ids))
			if _, err := s.repo.DB.Exec(fmt.Sprintf("DELETE FROM %s WHERE \"id\" IN (%s)", src, joinIDs(t.ids[start:end]))); err != nil {
				return app_errors.LogDatabaseError(err, "failed to delete the merged rows")
			}
		}
	}
	return nil
}

// fairShares splits `total` places among sources of the given sizes, as evenly as the sizes allow, so that a sample
// shows rows of every table and not only the rows of the first one
func fairShares(sizes []int, total int) []int {
	out := make([]int, len(sizes))
	var active []int
	for i, n := range sizes {
		if n > 0 {
			active = append(active, i)
		}
	}
	left := total
	for len(active) > 0 && left > 0 {
		share := max(left/len(active), 1)
		var next []int
		for _, i := range active {
			take := min(share, sizes[i]-out[i], left)
			out[i] += take
			left -= take
			if out[i] < sizes[i] {
				next = append(next, i)
			}
		}
		active = next
	}
	return out
}

// sampleRowsMerge puts rows of every merged table in the preview: a rows merge shows its rows one table after the other,
// and the rows that are added would never be reached if the first table alone filled the sample
func (p *mergePlan) sampleRowsMerge(add func(map[string]interface{}, string) bool) {
	tables := append([]*mergeTable{p.baseTbl}, p.incoming...)
	sizes := make([]int, len(tables))
	for i, t := range tables {
		sizes[i] = len(t.rows)
	}
	for i, n := range fairShares(sizes, mergeSampleRows) {
		t := tables[i]
		for _, r := range t.rows[:n] {
			if !add(p.sampleRowOf(t, r), t.model.Title) {
				return
			}
		}
	}
}

// sampleRowOf is a row of a merged table as the preview of a rows merge shows it: its values by the key of the result field
func (p *mergePlan) sampleRowOf(t *mergeTable, r map[string]interface{}) map[string]interface{} {
	row := map[string]interface{}{}
	for _, c := range t.chosen {
		id := c.ID.String()
		if t == p.baseTbl {
			row[id] = r[c.ColumnName]
		} else if f, ok := p.rowsMap[t][id]; ok {
			row[f.key] = r[c.ColumnName]
		}
	}
	return row
}
