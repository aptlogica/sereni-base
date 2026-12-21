// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/google/uuid"
)

// rowRef is where an imported row ended up.
type rowRef struct {
	table string // table key
	id    int
}

// importRun holds the state of one import: what was created so far and the map from file keys to new ids.
type importRun struct {
	s           *baseTransferService
	schema      string
	workspaceID string
	userID      string
	plan        *importPlan
	includeData bool
	// systemColumns restores the source columns (id, created / modified time and user) from the file
	systemColumns bool
	// titleGiven is true when the request names the new base; a name that is already used is then refused instead of
	// being changed to "name (2)"
	titleGiven bool

	baseID uuid.UUID
	// "@key" -> new id, for tables, fields and relations
	ids map[string]string
	// table key -> created table
	tables map[string]dto.TableResponse
	// field key -> created column
	columns map[string]dto.ColumnResponse
	// table key -> the default grid view the new table came with, until a file view has used it
	defaultView map[string]*dto.ViewResponse

	// attachments is the zip's files (nil for a plain JSON file); index is the file's list of them by ref
	attachments *dto.Attachments
	index       map[string]dto.BaseExportAttachment
	// assetIDs are the files uploaded so far, so a failed import can delete them
	assetIDs []string
	// coverAdded is true once the cover image was set, so a failed import can remove it
	coverAdded bool
	// includeAutomations creates the trigger functions and triggers; automationIDs are those created so far, so a failed
	// import can drop them again, and functionNames are the names the functions of the file got in the new base
	includeAutomations bool
	automationIDs      []string
	// autoUUIDs are the auto uuid fields created as manual ones while the rows are inserted (see createPlainFields)
	autoUUIDs     []pendingAutoUUID
	functionNames map[string]string

	// skipFailed leaves out the rows the database refuses instead of failing the import; skipped are those left out,
	// and source says where each row came from, for the error log
	skipFailed bool
	skipped    []skippedRow
	// skippedAt is the number (from 1) in skipped of each row that was left out, by _rid
	skippedAt map[string]int
	// entries are the errors of the log: what was not created, and why (tables, fields, views, keys, constraints, triggers ...)
	entries []logEntry
	// skippedTables and skippedFields are the tables and fields (by key) that could not be created, so whatever depends on
	// them is left out with a pointer to the entry that says why
	skippedTables map[string]skippedPart
	skippedFields map[string]skippedPart
	// current is the row being prepared, for the sentences about its files
	current struct {
		table dto.BaseExportTable
		pos   int
	}
	warnedAssets bool
	// droppedValues counts, by field key, the values of rows that were not imported because their field was not created
	droppedValues map[string]int
	// positions is, by table key and then _rid, the place of a row in the rows of its table (counted from 1), found when
	// the first row of the table is refused
	positions map[string]map[string]int
	// rejectedCount is the number of rows the reader left out, which come first in the numbering of the row errors
	rejectedCount int
	// timedOut is true when the time ran out: what was built is kept and the log says what was not reached
	timedOut bool
	// viewsCreated and constraintsCreated count what was really created, for the figures of the result
	viewsCreated, constraintsCreated int
	// cardOrders are the kanban views whose card order is written after the rows are imported
	cardOrders []pendingCardOrder
	source     *dto.ImportSource
	// format and fileName are only written in the header of the error log
	format, fileName string

	createdModels []string
	rows          map[string]rowRef
	result        dto.ImportBaseResult
	// progressFrom and progressTo are the percentages the running step spans
	progressFrom, progressTo int
}

// ImportBase validates the file and creates it as a new base in the workspace. On any failure everything
// created so far is removed again.
func (s *baseTransferService) ImportBase(ctx context.Context, schemaName, workspaceID, userID string, file *dto.BaseExportFile, opts dto.ImportBaseOptions) (dto.ImportBaseResult, error) {
	// what the review of the import chose is applied first, so the file that is checked and imported is the chosen one
	file, left, err := ApplySelection(file, opts.Selection)
	if err != nil {
		return dto.ImportBaseResult{}, &dto.ImportValidationError{Problems: []string{err.Error()}}
	}
	plan, problems := buildPlan(file)
	if len(problems) > 0 {
		return dto.ImportBaseResult{}, &dto.ImportValidationError{Problems: problems}
	}
	// without IncludeAttachments the files of the zip are never read
	if !opts.IncludeAttachments {
		opts.Attachments = nil
	}

	if problems := checkAttachmentFiles(file, opts); len(problems) > 0 {
		return dto.ImportBaseResult{}, &dto.ImportValidationError{Problems: problems}
	}

	run := s.newImportRun(schemaName, workspaceID, userID, plan, file, opts)
	run.result = dto.ImportBaseResult{
		Format: firstNonEmpty(opts.Format, "sbase"),
		Title:  firstNonEmpty(opts.Title, file.Base.Title),
		Tables: len(file.Schema.Tables),
		Views:  len(plan.views),
	}
	run.countSchema(file)
	run.describeData(file, opts)
	run.logLeftOut(file, left)
	if functions, triggers := countAutomations(file); functions+triggers > 0 && !opts.IncludeAutomations {
		run.leaveOutAutomations(file)
	}

	if err := run.execute(ctx); err != nil {
		run.rollback(ctx)
		// what was recorded before the failure goes in the log of the failed import
		return dto.ImportBaseResult{}, &importAborted{err: err, entries: run.entriesText()}
	}
	run.finishReport()
	return run.result, nil
}

// logLeftOut reports what was left out: an entry of the error log with its reason; the other notes stay warnings
func (r *importRun) logLeftOut(file *dto.BaseExportFile, left []string) {
	logged := map[string]bool{}
	for _, it := range file.NotImported {
		logged[it.Note()] = true
		r.leftOut(it.Kind, it.Table, it.Name, it.Reason)
	}
	for _, note := range left {
		if !logged[note] {
			r.warn("%s", note)
		}
	}
}

// leaveOutAutomations logs the triggers and functions that are not created because automations are not imported
func (r *importRun) leaveOutAutomations(file *dto.BaseExportFile) {
	const why = "triggers and functions run SQL, so they are only created when \"Import triggers and functions\" is on (include_automations=true) and the user has the automations permission"
	for _, t := range file.Schema.Tables {
		for _, f := range t.Functions {
			r.leftOut(kindFunction, t.Title, f.Title, why)
		}
		for _, tr := range t.Triggers {
			r.leftOut(kindTrigger, t.Title, tr.Title, why)
		}
	}
}

// newImportRun sets up the state of an import of a file that passed validation
func (s *baseTransferService) newImportRun(schemaName, workspaceID, userID string, plan *importPlan, file *dto.BaseExportFile, opts dto.ImportBaseOptions) *importRun {
	run := &importRun{
		s: s, schema: schemaName, workspaceID: workspaceID, userID: userID,
		plan:          plan,
		includeData:   opts.IncludeData && file.Data != nil,
		systemColumns: opts.IncludeSystemColumns && opts.IncludeData && file.Data != nil,
		titleGiven:    strings.TrimSpace(opts.Title) != "",
		// a row the database refuses is always left out and logged; it never fails the import
		skipFailed:  true,
		source:      opts.Source,
		format:      opts.Format,
		fileName:    opts.FileName,
		ids:         map[string]string{},
		tables:      map[string]dto.TableResponse{},
		columns:     map[string]dto.ColumnResponse{},
		defaultView: map[string]*dto.ViewResponse{},
		rows:        map[string]rowRef{},
		attachments: opts.Attachments,
		index:       map[string]dto.BaseExportAttachment{},

		includeAutomations: opts.IncludeAutomations,
		functionNames:      map[string]string{},

		skippedTables: map[string]skippedPart{},
		skippedFields: map[string]skippedPart{},
		droppedValues: map[string]int{},
		positions:     map[string]map[string]int{},
	}
	if opts.Source != nil {
		run.rejectedCount = len(opts.Source.Rejected)
	}
	if file.Data != nil {
		for _, a := range file.Data.Attachments {
			run.index[a.Ref] = a
		}
	}
	return run
}

// countSchema counts the constraints and the fields (not the system ones) of the file for the report
func (r *importRun) countSchema(file *dto.BaseExportFile) {
	for _, t := range file.Schema.Tables {
		r.result.Constraints += len(t.Constraints)
		for _, f := range t.Fields {
			if !f.System {
				r.result.Fields++
			}
		}
	}
}

// describeData counts the rows and files of the file for the report, and warns about what is not imported
func (r *importRun) describeData(file *dto.BaseExportFile, opts dto.ImportBaseOptions) {
	if !r.includeData {
		if file.Data != nil {
			r.result.Warnings = append(r.result.Warnings, "rows in the file were not imported")
		}
		return
	}
	for _, t := range file.Data.Tables {
		r.result.Rows += len(t.Rows)
	}
	r.result.Files = len(r.index)
	if len(r.index) > 0 && !opts.IncludeAttachments {
		r.result.Files = 0
		r.warn("attachments were not imported as requested; attachment cells are left empty")
	} else if len(r.index) > 0 && r.attachments == nil {
		r.result.Files = 0
		r.warn("attachment files were not imported: upload the .sbase.zip to import them; attachment cells are left empty")
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (r *importRun) execute(ctx context.Context) error {
	// weight is the share of the whole import a step is expected to take, for the progress percentage. The structure steps
	// are quick and the rows are the long part, so the rows weigh most: the bar then climbs through them instead of jumping
	type step struct {
		run    func(context.Context) error
		weight int
		// what the step does, for the error log when it fails ("creating the tables")
		what string
	}
	steps := []step{
		{r.createBase, 1, "creating the base"},
		{r.importCover, 1, "importing the cover image"},
		{r.createTables, 3, "creating the tables"},
		{r.createPlainFields, 4, "creating the fields"},
		// The key is set before any link exists: the app does not allow a key change once links store its values
		{r.setPrimaryKeys, 1, "setting the primary keys"},
		{r.createLinkFields, 3, "creating the link fields"},
		{r.createLookupFields, 2, "creating the lookup fields"},
		{r.createViews, 2, "creating the views"},
	}
	if r.includeData {
		// The auto uuid fields were created as manual fields so the rows could keep their values; now they become auto
		steps = append(steps, step{r.createRows, 70, "importing the rows"}, step{r.makeUUIDsAuto, 1, "restoring the auto uuid fields"}, step{r.linkRows, 8, "linking the rows"}, step{r.restoreCardOrder, 1, "restoring the order of the kanban cards"})
		if r.systemColumns {
			// last, because linking rows changes their modified time and user
			steps = append(steps, step{r.restoreSystemColumns, 4, "restoring the system columns"})
		}
	}
	// Constraints come last, so the rows being inserted are never held up by a rule
	steps = append(steps, step{r.createConstraints, 2, "creating the constraints"}, step{r.createAutomations, 2, "creating the triggers and functions"})
	total := 0
	for _, st := range steps {
		total += st.weight
	}
	done := 0
	for i, st := range steps {
		r.progressFrom, r.progressTo = done*99/total, (done+st.weight)*99/total
		started := ctx.Err() == nil
		var err error
		if started {
			err = st.run(ctx)
		} else {
			err = ctx.Err()
		}
		if err != nil {
			if r.keepsBaseOnTimeout(ctx) {
				// the time ran out: what was built stays, and the log says which steps did not finish or did not run
				r.stopOnTimeout(steps[i].what, started, func(yield func(string)) {
					for _, later := range steps[i+1:] {
						yield(later.what)
					}
				})
				return nil
			}
			return &importStepError{step: st.what, err: err}
		}
		done += st.weight
		reportProgress(ctx, done*99/total)
	}
	return nil
}

// keepsBaseOnTimeout says whether the import stopped because its time ran out after the base and a table were made: then
// the base is kept as it is (any other stop, such as a cancel, removes what was created)
func (r *importRun) keepsBaseOnTimeout(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.DeadlineExceeded) && r.baseID != uuid.Nil && len(r.tables) > 0
}

// stopOnTimeout records the step that was running when the time ran out and the steps that were not reached
func (r *importRun) stopOnTimeout(running string, started bool, later func(yield func(string))) {
	r.timedOut = true
	if started {
		r.record(kindStep, fmt.Sprintf("The step %q did not finish because the import timed out.", running), "")
	} else {
		r.record(kindStep, fmt.Sprintf("The step %q did not run because the import timed out.", running), "")
	}
	later(func(what string) {
		r.record(kindStep, fmt.Sprintf("The step %q did not run because the import timed out.", what), "")
	})
}

// rollback removes what the failed import created. It runs on a context that ignores cancellation, so a
// dropped connection still cleans up.
func (r *importRun) rollback(ctx context.Context) {
	if r.baseID == uuid.Nil && len(r.assetIDs) == 0 && len(r.automationIDs) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	r.rollbackAutomations(ctx)
	r.rollbackAssets(ctx)
	r.rollbackTables(ctx)
	if r.baseID == uuid.Nil {
		return
	}
	r.rollbackBase(ctx)
}

// rollbackAutomations drops triggers and functions first, newest first: a function cannot be dropped while a trigger
// still uses it
func (r *importRun) rollbackAutomations(ctx context.Context) {
	lg := logger.Get()
	for i := len(r.automationIDs) - 1; i >= 0; i-- {
		if err := r.s.automations.Delete(ctx, r.schema, r.automationIDs[i]); err != nil {
			lg.Error().Err(err).Str("automation_id", r.automationIDs[i]).Msg("base import rollback: failed to delete trigger or function")
		}
	}
}

func (r *importRun) rollbackAssets(ctx context.Context) {
	lg := logger.Get()
	for _, id := range r.assetIDs {
		if err := r.s.assets.DeleteAsset(ctx, id, r.schema); err != nil {
			lg.Error().Err(err).Str("asset_id", id).Msg("base import rollback: failed to delete attachment")
		}
	}
}

func (r *importRun) rollbackTables(ctx context.Context) {
	lg := logger.Get()
	for i := len(r.createdModels) - 1; i >= 0; i-- {
		if err := r.s.tableService.DeleteTable(ctx, r.schema, r.createdModels[i]); err != nil {
			lg.Error().Err(err).Str("model_id", r.createdModels[i]).Msg("base import rollback: failed to delete table")
		}
	}
}

func (r *importRun) rollbackBase(ctx context.Context) {
	lg := logger.Get()
	if r.coverAdded {
		if _, err := r.s.baseService.RemoveBaseImage(ctx, r.schema, r.baseID.String(), r.userID); err != nil {
			lg.Error().Err(err).Str("base_id", r.baseID.String()).Msg("base import rollback: failed to remove cover image")
		}
	}
	if err := r.s.baseService.DeleteBase(ctx, r.schema, r.baseID.String()); err != nil {
		lg.Error().Err(err).Str("base_id", r.baseID.String()).Msg("base import rollback: failed to delete base")
	}
}

func (r *importRun) warn(format string, args ...interface{}) {
	r.result.Warnings = append(r.result.Warnings, fmt.Sprintf(format, args...))
}

// BaseTitleTaken says whether the workspace already has a base with the title (case does not matter). The handler asks it
// before an import starts, so a name that is already used is refused at once and no job is made for it.
func (s *baseTransferService) BaseTitleTaken(ctx context.Context, schemaName, workspaceID, title string) (bool, error) {
	bases, err := s.baseService.GetBasesByWorkspace(ctx, schemaName, workspaceID)
	if err != nil {
		return false, err
	}
	for _, b := range bases {
		if strings.EqualFold(strings.TrimSpace(b.Title), strings.TrimSpace(title)) {
			return true, nil
		}
	}
	return false, nil
}

// uniqueBaseTitle returns title, or "title (2)", "title (3)"... when the workspace already has a base with it.
func (r *importRun) uniqueBaseTitle(ctx context.Context, title string) (string, error) {
	bases, err := r.s.baseService.GetBasesByWorkspace(ctx, r.schema, r.workspaceID)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, b := range bases {
		taken[strings.ToLower(b.Title)] = true
	}
	title = truncateRunes(strings.TrimSpace(title), maxBaseNameLength)
	candidate := title
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		candidate = strings.TrimSpace(truncateRunes(title, maxBaseNameLength-utf8.RuneCountInString(suffix))) + suffix
	}
	return candidate, nil
}

// maxBaseNameLength is the longest name a base can have in the app
const maxBaseNameLength = 50

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (r *importRun) createBase(ctx context.Context) error {
	title, err := r.uniqueBaseTitle(ctx, r.result.Title)
	if err != nil {
		return err
	}
	// a name the user typed must be free; the name stored in the file is made free with "(2)"
	if r.titleGiven && !strings.EqualFold(title, r.result.Title) {
		return app_errors.BaseNameExists
	}
	description := r.plan.file.Base.Description
	base, err := r.s.baseService.CreateBaseWithoutTable(ctx, dto.CreateBaseRequest{
		Title:       title,
		Description: &description,
		WorkspaceID: r.workspaceID,
		Meta:        r.plan.file.Base.Meta,
		CreatedBy:   r.userID,
	}, r.schema, r.userID)
	if err != nil {
		return err
	}
	r.baseID = base.ID
	r.result.BaseID = base.ID.String()
	r.result.Title = title
	return nil
}

// importCover sets the cover image from the zip. A cover that cannot be set is only a warning: it is decoration,
// and the app limits its size (800x400) and type.
func (r *importRun) importCover(ctx context.Context) error {
	cover := r.plan.file.Base.Cover
	if cover == nil {
		return nil
	}
	if r.attachments == nil {
		r.warn("cover image was not imported: upload the .sbase.zip to import it")
		return nil
	}
	data, err := readFile(r.attachments, cover.Filename, cover.Path, cover.SHA256)
	if err != nil {
		r.warn("cover image was not imported: %s", cleanReason(err.Error()))
		return nil
	}
	header, cleanup, err := fileHeaderFor(cover.Filename, cover.ContentType, data)
	if err != nil {
		r.warn("cover image was not imported: %s", cleanReason(err.Error()))
		return nil
	}
	defer cleanup()
	if _, err := r.s.baseService.AddBaseImage(ctx, r.schema, r.baseID.String(), header, r.userID); err != nil {
		r.warn("cover image was not imported: %v", err)
		return nil
	}
	r.coverAdded = true
	r.result.Cover = true
	return nil
}

// fitTableTitle cuts a table name to the 50 characters the app allows, and numbers it ("name (2)") when a table of the
// import already has it
func fitTableTitle(title string, used map[string]bool) string {
	title = truncateRunes(strings.TrimSpace(title), maxBaseNameLength)
	candidate := title
	for n := 2; used[strings.ToLower(candidate)]; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		candidate = strings.TrimSpace(truncateRunes(title, maxBaseNameLength-utf8.RuneCountInString(suffix))) + suffix
	}
	used[strings.ToLower(candidate)] = true
	return candidate
}

func (r *importRun) createTables(ctx context.Context) error {
	usedTitles := map[string]bool{}
	for _, t := range r.plan.file.Schema.Tables {
		if utf8.RuneCountInString(strings.TrimSpace(t.Title)) > maxBaseNameLength {
			cut := fitTableTitle(t.Title, usedTitles)
			r.warn("table name %q is over %d characters and was shortened to %q", shortTitle(t.Title), maxBaseNameLength, cut)
			t.Title = cut
		} else {
			usedTitles[strings.ToLower(strings.TrimSpace(t.Title))] = true
		}
		resp, err := r.s.tableService.CreateTableWithDefaultsImport(ctx, dto.CreateTableRequest{
			BaseID:      r.baseID.String(),
			WorkspaceID: r.workspaceID,
			Title:       t.Title,
			Description: t.Description,
			OrderIndex:  t.OrderIndex,
			CreatedBy:   r.userID,
		}, r.schema)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			// the table is left out with its fields and rows; the other tables go on
			n := r.leftOutErr(kindTable, "", t.Title, fmt.Errorf("create table %q: %w", t.Title, err))
			r.skippedTables[t.Key] = skippedPart{entry: n, title: t.Title}
			continue
		}
		r.registerTable(t, resp)
		r.mapSystemFields(t, resp)
	}
	if len(r.tables) == 0 {
		// a base with no table is not what was asked for
		return errors.New("no table could be created")
	}
	return nil
}

// registerTable remembers a created table: its model, its id and the default view it came with
func (r *importRun) registerTable(t dto.BaseExportTable, resp dto.TableResponse) {
	modelID := resp.Model.ID.String()
	r.createdModels = append(r.createdModels, modelID)
	r.tables[t.Key] = resp
	r.ids[dto.BaseExportRefPrefix+t.Key] = modelID
	if len(resp.Views) > 0 {
		view := resp.Views[0]
		r.defaultView[t.Key] = &view
	}
}

// mapSystemFields points the file's system field keys at the system fields the new table already has
func (r *importRun) mapSystemFields(t dto.BaseExportTable, resp dto.TableResponse) {
	for _, f := range t.Fields {
		if !f.System {
			continue
		}
		c, found := columnByName(resp.Columns, f.ColumnName)
		if !found {
			r.warn("system field %s of table %q was not found in the new table", f.Title, t.Title)
			continue
		}
		r.columns[f.Key] = c
		r.ids[dto.BaseExportRefPrefix+f.Key] = c.ID.String()
	}
}

// columnByName finds the column with a column name
func columnByName(columns []dto.ColumnResponse, name string) (dto.ColumnResponse, bool) {
	for _, c := range columns {
		if c.ColumnName == name {
			return c, true
		}
	}
	return dto.ColumnResponse{}, false
}

// metaFor rewrites the @keys of a meta object to the new ids.
func (r *importRun) metaFor(meta map[string]interface{}) map[string]interface{} {
	return rewriteMap(meta, r.ids)
}

// hasUnresolved reports whether a meta still holds an @key that has no new id yet.
func hasUnresolved(meta map[string]interface{}) bool {
	refs := map[string]struct{}{}
	collectRefs(meta, refs)
	return len(refs) > 0
}

func (r *importRun) addColumn(ctx context.Context, table dto.BaseExportTable, f dto.BaseExportField, meta map[string]interface{}) (dto.ColumnResponse, error) {
	order := f.OrderIndex
	col, err := r.s.tableService.AddColumn(ctx, r.schema, dto.AddColumnRequest{
		ModelID:     r.tables[table.Key].Model.ID,
		BaseID:      r.baseID,
		Title:       f.Title,
		Description: f.Description,
		Meta:        meta,
		UIDT:        f.UIDT,
		OrderIndex:  &order,
		CreatedBy:   r.userID,
	})
	if err != nil {
		return dto.ColumnResponse{}, fmt.Errorf("create field %q in table %q: %w", f.Title, table.Title, err)
	}
	r.columns[f.Key] = col
	r.ids[dto.BaseExportRefPrefix+f.Key] = col.ID.String()
	return col, nil
}

func (r *importRun) createPlainFields(ctx context.Context) error {
	for _, t := range r.plan.file.Schema.Tables {
		for _, f := range sortedFields(t.Fields) {
			if err := r.impCreatePlainField(ctx, t, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// impCreatePlainField creates one field that is neither a link nor a lookup; one that cannot be made is an entry of the log
func (r *importRun) impCreatePlainField(ctx context.Context, t dto.BaseExportTable, f dto.BaseExportField) error {
	if f.System || f.UIDT == uidtLinks || f.UIDT == uidtLookup {
		return nil
	}
	if r.skipForTable(kindField, t, f) {
		return nil
	}
	meta := r.metaFor(f.Meta)
	// The app refuses a written value for an auto uuid field, so with data the field is created as a manual
	// one, the rows keep the uuids of the file, and makeUUIDsAuto then makes it auto again
	auto := r.includeData && f.UIDT == constant.UIDTUUID && isAutoUUID(meta)
	created := meta
	if auto {
		meta = manualUUIDMeta(meta)
	}
	if _, err := r.addColumn(ctx, t, f, meta); err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.failField(kindField, t, f, err)
		return nil
	}
	if auto {
		r.autoUUIDs = append(r.autoUUIDs, pendingAutoUUID{key: f.Key, meta: created})
	}
	return nil
}

// skipForTable leaves a field out when its table was not created, and says so in the log. It reports whether it did.
func (r *importRun) skipForTable(kind string, t dto.BaseExportTable, f dto.BaseExportField) bool {
	p, skipped := r.tableSkipped(t.Key)
	if !skipped {
		return false
	}
	n := r.leftOutBecause(kind, t.Title, f.Title, tableCause(t.Title), p.entry)
	r.skippedFields[f.Key] = skippedPart{entry: n, title: f.Title, table: t.Title}
	return true
}

// failField records a field that could not be created, so whatever depends on it is left out too
func (r *importRun) failField(kind string, t dto.BaseExportTable, f dto.BaseExportField, err error) {
	n := r.leftOutErr(kind, t.Title, f.Title, err)
	r.skippedFields[f.Key] = skippedPart{entry: n, title: f.Title, table: t.Title}
}

// tableTitleOf is the title of a table of the file by its key
func (r *importRun) tableTitleOf(key string) string {
	if i, ok := r.plan.tableIndex[key]; ok && i < len(r.plan.file.Schema.Tables) {
		return r.plan.file.Schema.Tables[i].Title
	}
	return key
}

// pendingAutoUUID is an auto uuid field that was created as a manual one, with the meta it has in the file
type pendingAutoUUID struct {
	key  string
	meta map[string]interface{}
}

// manualUUIDMeta is the meta of a uuid field with its generation set to manual
func manualUUIDMeta(meta map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	out[constant.MetaIDGenerationKey] = map[string]interface{}{"mode": constant.IDModeManual}
	return out
}

// makeUUIDsAuto makes the auto uuid fields auto-generated again, once the rows are in. The rows keep the uuids of the
// file; a row that had none (a file from an older export) gets a new one.
func (r *importRun) makeUUIDsAuto(ctx context.Context) error {
	backfill := true
	for _, p := range r.autoUUIDs {
		meta := p.meta
		col := r.columns[p.key]
		if _, err := r.s.tableService.UpdateColumn(ctx, r.schema, col.ID.String(), dto.ColumnUpdate{Meta: &meta, Backfill: &backfill, UpdatedBy: r.userID}); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.record(kindField, fmt.Sprintf("The field %q of table %q stays a manual uuid field: it could not be made auto-generated.", col.Title, r.tableTitleOf(r.plan.fieldTable[p.key])), cleanReason(reasonOf(err)))
		}
	}
	return nil
}

// linkMeta builds the meta for creating the source side of a link. The service creates the partner field and the
// relation itself, so the relation ids and the role are left out and the partner's title goes in as inverse_title.
func (r *importRun) linkMeta(f dto.BaseExportField, partner *dto.BaseExportField) map[string]interface{} {
	meta := r.metaFor(f.Meta)
	for _, k := range []string{"relation_id", "entity_role", "is_self_link"} {
		delete(meta, k)
	}
	if display, ok := meta["display_column_id"].(string); ok && strings.HasPrefix(display, dto.BaseExportRefPrefix) {
		delete(meta, "display_column_id")
	}
	relation, ok := meta["relation"].(map[string]interface{})
	if !ok {
		return meta
	}
	if partner != nil {
		relation["inverse_title"] = partner.Title
		if display, ok := r.metaFor(partner.Meta)["display_column_id"].(string); ok && !strings.HasPrefix(display, dto.BaseExportRefPrefix) {
			relation["inverse_display_column_id"] = display
		}
	}
	return meta
}

func (r *importRun) createLinkFields(ctx context.Context) error {
	for _, t := range r.plan.file.Schema.Tables {
		for _, f := range sortedFields(t.Fields) {
			if err := r.impCreateLinkField(ctx, t, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// impCreateLinkField creates the source side of one link; one that cannot be made is an entry of the log
func (r *importRun) impCreateLinkField(ctx context.Context, t dto.BaseExportTable, f dto.BaseExportField) error {
	if f.System || f.UIDT != uidtLinks || idString(f.Meta["entity_role"]) != entityRoleSource {
		return nil
	}
	rel := strings.TrimPrefix(idString(f.Meta["relation_id"]), dto.BaseExportRefPrefix)
	var partner *dto.BaseExportField
	if key, ok := r.plan.relTarget[rel]; ok {
		p := r.plan.fields[key]
		partner = &p
	}
	if r.skipLink(t, f, partner) {
		return nil
	}
	col, err := r.addColumn(ctx, t, f, r.linkMeta(f, partner))
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.failField(kindLinkField, t, f, err)
		r.skipPartner(partner, f, r.skippedFields[f.Key].entry)
		return nil
	}
	relationID := idString(col.Meta["relation_id"])
	r.ids[dto.BaseExportRefPrefix+rel] = relationID
	if partner == nil {
		return nil
	}
	if err := r.bindPartner(ctx, col, *partner, relationID); err != nil {
		if ctx.Err() != nil {
			return err
		}
		n := r.leftOutErr(kindLinkField, r.tableTitleOf(r.plan.fieldTable[partner.Key]), partner.Title, err)
		r.skippedFields[partner.Key] = skippedPart{entry: n, title: partner.Title, table: r.tableTitleOf(r.plan.fieldTable[partner.Key])}
	}
	return nil
}

// skipLink leaves a link field out when its own table or the table it links to was not created, and says so in the log.
// The field on the other side is left out with it. It reports whether the field was left out.
func (r *importRun) skipLink(t dto.BaseExportTable, f dto.BaseExportField, partner *dto.BaseExportField) bool {
	if r.skipForTable(kindLinkField, t, f) {
		r.skipPartner(partner, f, r.skippedFields[f.Key].entry)
		return true
	}
	with := strings.TrimPrefix(nestedString(f.Meta, "relation", "with"), dto.BaseExportRefPrefix)
	p, skipped := r.tableSkipped(with)
	if !skipped {
		return false
	}
	n := r.leftOutBecause(kindLinkField, t.Title, f.Title, fmt.Sprintf("the table %q, which it links to, was not created", p.title), p.entry)
	r.skippedFields[f.Key] = skippedPart{entry: n, title: f.Title, table: t.Title}
	r.skipPartner(partner, f, n)
	return true
}

// skipPartner leaves out the field on the other side of a link whose source field could not be created. The service
// makes that field with the source, so it is never created either.
func (r *importRun) skipPartner(partner *dto.BaseExportField, source dto.BaseExportField, entry int) {
	if partner == nil {
		return
	}
	table := r.tableTitleOf(r.plan.fieldTable[partner.Key])
	if _, done := r.skippedFields[partner.Key]; done {
		return
	}
	var n int
	if p, skipped := r.tableSkipped(r.plan.fieldTable[partner.Key]); skipped {
		n = r.leftOutBecause(kindLinkField, table, partner.Title, tableCause(table), p.entry)
	} else {
		n = r.leftOutBecause(kindLinkField, table, partner.Title, fmt.Sprintf("its other side %q of table %q was not created", source.Title, r.tableTitleOf(r.plan.fieldTable[source.Key])), entry)
	}
	r.skippedFields[partner.Key] = skippedPart{entry: n, title: partner.Title, table: table}
}

// bindPartner finds the field the service created on the other table and gives it the key of the file's partner field.
func (r *importRun) bindPartner(ctx context.Context, source dto.ColumnResponse, partner dto.BaseExportField, relationID string) error {
	with := nestedString(source.Meta, "relation", "with")
	cols, err := r.s.tableService.GetColumnsByModelID(ctx, r.schema, with)
	if err != nil {
		return err
	}
	for _, c := range cols {
		if c.UIDT == uidtLinks && idString(c.Meta["relation_id"]) == relationID && idString(c.Meta["entity_role"]) == entityRoleTarget {
			r.columns[partner.Key] = c
			r.ids[dto.BaseExportRefPrefix+partner.Key] = c.ID.String()
			return nil
		}
	}
	// A self-link is one column used by both sides
	r.columns[partner.Key] = source
	r.ids[dto.BaseExportRefPrefix+partner.Key] = source.ID.String()
	return nil
}

// impPendingLookup is a lookup field that waits for the fields it reads
type impPendingLookup struct {
	table dto.BaseExportTable
	field dto.BaseExportField
}

func (r *importRun) createLookupFields(ctx context.Context) error {
	pending := r.impPendingLookups()
	// Each pass creates the lookups whose references already exist (the validation has already refused a lookup that reads a lookup)
	for len(pending) > 0 {
		rest, err := r.impLookupPass(ctx, pending)
		if err != nil {
			return err
		}
		if len(rest) == len(pending) {
			// what these read is never created: each is left out and logged, the import goes on
			r.impSkipUnreadableLookups(rest)
			return nil
		}
		pending = rest
	}
	return nil
}

// impPendingLookups lists the lookup fields of the file
func (r *importRun) impPendingLookups() []impPendingLookup {
	var pending []impPendingLookup
	for _, t := range r.plan.file.Schema.Tables {
		for _, f := range sortedFields(t.Fields) {
			if !f.System && f.UIDT == uidtLookup {
				pending = append(pending, impPendingLookup{t, f})
			}
		}
	}
	return pending
}

// impSkipUnreadableLookups leaves out the lookups that read a field that was never created
func (r *importRun) impSkipUnreadableLookups(rest []impPendingLookup) {
	for _, p := range rest {
		n := r.leftOut(kindLookupField, p.table.Title, p.field.Title, "it reads a field that was never created")
		r.skippedFields[p.field.Key] = skippedPart{entry: n, title: p.field.Title, table: p.table.Title}
	}
}

// impLookupPass creates the lookups whose references exist and returns the ones that still wait
func (r *importRun) impLookupPass(ctx context.Context, pending []impPendingLookup) ([]impPendingLookup, error) {
	var rest []impPendingLookup
	for _, p := range pending {
		if r.skipForTable(kindLookupField, p.table, p.field) {
			continue
		}
		if r.skipLookupOfMissing(p.table, p.field) {
			continue
		}
		meta := r.metaFor(p.field.Meta)
		if hasUnresolved(meta) {
			rest = append(rest, p)
			continue
		}
		if _, err := r.addColumn(ctx, p.table, p.field, meta); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			r.failField(kindLookupField, p.table, p.field, err)
		}
	}
	return rest, nil
}

// skipLookupOfMissing leaves a lookup out when a field or link it reads was not created, and says which one
func (r *importRun) skipLookupOfMissing(t dto.BaseExportTable, f dto.BaseExportField) bool {
	refs := map[string]struct{}{}
	collectRefs(f.Meta, refs)
	keys := make([]string, 0, len(refs))
	for ref := range refs {
		keys = append(keys, ref)
	}
	sort.Strings(keys)
	for _, ref := range keys {
		cause, entry, ok := r.skippedRef(ref)
		if !ok {
			continue
		}
		n := r.leftOutBecause(kindLookupField, t.Title, f.Title, cause, entry)
		r.skippedFields[f.Key] = skippedPart{entry: n, title: f.Title, table: t.Title}
		return true
	}
	return false
}

func (r *importRun) createViews(ctx context.Context) error {
	now := time.Now().UTC()
	for _, pv := range r.plan.views {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.skipView(pv) {
			continue
		}
		if err := r.createView(ctx, pv, now); err != nil {
			return err
		}
	}
	return nil
}

// viewUseLabel names what a key of a view's meta is, for the sentence of the log ("its filter uses ...")
func viewUseLabel(key string) string {
	switch key {
	case "filters":
		return "filter"
	case "sorts":
		return "sort"
	case "groups", "groupBy":
		return "group"
	case "columnWidths", "columns", "hiddenColumns", "fieldOrder", "visibleColumns":
		return "columns"
	}
	return "settings"
}

// skipView leaves a view out as a whole when its table was not created or when it uses a field that was not, and says
// which field and which use. A view is never made without part of what it was. It reports whether the view was left out.
func (r *importRun) skipView(pv planView) bool {
	v := pv.view
	title := r.tableTitleOf(pv.table)
	if p, skipped := r.tableSkipped(pv.table); skipped {
		r.leftOutBecause(kindView, title, v.Title, tableCause(p.title), p.entry)
		return true
	}
	firstRef, uses := r.impViewSkippedUses(v)
	if firstRef == "" {
		return false
	}
	cause, entry, _ := r.skippedRef(firstRef)
	// "the field "Region" of table "Customers" was not created" becomes "..., which was not created" after the use
	what := strings.TrimSuffix(cause, " was not created")
	use := impViewUseSentence(uses)
	r.leftOutBecause(kindView, title, v.Title, use+" "+what+", which was not created", entry)
	return true
}

// impViewSkippedUses finds the first field of a view that was not created, and the uses the view makes of it
func (r *importRun) impViewSkippedUses(v dto.BaseExportView) (string, []string) {
	keys := make([]string, 0, len(v.Meta))
	for k := range v.Meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var firstRef string
	var uses []string
	for _, k := range keys {
		refs := map[string]struct{}{}
		collectRefs(v.Meta[k], refs)
		names := make([]string, 0, len(refs))
		for ref := range refs {
			names = append(names, ref)
		}
		sort.Strings(names)
		firstRef, uses = r.impAddViewUse(k, names, firstRef, uses)
	}
	return firstRef, uses
}

// impAddViewUse adds the use a key of a view's meta makes of the first field that was not created, when it uses one
func (r *importRun) impAddViewUse(k string, names []string, firstRef string, uses []string) (string, []string) {
	for _, ref := range names {
		if _, _, ok := r.skippedRef(ref); !ok {
			continue
		}
		if firstRef == "" {
			firstRef = ref
		}
		if ref == firstRef {
			label := viewUseLabel(k)
			if len(uses) == 0 || uses[len(uses)-1] != label {
				uses = append(uses, label)
			}
			break
		}
	}
	return firstRef, uses
}

// impViewUseSentence words the uses of a view ("its filter uses", "its sort and group use")
func impViewUseSentence(uses []string) string {
	if len(uses) == 1 {
		if uses[0] == "settings" || uses[0] == "columns" {
			return "its " + uses[0] + " use" // plural
		}
		return "its " + uses[0] + " uses"
	}
	parts := make([]string, len(uses))
	for i, u := range uses {
		parts[i] = "its " + u
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1] + " use"
}

// viewMeta gives the meta of a view with its columns named by the new columns
func (r *importRun) viewMeta(v dto.BaseExportView) map[string]interface{} {
	// the columns of filters, sorts and groups are named by column_name, which the new columns got of their own
	named := mapViewColumns(v.Meta, func(ref string) (string, bool) {
		if !strings.HasPrefix(ref, dto.BaseExportRefPrefix) {
			return "", false
		}
		if c, ok := r.columns[strings.TrimPrefix(ref, dto.BaseExportRefPrefix)]; ok && c.ColumnName != "" {
			return c.ColumnName, true
		}
		return "", false
	})
	// a width is kept under both the id and the column_name of the new column, as the app may have saved either
	named = mapColumnWidths(named, func(k string) []string {
		if c, ok := r.columns[strings.TrimPrefix(k, dto.BaseExportRefPrefix)]; ok && strings.HasPrefix(k, dto.BaseExportRefPrefix) {
			return []string{c.ID.String(), c.ColumnName}
		}
		return nil
	})
	return r.metaFor(named)
}

// createView creates one view of the plan, or updates the default view of its table when it is that one
func (r *importRun) createView(ctx context.Context, pv planView, now time.Time) error {
	v := pv.view
	v.Table = pv.table
	meta := r.viewMeta(v)
	// the order of the cards needs the new rows, so it is written after they exist (restoreCardOrder)
	_, hasOrder := meta["cardOrder"]
	orderMeta := meta
	if hasOrder {
		meta = copyMapWithout(meta, "cardOrder")
	}
	if hasUnresolved(meta) {
		r.warn("view %q refers to a field that was not created; its settings may be incomplete", v.Title)
	}
	order := v.OrderIndex
	model := r.tables[v.Table].Model

	// The table's own default view is reused, so the new table does not get a second one
	if def := r.defaultView[v.Table]; def != nil && v.Type == "grid" && v.Title == def.Title {
		r.defaultView[v.Table] = nil
		return r.impUpdateDefaultView(ctx, def.ID.String(), v, meta, order, now, orderMeta)
	}
	created, err := r.s.tableService.CreateView(ctx, r.schema, dto.CreateViewRequest{
		ModelID:     model.ID,
		BaseID:      r.baseID,
		Title:       v.Title,
		Description: v.Description,
		Type:        v.Type,
		Meta:        &meta,
		OrderIndex:  &order,
		CreatedBy:   r.userID,
	})
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.leftOutErr(kindView, r.tables[v.Table].Model.Title, v.Title, err)
		return nil
	}
	r.viewsCreated++
	if hasOrder {
		r.cardOrders = append(r.cardOrders, pendingCardOrder{viewID: created.ID.String(), meta: orderMeta})
	}
	return nil
}

// impUpdateDefaultView writes the view of the file onto the default view of its table. orderMeta is the meta of the
// view with its cardOrder, which is kept for restoreCardOrder when the view has one.
func (r *importRun) impUpdateDefaultView(ctx context.Context, viewID string, v dto.BaseExportView, meta map[string]interface{}, order float64, now time.Time, orderMeta map[string]interface{}) error {
	if _, err := r.s.tableService.UpdateView(ctx, r.schema, viewID, dto.ViewUpdate{
		Meta: &meta, OrderIndex: &order, UpdatedBy: r.userID, UpdatedAt: now,
	}); err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.leftOutErr(kindView, r.tables[v.Table].Model.Title, v.Title, err)
		return nil
	}
	r.viewsCreated++
	if _, hasOrder := orderMeta["cardOrder"]; hasOrder {
		r.cardOrders = append(r.cardOrders, pendingCardOrder{viewID: viewID, meta: orderMeta})
	}
	return nil
}

// pendingCardOrder is a kanban view whose card order is written once the rows exist
type pendingCardOrder struct {
	viewID string
	meta   map[string]interface{}
}

func copyMapWithout(m map[string]interface{}, key string) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		if k != key {
			out[k] = v
		}
	}
	return out
}

// restoreCardOrder writes the order of the cards of the kanban views: the file names the cards by _rid, the new rows have ids
// of their own. A card whose row was not imported is left out of the order.
func (r *importRun) restoreCardOrder(ctx context.Context) error {
	now := time.Now().UTC()
	for _, p := range r.cardOrders {
		meta := mapCardOrder(p.meta, func(rid string) (string, bool) {
			if ref, ok := r.rows[rid]; ok {
				return strconv.Itoa(ref.id), true
			}
			return "", false
		})
		if _, err := r.s.tableService.UpdateView(ctx, r.schema, p.viewID, dto.ViewUpdate{Meta: &meta, UpdatedBy: r.userID, UpdatedAt: now}); err != nil {
			r.warn("the order of the cards of a kanban view was not restored: %v", cleanReason(reasonOf(err)))
		}
	}
	return nil
}

// valuesByColumn turns a row's values (by field key) into values by new column id. Link cells are left out: they
// are written afterwards, once every row exists. Attachment cells are uploaded here and hold the new assets.
func (r *importRun) valuesByColumn(ctx context.Context, row dto.BaseExportRow) (map[string]interface{}, error) {
	out := make(map[string]interface{}, len(row.Values))
	for key, val := range row.Values {
		f := r.plan.fields[key]
		if f.System {
			r.impSystemRowValue(out, f, val)
			continue
		}
		if _, skipped := r.skippedFields[key]; skipped {
			r.impCountDroppedValue(key, f, val)
			continue
		}
		col, created := r.columns[key]
		if !created {
			continue
		}
		v, ok, err := r.columnValue(ctx, f, val)
		if err != nil {
			return nil, err
		}
		if ok {
			out[col.ID.String()] = v
		}
	}
	return out, nil
}

// impSystemRowValue gives the system value of a row that is written when it is created
func (r *importRun) impSystemRowValue(out map[string]interface{}, f dto.BaseExportField, val interface{}) {
	// only the id is given when the row is created; the times and users are restored once the rows are linked
	if r.systemColumns && f.ColumnName == "id" {
		out[constant.SystemValueKeyPrefix+"id"] = int(numericID(val))
	}
}

// impCountDroppedValue counts a value of a field that was not created
func (r *importRun) impCountDroppedValue(key string, f dto.BaseExportField, val interface{}) {
	// the field was not created: its value is dropped, and counted for the log
	if val != nil && f.UIDT != uidtLinks {
		r.droppedValues[key]++
	}
}

// columnValue gives the value to write for a field of a row; ok is false when the field has nothing to write
func (r *importRun) columnValue(ctx context.Context, f dto.BaseExportField, val interface{}) (interface{}, bool, error) {
	if f.UIDT == uidtLinks || val == nil {
		return nil, false, nil
	}
	if f.UIDT == uidtAttachment {
		if r.attachments == nil {
			return nil, false, nil
		}
		assets, err := r.uploadCell(ctx, val, f)
		if err != nil {
			return nil, false, err
		}
		return assets, len(assets) > 0, nil
	}
	return val, true, nil
}

// uploadCell uploads the files an attachment cell refers to and returns the cell value made of the new assets. A file
// that cannot be uploaded is left out of the cell and logged; the row is kept (an error is only returned when the time ran out).
func (r *importRun) uploadCell(ctx context.Context, cell interface{}, f dto.BaseExportField) ([]map[string]interface{}, error) {
	var assets []map[string]interface{}
	if r.s.assets == nil {
		if !r.warnedAssets {
			r.warnedAssets = true
			r.warn("attachment files were not imported: the asset service is not configured; attachment cells are left empty")
		}
		return nil, nil
	}
	for _, item := range toList(cell) {
		ref, _ := item.(string)
		a := r.index[ref]
		asset, err := r.uploadAttachment(ctx, a)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			name := firstNonEmpty(a.Filename, ref)
			r.record(kindAttachment, fmt.Sprintf("File %q in row %d of table %q (field %q) was not imported: %s. The row was kept without the file.",
				name, r.current.pos, r.current.table.Title, f.Title, cleanReason(reasonOf(err))), "")
			continue
		}
		assets = append(assets, asset.Map())
	}
	return assets, nil
}

func (r *importRun) createRows(ctx context.Context) error {
	creator, canInsert := r.s.tableService.(rowCreator)
	totalRows, doneRows := 0, 0
	for _, t := range r.plan.file.Schema.Tables {
		totalRows += len(r.plan.file.Data.Tables[t.Key].Rows)
	}
	for _, t := range r.plan.file.Schema.Tables {
		rows := r.plan.file.Data.Tables[t.Key].Rows
		if reason := r.rowsCannotBeImported(t, canInsert); reason != "" {
			// every row of the table is a row error with the reason
			for _, row := range rows {
				r.skipRow(ctx, t, row, errors.New(reason), nil)
			}
			doneRows += len(rows)
			reportFraction(ctx, r.progressFrom, r.progressTo, doneRows, totalRows)
			continue
		}
		modelID := r.tables[t.Key].Model.ID.String()
		for start := 0; start < len(rows); start += rowBatchSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := min(start+rowBatchSize, len(rows))
			// the rows of this batch that have values to insert, with the files uploaded for each
			batch, batchRows, batchAssets, err := r.prepareBatch(ctx, t, rows[start:end], start)
			if err != nil {
				return err
			}
			if err := r.insertBatch(ctx, creator, t, modelID, batch, batchRows, batchAssets); err != nil {
				return err
			}
			doneRows += end - start
			reportFraction(ctx, r.progressFrom, r.progressTo, doneRows, totalRows)
		}
	}
	return nil
}

// rowsCannotBeImported says why no row of a table can be imported (its table was not created, none of its fields was, or
// the table service cannot insert rows), or "" when they can
func (r *importRun) rowsCannotBeImported(t dto.BaseExportTable, canInsert bool) string {
	if p, skipped := r.tableSkipped(t.Key); skipped {
		return fmt.Sprintf("the table %q was not created (see error [%d])", t.Title, p.entry)
	}
	if !canInsert {
		return "the table service cannot insert rows with values"
	}
	userFields, created := 0, 0
	for _, f := range t.Fields {
		if f.System {
			continue
		}
		userFields++
		if _, ok := r.columns[f.Key]; ok {
			created++
		}
	}
	if userFields > 0 && created == 0 {
		return fmt.Sprintf("none of the fields of the table %q was created", t.Title)
	}
	return ""
}

// recordDroppedValues writes one entry for each field that was not created and had values in the rows: the values are
// not imported, and the entry says how many
func (r *importRun) recordDroppedValues() {
	for _, t := range r.plan.file.Schema.Tables {
		for _, f := range sortedFields(t.Fields) {
			n := r.droppedValues[f.Key]
			p, skipped := r.skippedFields[f.Key]
			if n == 0 || !skipped {
				continue
			}
			r.record(kindFieldValues, fmt.Sprintf("The values of the field %q of table %q were not imported because the field was not created (see error [%d]); %d rows are affected.",
				f.Title, t.Title, p.entry, n), "")
		}
	}
}

// prepareBatch makes the values of the rows of a batch. A value that does not fit the type the review gave a field: the row is
// skipped and logged. offset is the place of the first row of the batch in the table, for the log
func (r *importRun) prepareBatch(ctx context.Context, t dto.BaseExportTable, rows []dto.BaseExportRow, offset int) ([]map[string]interface{}, []dto.BaseExportRow, [][]string, error) {
	batch := make([]map[string]interface{}, 0, len(rows))
	batchRows := make([]dto.BaseExportRow, 0, len(rows))
	batchAssets := make([][]string, 0, len(rows))
	for i, row := range rows {
		uploadedBefore := len(r.assetIDs)
		r.current.table, r.current.pos = t, offset+i+1
		var values map[string]interface{}
		var err error
		if msg := r.plan.file.ConvertErrors[t.Key][row.RID]; msg != "" {
			err = errors.New(msg)
		} else {
			values, err = r.valuesByColumn(ctx, row)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, nil, ctx.Err()
			}
			r.skipRow(ctx, t, row, err, append([]string(nil), r.assetIDs[uploadedBefore:]...))
			continue
		}
		batch = append(batch, values)
		batchRows = append(batchRows, row)
		batchAssets = append(batchAssets, append([]string(nil), r.assetIDs[uploadedBefore:]...))
	}
	return batch, batchRows, batchAssets, nil
}

// insertBatch inserts the rows of a batch in one call. When the call fails the rows are inserted one by one: the ones the
// database refuses are skipped and logged, the others are imported.
func (r *importRun) insertBatch(ctx context.Context, creator rowCreator, t dto.BaseExportTable, modelID string, batch []map[string]interface{}, batchRows []dto.BaseExportRow, batchAssets [][]string) error {
	if len(batch) == 0 {
		return nil
	}
	created, err := creator.CreateRowsWithValues(ctx, r.schema, modelID, batch, r.userID, r.userID)
	if err == nil && len(created) != len(batch) {
		return fmt.Errorf("insert rows of table %q: expected %d rows back, got %d", t.Title, len(batch), len(created))
	}
	if err == nil {
		for i, rec := range created {
			r.rows[batchRows[i].RID] = rowRef{table: t.Key, id: int(numericID(rec.Record["id"]))}
		}
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return r.insertRowsOneByOne(ctx, creator, t, modelID, batch, batchRows, batchAssets)
}

// insertRowsOneByOne inserts the rows of a failed batch separately: the ones the database refuses are skipped and
// logged, the others are imported
func (r *importRun) insertRowsOneByOne(ctx context.Context, creator rowCreator, t dto.BaseExportTable, modelID string, batch []map[string]interface{}, batchRows []dto.BaseExportRow, batchAssets [][]string) error {
	for i, values := range batch {
		one, err := creator.CreateRowsWithValues(ctx, r.schema, modelID, []map[string]interface{}{values}, r.userID, r.userID)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.skipRow(ctx, t, batchRows[i], err, batchAssets[i])
			continue
		}
		if len(one) != 1 {
			return fmt.Errorf("insert rows of table %q: expected 1 row back, got %d", t.Title, len(one))
		}
		r.rows[batchRows[i].RID] = rowRef{table: t.Key, id: int(numericID(one[0].Record["id"]))}
	}
	return nil
}

// linkRows writes the link cells. Each relation is written once, from its source field; the service fills both sides.
func (r *importRun) linkRows(ctx context.Context) error {
	for _, t := range r.plan.file.Schema.Tables {
		if _, skipped := r.tableSkipped(t.Key); skipped {
			continue // its rows are row errors already
		}
		modelID := r.tables[t.Key].Model.ID.String()
		fields := sortedFields(t.Fields)
		for _, row := range r.plan.file.Data.Tables[t.Key].Rows {
			if _, imported := r.rows[row.RID]; !imported {
				continue // a row that was skipped has nothing to link
			}
			if err := r.linkRowCells(ctx, t, modelID, fields, row); err != nil {
				return err
			}
		}
	}
	return nil
}

// linkRowCells writes the link cells of one imported row, from the fields that are the source of their relation. A link
// that cannot be made is an entry of the log; the others go on.
func (r *importRun) linkRowCells(ctx context.Context, t dto.BaseExportTable, modelID string, fields []dto.BaseExportField, row dto.BaseExportRow) error {
	from := r.rows[row.RID]
	for _, f := range fields {
		cell, ok := row.Values[f.Key].([]interface{})
		if f.System || f.UIDT != uidtLinks || idString(f.Meta["entity_role"]) != entityRoleSource || !ok {
			continue
		}
		if _, skipped := r.skippedFields[f.Key]; skipped {
			r.droppedValues[f.Key] += len(cell)
			continue
		}
		for _, item := range cell {
			if err := r.impLinkCellItem(ctx, t, modelID, f, row.RID, from, item); err != nil {
				return err
			}
		}
	}
	return nil
}

// impLinkCellItem writes one link of a link cell; a link that cannot be made is an entry of the log
func (r *importRun) impLinkCellItem(ctx context.Context, t dto.BaseExportTable, modelID string, f dto.BaseExportField, fromRID string, from rowRef, item interface{}) error {
	rid, _ := item.(string)
	to, linked := r.rows[rid]
	if !linked {
		r.linkNotMade(t, f, fromRID, rid, "")
		return nil
	}
	_, err := r.s.tableService.UpdateRawDataForLinks(ctx, r.schema, dto.UpdateRowDataLinksRequest{
		ModelID:     modelID,
		ColumnId:    r.columns[f.Key].ID.String(),
		SourceRowId: from.id,
		TargetRowId: to.id,
		Action:      linkAction,
		UpdatedBy:   r.userID,
	})
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.linkNotMade(t, f, fromRID, rid, cleanReason(reasonOf(err)))
	}
	return nil
}

// linkNotMade records a link between two rows that was not created: with a reason when the service failed, and without
// one when the row it points to was not imported (the sentence then points to the row error)
func (r *importRun) linkNotMade(t dto.BaseExportTable, f dto.BaseExportField, fromRID, toRID, reason string) {
	text := fmt.Sprintf("Link from %s to %s in field %q of table %q was not created", r.rowLabel(t.Key, fromRID), r.rowLabel(r.rowTable(toRID), toRID), f.Title, t.Title)
	if reason != "" {
		r.record(kindLink, text+".", reason)
		return
	}
	if n, skipped := r.skippedAt[toRID]; skipped {
		text += fmt.Sprintf(" because %s was not imported (see row error [%d]).", r.rowLabel(r.rowTable(toRID), toRID), r.rejectedCount+n)
	} else {
		text += fmt.Sprintf(" because %s was not imported.", r.rowLabel(r.rowTable(toRID), toRID))
	}
	r.record(kindLink, text, "")
}

// rowTable is the key of the table a skipped row belongs to ("" when it is not known)
func (r *importRun) rowTable(rid string) string {
	if n, ok := r.skippedAt[rid]; ok && n-1 < len(r.skipped) {
		return r.skipped[n-1].table.Key
	}
	return ""
}

// rowLabel says where a row is in its table ("row 14"), or names it by its _rid when the place is not known
func (r *importRun) rowLabel(tableKey, rid string) string {
	if pos := r.positionsOf(tableKey)[rid]; pos > 0 {
		return fmt.Sprintf("row %d", pos)
	}
	return fmt.Sprintf("the row %s", rid)
}

// positionsOf maps the _rid of each row of a table of the file to its place in the rows of the table (from 1); it is
// built the first time it is asked for
func (r *importRun) positionsOf(tableKey string) map[string]int {
	if m, ok := r.positions[tableKey]; ok {
		return m
	}
	m := map[string]int{}
	if r.plan.file.Data != nil {
		for i, row := range r.plan.file.Data.Tables[tableKey].Rows {
			m[row.RID] = i + 1
		}
	}
	r.positions[tableKey] = m
	return m
}

// checkAttachmentFiles checks that every file the index lists, and the cover image, is in the uploaded zip.
func checkAttachmentFiles(file *dto.BaseExportFile, opts dto.ImportBaseOptions) []string {
	if file == nil || opts.Attachments == nil {
		return nil
	}
	var problems problemList
	if c := file.Base.Cover; c != nil && attachmentPathPattern.MatchString(c.Path) && !opts.Attachments.Has(c.Path) {
		problems.add("base.cover: %s is not in the zip", c.Path)
	}
	if file.Data != nil && opts.IncludeData {
		for i, a := range file.Data.Attachments {
			if attachmentPathPattern.MatchString(a.Path) && !opts.Attachments.Has(a.Path) {
				problems.add("data.attachments[%d]: %s is not in the zip", i, a.Path)
			}
		}
	}
	return problems
}

// setPrimaryKeys gives tables their custom key. It runs before links are created.
func (r *importRun) setPrimaryKeys(ctx context.Context) error {
	for _, t := range r.plan.file.Schema.Tables {
		if err := r.impSetTablePrimaryKey(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// impSetTablePrimaryKey gives one table its custom key, or logs why it keeps its default one
func (r *importRun) impSetTablePrimaryKey(ctx context.Context, t dto.BaseExportTable) error {
	if len(t.PrimaryKey) == 0 {
		return nil
	}
	if p, skipped := r.tableSkipped(t.Key); skipped {
		r.leftOutBecause(kindPrimaryKey, t.Title, "", tableCause(t.Title), p.entry)
		return nil
	}
	if r.s.primaryKeyService == nil {
		r.leftOut(kindPrimaryKey, t.Title, "", "the primary key service is not configured, so the table keeps its default key")
		return nil
	}
	ids, ok := r.impPrimaryKeyColumnIDs(t)
	if !ok {
		return nil
	}
	if _, err := r.s.primaryKeyService.Update(ctx, r.schema, r.tables[t.Key].Model.ID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: ids}); err != nil {
		if ctx.Err() != nil {
			return err
		}
		// the table keeps its default key; the base is still created
		r.leftOutErr(kindPrimaryKey, t.Title, "", err)
	}
	return nil
}

// impPrimaryKeyColumnIDs gives the ids of the columns of the key of a table; ok is false (and it is logged) when one was not created
func (r *importRun) impPrimaryKeyColumnIDs(t dto.BaseExportTable) ([]string, bool) {
	ids := make([]string, 0, len(t.PrimaryKey))
	for _, key := range t.PrimaryKey {
		if p, skipped := r.skippedFields[key]; skipped {
			// the table keeps its default key
			r.leftOutBecause(kindPrimaryKey, t.Title, "", fieldCause(p), p.entry)
			return nil, false
		}
		ids = append(ids, r.columns[key].ID.String())
	}
	return ids, true
}

// columnNames maps field keys to the column names of the new fields, to rebuild check conditions.
func (r *importRun) columnNames(t dto.BaseExportTable) map[string]string {
	names := make(map[string]string, len(t.Fields))
	for _, f := range t.Fields {
		if col, ok := r.columns[f.Key]; ok {
			names[f.Key] = col.ColumnName
		}
	}
	return names
}

// createConstraints creates the unique and check constraints after all rows exist.
func (r *importRun) createConstraints(ctx context.Context) error {
	for _, t := range r.plan.file.Schema.Tables {
		if err := r.createTableConstraints(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// createTableConstraints creates the constraints of one table
func (r *importRun) createTableConstraints(ctx context.Context, t dto.BaseExportTable) error {
	if len(t.Constraints) == 0 {
		return nil
	}
	if p, skipped := r.tableSkipped(t.Key); skipped {
		for _, c := range t.Constraints {
			r.leftOutBecause(constraintKind(c.Type), t.Title, c.Title, tableCause(t.Title), p.entry)
		}
		return nil
	}
	if r.s.constraints == nil {
		for _, c := range t.Constraints {
			r.leftOut(constraintKind(c.Type), t.Title, c.Title, "the constraint service is not configured")
		}
		return nil
	}
	names := r.columnNames(t)
	modelID := r.tables[t.Key].Model.ID.String()
	for _, c := range t.Constraints {
		if err := r.impCreateConstraint(ctx, t, c, modelID, names); err != nil {
			return err
		}
	}
	return nil
}

// impCreateConstraint creates one constraint of a table; one that cannot be made is an entry of the log
func (r *importRun) impCreateConstraint(ctx context.Context, t dto.BaseExportTable, c dto.BaseExportConstraint, modelID string, names map[string]string) error {
	if p, missing := r.constraintNeedsSkipped(c); missing {
		r.leftOutBecause(constraintKind(c.Type), t.Title, c.Title, fieldCause(p), p.entry)
		return nil
	}
	req := dto.CreateTableConstraintRequest{ModelID: modelID, Type: c.Type, Title: c.Title, CreatedBy: r.userID}
	for _, key := range c.FieldKeys {
		req.ColumnIDs = append(req.ColumnIDs, r.columns[key].ID.String())
	}
	if c.Type == "check" {
		req.CheckInput = dto.CheckInput{Category: c.Category, Condition: detokenizeCondition(c.Condition, names)}
	}
	if _, err := r.s.constraints.Create(ctx, r.schema, req); err != nil {
		if ctx.Err() != nil {
			return err
		}
		// the rule is not created; the rows and the rest of the base are kept
		r.leftOutErr(constraintKind(c.Type), t.Title, c.Title, err)
		return nil
	}
	r.constraintsCreated++
	return nil
}

// constraintNeedsSkipped finds a field that was not created among the fields (or the {field} tokens of the condition)
// a constraint uses
func (r *importRun) constraintNeedsSkipped(c dto.BaseExportConstraint) (skippedPart, bool) {
	keys := append([]string(nil), c.FieldKeys...)
	keys = append(keys, conditionKeys(c.Condition)...)
	for _, key := range keys {
		if p, skipped := r.skippedFields[key]; skipped {
			return p, true
		}
	}
	return skippedPart{}, false
}

// systemRestorer is implemented by the table service: it writes the source columns of a row as they are, without
// touching the modified time or user.
type systemRestorer interface {
	RestoreRowSystemValues(ctx context.Context, schemaName, modelID string, rowID int, values map[string]interface{}) error
}

// restoreSystemColumns writes the created / modified time and user of the file onto the new rows. The id was given
// when the row was created.
func (r *importRun) restoreSystemColumns(ctx context.Context) error {
	restorer, ok := r.s.tableService.(systemRestorer)
	if !ok {
		r.warn("source columns were not restored: the table service cannot write them")
		return nil
	}
	total, done := 0, 0
	for _, t := range r.plan.file.Schema.Tables {
		total += len(r.plan.file.Data.Tables[t.Key].Rows)
	}
	for _, t := range r.plan.file.Schema.Tables {
		if _, skipped := r.tableSkipped(t.Key); skipped {
			continue
		}
		modelID := r.tables[t.Key].Model.ID.String()
		for _, row := range r.plan.file.Data.Tables[t.Key].Rows {
			done++
			ref, imported := r.rows[row.RID]
			if !imported {
				continue // a row that was left out has nothing to restore
			}
			if err := r.impRestoreRowValues(ctx, restorer, t, modelID, row, ref.id); err != nil {
				return err
			}
			reportFraction(ctx, r.progressFrom, r.progressTo, done, total)
		}
	}
	return nil
}

// impRestoreRowValues writes the source columns of one imported row; a failure is a warning unless the time ran out
func (r *importRun) impRestoreRowValues(ctx context.Context, restorer systemRestorer, t dto.BaseExportTable, modelID string, row dto.BaseExportRow, rowID int) error {
	values := r.sourceValues(row)
	if len(values) == 0 {
		return nil
	}
	if err := restorer.RestoreRowSystemValues(ctx, r.schema, modelID, rowID, values); err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.warn("the source columns of %s of table %q were not restored: %s", r.rowLabel(t.Key, row.RID), t.Title, cleanReason(reasonOf(err)))
	}
	return nil
}

// sourceValues takes the source columns (not the id) of a row of the file, by column name
func (r *importRun) sourceValues(row dto.BaseExportRow) map[string]interface{} {
	values := map[string]interface{}{}
	for key, val := range row.Values {
		f := r.plan.fields[key]
		if !f.System || f.ColumnName == "id" || !isSourceColumn(f.ColumnName) || val == nil {
			continue
		}
		if v, ok := sourceColumnValue(f.ColumnName, val); ok {
			values[f.ColumnName] = v
		}
	}
	return values
}

// sourceColumnValue converts a source value of the file: a time is parsed (it was validated when the file was read,
// so this parses), the rest is text; ok is false for a time that does not parse
func sourceColumnValue(columnName string, val interface{}) (interface{}, bool) {
	if columnName == "created_time" || columnName == "last_modified_time" {
		return parseSourceTime(fmt.Sprint(val))
	}
	return fmt.Sprint(val), true
}
