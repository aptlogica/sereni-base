// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
	"github.com/aptlogica/sereni-base/internal/utils/helpers"
)

const (
	splitBatchSize  = 1000
	splitSampleRows = 100
)

// splitPlan is everything a split needs, worked out before anything is written
type splitPlan struct {
	req   dto.SplitTableRequest
	model tenant.Model
	// title is the name of the new table: the one asked for, or a generated one
	title string
	// live holds the fields of the source that are not deleted, by order; user holds the ones that are not system fields
	live []dto.ColumnResponse
	user []dto.ColumnResponse
	// chosen are the fields that go to the new table (all user fields for a row split)
	chosen []dto.ColumnResponse
	// rows are the source rows (all of them for a column split, the matching ones for a row split)
	rows        []map[string]interface{}
	ids         []int64
	totalRows   int
	matchedRows int
	errors      []string
	warnings    []string
}

// splitUnsupportedUIDT are the field types that are never part of a split: they depend on other tables, so they stay in
// the table they are in (formulas too: they use other columns). A row split leaves them out of the new table; a column split cannot choose them.
var splitUnsupportedUIDT = map[string]string{
	uidtLinks:   "a link field",
	uidtLookup:  "a lookup field",
	uidtRollup:  "a rollup field",
	uidtFormula: "a formula field",
}

const (
	uidtFormula    = "formula"
	uidtAttachment = "attachment"
)

var formulaRefPattern = regexp.MustCompile(`\{([^{}]+)\}`)

// formulaRefs are the titles of the fields a formula uses, written {Title}
func formulaRefs(c dto.ColumnResponse) []string {
	text, _ := c.Meta["formula"].(string)
	var out []string
	for _, m := range formulaRefPattern.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// splitRowColumns are the fields a row split puts in the new table, and the titles of the ones it leaves out
func splitRowColumns(user []dto.ColumnResponse) (chosen []dto.ColumnResponse, left []string) {
	for _, c := range user {
		if _, bad := splitUnsupportedUIDT[c.UIDT]; bad {
			left = append(left, c.Title)
			continue
		}
		chosen = append(chosen, c)
	}
	return chosen, left
}

// checkFormulasLeftBehind fails a split that would leave a formula in the source without a field it uses
func (p *splitPlan) checkFormulasLeftBehind() {
	gone := map[string]bool{}
	for _, c := range p.chosen {
		gone[strings.ToLower(c.Title)] = true
	}
	for _, c := range p.user {
		if c.UIDT != uidtFormula || gone[strings.ToLower(c.Title)] {
			continue
		}
		for _, ref := range formulaRefs(c) {
			if gone[strings.ToLower(ref)] {
				p.fail(fmt.Sprintf("The formula “%s” in “%s” uses “%s”, which is being removed from it. Choose “%s” too, or keep “%s” in the table.", c.Title, p.model.Title, ref, c.Title, ref))
				break
			}
		}
	}
}

func (s tableManagementService) PreviewSplitTable(ctx context.Context, schemaName, modelID string, req dto.SplitTableRequest) (dto.SplitPreviewResponse, error) {
	if req.NameOnly {
		return s.previewSplitName(ctx, schemaName, modelID, req)
	}
	plan, err := s.planSplit(ctx, schemaName, modelID, req)
	if err != nil {
		return dto.SplitPreviewResponse{}, err
	}
	return plan.preview(), nil
}

func (s tableManagementService) SplitTable(ctx context.Context, schemaName, modelID, userID string, req dto.SplitTableRequest) (dto.SplitTableResponse, error) {
	plan, err := s.planSplit(ctx, schemaName, modelID, req)
	if err != nil {
		return dto.SplitTableResponse{}, err
	}
	if len(plan.errors) > 0 {
		return dto.SplitTableResponse{}, &dto.SplitTableError{Problems: plan.errors}
	}

	// 1. The new table, with its fields. The source is not touched yet.
	newTable, colMap, err := s.createSplitTable(ctx, schemaName, plan, userID)
	if err != nil {
		return dto.SplitTableResponse{}, err
	}
	rollback := func(cause error) (dto.SplitTableResponse, error) {
		if delErr := s.DeleteTable(ctx, schemaName, newTable.Model.ID.String()); delErr != nil {
			logger.Get().Error().Err(delErr).Str("table", newTable.Model.ID.String()).Msg("Could not remove the new table of a failed split")
		}
		return dto.SplitTableResponse{}, cause
	}

	// 2. The data, then a check that every row arrived
	copied, err := s.copySplitData(plan, schemaName, newTable.Model.Alias, colMap)
	if err != nil {
		return rollback(err)
	}
	if want := plan.expectedNewRows(); copied != want {
		return rollback(fmt.Errorf("split check failed: %d rows were planned but %d reached the new table", want, copied))
	}

	// 3. Only now is anything taken out of the source (when asked to)
	if !req.RemovesFromSource() {
		return dto.SplitTableResponse{Kind: req.Kind, Count: plan.splitCount(), NewTable: newTable, Warnings: plan.warnings}, nil
	}
	if err := s.removeSplitOff(ctx, schemaName, plan); err != nil {
		// The new table holds a full copy, so a half-done removal is reported, not rolled back
		logger.Get().Error().Err(err).Str("table", modelID).Msg("A split copied the data but could not remove it from the source")
		return dto.SplitTableResponse{}, fmt.Errorf("the new table %q was created, but removing the data from %q failed: %w", newTable.Model.Title, plan.model.Title, err)
	}

	return dto.SplitTableResponse{Kind: req.Kind, Count: plan.splitCount(), NewTable: newTable, Warnings: plan.warnings}, nil
}

// previewSplitName only works out or checks the name of the new table; no rows are read
func (s tableManagementService) previewSplitName(ctx context.Context, schemaName, modelID string, req dto.SplitTableRequest) (dto.SplitPreviewResponse, error) {
	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return dto.SplitPreviewResponse{}, app_errors.TableNotFound
	}
	p := &splitPlan{req: req, model: model}
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, model, req.NewTableTitle, newTableWordSplit)
	if err != nil {
		return dto.SplitPreviewResponse{}, err
	}
	p.title = title
	if problem != "" {
		p.fail(problem)
	}
	return p.preview(), nil
}

// planSplit checks the request against the source table and works out what would be split off
func (s tableManagementService) planSplit(ctx context.Context, schemaName, modelID string, req dto.SplitTableRequest) (*splitPlan, error) {
	model, err := s.modelService.GetModelByID(ctx, schemaName, modelID)
	if err != nil {
		return nil, app_errors.TableNotFound
	}
	columns, err := s.GetColumnsByModelID(ctx, schemaName, modelID)
	if err != nil {
		return nil, err
	}
	p := &splitPlan{req: req, model: model}
	for _, c := range columns {
		if c.Deleted != nil && *c.Deleted {
			continue
		}
		p.live = append(p.live, c)
		if c.System == nil || !*c.System {
			p.user = append(p.user, c)
		}
	}
	sortByOrder(p.live)
	sortByOrder(p.user)

	if model.MM {
		p.fail("a table that only links two other tables cannot be split")
	}
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, model, req.NewTableTitle, newTableWordSplit)
	if err != nil {
		return nil, err
	}
	p.title = title
	if problem != "" {
		p.fail(problem)
	}

	switch req.Kind {
	case dto.SplitKindRows:
		err = s.planRowSplit(ctx, schemaName, p)
	case dto.SplitKindColumns:
		err = s.planColumnSplit(ctx, schemaName, p)
	default:
		p.fail("choose to split by rows or by columns")
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (p *splitPlan) splitCount() int {
	if p.req.Kind == dto.SplitKindColumns {
		return len(p.chosen)
	}
	return len(p.ids)
}

func (p *splitPlan) fail(msg string) { p.errors = append(p.errors, msg) }
func (p *splitPlan) warn(msg string) { p.warnings = append(p.warnings, msg) }

func sortByOrder(cols []dto.ColumnResponse) {
	sort.SliceStable(cols, func(i, j int) bool {
		return orderOf(cols[i]) < orderOf(cols[j])
	})
}

// orderOf is the position of a field; a field without one (added through the API without an order) goes last
func orderOf(c dto.ColumnResponse) float64 {
	if c.OrderIndex == nil {
		return math.MaxFloat64
	}
	return *c.OrderIndex
}

// readSourceRows reads every row of the source table
func (s tableManagementService) readSourceRows(schemaName string, p *splitPlan) error {
	rows, err := s.repo.TableService.GetTableData(fmt.Sprintf(SchemaTableFormat, schemaName, p.model.Alias), dbModels.QueryParams{})
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to read the rows to split")
	}
	p.rows = rows
	p.totalRows = len(rows)
	return nil
}

func (s tableManagementService) planRowSplit(ctx context.Context, schemaName string, p *splitPlan) error {
	if err := s.readSourceRows(schemaName, p); err != nil {
		return err
	}
	chosen, left := splitRowColumns(p.user)
	p.chosen = chosen
	if len(left) > 0 {
		p.warn(fmt.Sprintf("Link, lookup and formula columns (%s) stay in “%s” and are not added to the new table.", strings.Join(left, ", "), p.model.Title))
	}
	if p.req.Filter == nil || len(p.req.Filter.Conditions) == 0 {
		p.fail("Add at least one filter to choose the rows.")
		return nil
	}
	errorsBefore := len(p.errors)
	p.failUnsupportedFilterColumns()
	// Only a problem with the filter itself stops the matching; an unrelated one (the new table's name) must not,
	// or the preview would show no rows
	if len(p.errors) > errorsBefore {
		return nil
	}
	if problems := transfer.ValidateRowFilter(p.model.Title, p.live, *p.req.Filter); len(problems) > 0 {
		p.errors = append(p.errors, problems...)
		return nil
	}
	matched := transfer.FilterRecordsByConditions(p.rows, p.live, *p.req.Filter)
	p.rows = matched
	p.matchedRows = len(matched)
	for _, r := range matched {
		id, ok := toInt64(r["id"])
		if !ok {
			return fmt.Errorf("a row has no id")
		}
		p.ids = append(p.ids, id)
	}
	if p.matchedRows == 0 {
		p.fail("No rows match this filter.")
	}
	return nil
}

// failUnsupportedFilterColumns fails every filter condition that uses a link, lookup, rollup or formula column
func (p *splitPlan) failUnsupportedFilterColumns() {
	for _, cond := range p.req.Filter.Conditions {
		for _, c := range p.live {
			if _, bad := splitUnsupportedUIDT[c.UIDT]; bad && c.ID.String() == cond.Column {
				p.fail(fmt.Sprintf("“%s” is a link, lookup or formula column and cannot be used to choose rows.", c.Title))
			}
		}
	}
}

// pickChosenColumns checks the columns of a column split request and puts the valid ones in p.chosen
func (p *splitPlan) pickChosenColumns(remove bool) {
	byID := map[string]dto.ColumnResponse{}
	for _, c := range p.user {
		byID[c.ID.String()] = c
	}
	// The first field of the table is its title field; it stays, so the table is never left without one
	var titleID string
	if len(p.user) > 0 {
		titleID = p.user[0].ID.String()
	}
	seen := map[string]bool{}
	for _, id := range p.req.ColumnIDs {
		c, ok := byID[id]
		switch {
		case !ok:
			p.fail("A chosen column does not exist in this table.")
		case seen[id]:
		case remove && id == titleID:
			p.fail(fmt.Sprintf("“%s” is the display column of this table and cannot be split off.", c.Title))
		default:
			if what, bad := splitUnsupportedUIDT[c.UIDT]; bad {
				p.fail(fmt.Sprintf("“%s” is %s and cannot be split off.", c.Title, what))
			}
			p.chosen = append(p.chosen, c)
		}
		seen[id] = true
	}
}

// collectRowIDs puts the id of every row that has one in p.ids
func (p *splitPlan) collectRowIDs() {
	for _, r := range p.rows {
		if id, ok := toInt64(r["id"]); ok {
			p.ids = append(p.ids, id)
		}
	}
}

func (s tableManagementService) planColumnSplit(ctx context.Context, schemaName string, p *splitPlan) error {
	if len(p.req.ColumnIDs) == 0 {
		p.fail("Choose at least one column.")
	}
	remove := p.req.RemovesFromSource()
	p.pickChosenColumns(remove)
	sortByOrder(p.chosen)
	if remove && len(p.chosen) > 0 && len(p.chosen) >= len(p.user) {
		p.fail("At least one column must stay in this table.")
	}

	if remove {
		if err := s.checkKeysOfChosen(ctx, schemaName, p); err != nil {
			return err
		}
	}

	if err := s.readSourceRows(schemaName, p); err != nil {
		return err
	}
	p.collectRowIDs()
	p.matchedRows = p.totalRows

	if remove && len(p.chosen) > 0 {
		p.checkFormulasLeftBehind()
		if !p.req.WithData() {
			names := make([]string, 0, len(p.chosen))
			for _, c := range p.chosen {
				names = append(names, c.Title)
			}
			p.warn(fmt.Sprintf("All data of the columns (%s) will be lost: the values are deleted from “%s” and are not added to the new table.", strings.Join(names, ", "), p.model.Title))
		}
	}
	return nil
}

// checkKeysOfChosen stops a split that would take a field out of the primary key, and warns about unique keys that use
// a field that goes: Postgres drops those with the field
func (s tableManagementService) checkKeysOfChosen(ctx context.Context, schemaName string, p *splitPlan) error {
	if len(p.chosen) == 0 {
		return nil
	}
	keyCols, err := s.primaryKeyColumns(ctx, schemaName, p.model.Alias)
	if err != nil {
		return err
	}
	chosenIDs := map[string]bool{}
	for _, c := range p.chosen {
		chosenIDs[c.ID.String()] = true
		if slices.Contains(keyCols, c.ColumnName) {
			p.fail(fmt.Sprintf("“%s” is part of the primary key of this table. Remove it from the key first.", c.Title))
		}
	}
	constraints, err := s.tableConstraints(schemaName, dbModels.QueryFilter{Column: "model_id", Operator: "eq", Value: p.model.ID.String()})
	if err != nil {
		return err
	}
	for _, k := range constraints {
		for _, id := range k.ColumnIDs {
			if chosenIDs[id] {
				break
			}
		}
	}
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (p *splitPlan) expectedNewRows() int {
	if p.req.Kind == dto.SplitKindColumns && !p.req.WithData() {
		return 0
	}
	return len(p.ids)
}

func (p *splitPlan) preview() dto.SplitPreviewResponse {
	out := dto.SplitPreviewResponse{
		Kind: p.req.Kind, TotalRows: p.totalRows, MatchedRows: p.matchedRows,
		Errors: nonNil(p.errors), Warnings: nonNil(p.warnings),
	}
	t := dto.SplitPreviewTable{Title: p.title, ColumnCount: len(p.chosen), RowCount: p.expectedNewRows(), Columns: []dto.SplitPreviewColumn{}, SampleRows: []map[string]interface{}{}}
	for _, c := range p.chosen {
		t.Columns = append(t.Columns, dto.SplitPreviewColumn{ID: c.ID.String(), Title: c.Title, UIDT: c.UIDT})
	}
	if t.RowCount > 0 {
		for i, r := range p.rows {
			if i == splitSampleRows {
				break
			}
			row := map[string]interface{}{}
			for _, c := range p.chosen {
				row[c.ID.String()] = r[c.ColumnName]
			}
			t.SampleRows = append(t.SampleRows, row)
		}
	}
	out.NewTable = t
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// createSplitTable makes the new table and its fields. It returns the new table and, by source column name, the
// column name of each field in the new table.
func (s tableManagementService) createSplitTable(ctx context.Context, schemaName string, p *splitPlan, userID string) (dto.TableResponse, map[string]string, error) {
	order := 0.0
	if p.model.OrderIndex != nil {
		order = *p.model.OrderIndex + 0.5
	}
	// The rows were read since the name was checked, so the names in use are read again
	title, problem, err := s.resolveNewTableTitle(ctx, schemaName, p.model, p.req.NewTableTitle, newTableWordSplit)
	if err != nil {
		return dto.TableResponse{}, nil, err
	}
	if problem != "" {
		return dto.TableResponse{}, nil, &dto.SplitTableError{Problems: []string{problem}}
	}
	newTable, err := s.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{
		BaseID:      p.model.BaseID.String(),
		WorkspaceID: p.model.WorkspaceID.String(),
		Title:       title,
		Description: descriptionOf(p.model),
		OrderIndex:  order,
		CreatedBy:   userID,
	}, schemaName)
	if err != nil {
		return dto.TableResponse{}, nil, err
	}
	fail := func(err error) (dto.TableResponse, map[string]string, error) {
		if delErr := s.DeleteTable(ctx, schemaName, newTable.Model.ID.String()); delErr != nil {
			logger.Get().Error().Err(delErr).Msg("Could not remove the new table of a failed split")
		}
		return dto.TableResponse{}, nil, err
	}

	colMap := map[string]string{}
	// The system fields are made with every table; their names are the same in both
	for _, c := range newTable.Columns {
		colMap[c.ColumnName] = c.ColumnName
	}
	for i, c := range p.chosen {
		meta := map[string]interface{}{}
		maps.Copy(meta, c.Meta)
		added, err := s.AddColumn(ctx, schemaName, dto.AddColumnRequest{
			ModelID:     newTable.Model.ID,
			BaseID:      newTable.Model.BaseID,
			Title:       c.Title,
			Description: c.Description,
			UIDT:        c.UIDT,
			Meta:        meta,
			OrderIndex:  helpers.Float64Ptr(float64(i + 1)),
			Virtual:     helpers.BoolPtr(false),
			System:      helpers.BoolPtr(false),
			CreatedBy:   userID,
		})
		if err != nil {
			return fail(fmt.Errorf("create the column %q in the new table: %w", c.Title, err))
		}
		colMap[c.ColumnName] = added.ColumnName
		newTable.Columns = append(newTable.Columns, added)
	}
	return newTable, colMap, nil
}

// copySplitData fills the new table with the rows and returns how many rows it has. Rows keep their ids, so a row
// of the new table can be matched with the row it came from.
func (s tableManagementService) copySplitData(p *splitPlan, schemaName, newAlias string, colMap map[string]string) (int, error) {
	if p.req.Kind == dto.SplitKindColumns && !p.req.WithData() {
		return 0, nil
	}
	srcNames := []string{"id", "created_time", "last_modified_time", "created_by", "last_modified_by"}
	var from, to []string
	inSource := map[string]bool{}
	for _, c := range p.live {
		inSource[c.ColumnName] = true
	}
	for _, n := range srcNames {
		// An older table may not have every system field
		if dst, ok := colMap[n]; ok && inSource[n] {
			from, to = append(from, quoteIdentifier(n)), append(to, quoteIdentifier(dst))
		}
	}
	for _, c := range p.chosen {
		from, to = append(from, quoteIdentifier(c.ColumnName)), append(to, quoteIdentifier(colMap[c.ColumnName]))
	}
	src := formatQualifiedTable(schemaName, p.model.Alias)
	dst := formatQualifiedTable(schemaName, newAlias)

	for start := 0; start < len(p.ids); start += splitBatchSize {
		end := min(start+splitBatchSize, len(p.ids))
		q := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s WHERE \"id\" IN (%s)",
			dst, strings.Join(to, ", "), strings.Join(from, ", "), src, joinIDs(p.ids[start:end]))
		if _, err := s.repo.DB.Exec(q); err != nil {
			return 0, app_errors.LogDatabaseError(err, "failed to copy rows to the new table")
		}
	}
	// Rows that came with their own id do not move the id counter
	seq := fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', 'id'), (SELECT COALESCE(MAX(id), 1) FROM %s))", strings.ReplaceAll(dst, "'", "''"), dst)
	if _, err := s.repo.DB.Exec(seq); err != nil {
		return 0, app_errors.LogDatabaseError(err, "failed to move the id counter of the new table")
	}
	var n int
	if err := s.repo.DB.QueryRow("SELECT COUNT(*) FROM " + dst).Scan(&n); err != nil {
		return 0, app_errors.LogDatabaseError(err, "failed to count the rows of the new table")
	}
	return n, nil
}

// removeSplitOff takes what was split off out of the source table
func (s tableManagementService) removeSplitOff(ctx context.Context, schemaName string, p *splitPlan) error {
	if p.req.Kind == dto.SplitKindColumns {
		for _, c := range p.chosen {
			if err := s.DeleteColumn(ctx, schemaName, c.ID.String()); err != nil {
				return fmt.Errorf("remove the column %q: %w", c.Title, err)
			}
		}
		return nil
	}
	src := formatQualifiedTable(schemaName, p.model.Alias)
	for start := 0; start < len(p.ids); start += splitBatchSize {
		end := min(start+splitBatchSize, len(p.ids))
		q := fmt.Sprintf("DELETE FROM %s WHERE \"id\" IN (%s)", src, joinIDs(p.ids[start:end]))
		if _, err := s.repo.DB.Exec(q); err != nil {
			return app_errors.LogDatabaseError(err, "failed to remove the rows from the source table")
		}
	}
	return nil
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func toInt64(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case float64:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	case []byte:
		i, err := strconv.ParseInt(string(n), 10, 64)
		return i, err == nil
	}
	return 0, false
}

func descriptionOf(m tenant.Model) string {
	if m.Description == nil {
		return ""
	}
	return *m.Description
}
