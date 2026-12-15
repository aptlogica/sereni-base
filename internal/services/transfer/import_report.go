// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/sbase"
)

// skippedRow is a row an import left out, and why
type skippedRow struct {
	table  dto.BaseExportTable
	rid    string
	reason string
	cells  map[string]interface{}
	// src is where the row was in its file, for a row the reader left out (it has no rid in the model); otherwise the
	// source is found by rid
	src *dto.ImportRowSource
}

// rejectedRows are the rows the reader of the file left out because a cell did not fit the type chosen for its column;
// they are described like the rows the database refused
func (r *importRun) rejectedRows() []skippedRow {
	if r.source == nil {
		return nil
	}
	out := make([]skippedRow, 0, len(r.source.Rejected))
	for i := range r.source.Rejected {
		rej := r.source.Rejected[i]
		src := rej.ImportRowSource
		out = append(out, skippedRow{table: dto.BaseExportTable{Title: rej.Table}, reason: rej.Reason, src: &src})
	}
	return out
}

// everySkipped is the rows left out of the import for any reason: the reader's first, then the database's
func (r *importRun) everySkipped() []skippedRow {
	return append(r.rejectedRows(), r.skipped...)
}

// skipRow records a row the import leaves out and deletes the files that were uploaded for it, so a skipped row
// leaves nothing behind
func (r *importRun) skipRow(ctx context.Context, t dto.BaseExportTable, row dto.BaseExportRow, cause error, assetIDs []string) {
	r.skipped = append(r.skipped, skippedRow{table: t, rid: row.RID, reason: reasonOf(cause), cells: row.Values})
	if r.skippedAt == nil {
		r.skippedAt = map[string]int{}
	}
	r.skippedAt[row.RID] = len(r.skipped)
	if len(assetIDs) == 0 {
		return
	}
	gone := map[string]bool{}
	for _, id := range assetIDs {
		if err := r.s.assets.DeleteAsset(context.WithoutCancel(ctx), id, r.schema); err == nil {
			gone[id] = true
		}
	}
	kept := r.assetIDs[:0]
	for _, id := range r.assetIDs {
		if !gone[id] {
			kept = append(kept, id)
		}
	}
	r.assetIDs = kept
}

// reasonOf says why a row was refused, in the words of the database when it gave a reason
func reasonOf(err error) string {
	var detailed *app_errors.DetailedError
	if errors.As(err, &detailed) && strings.TrimSpace(detailed.Message) != "" {
		return detailed.Message
	}
	if errors.Is(err, app_errors.DatabaseError) {
		return "the database refused the row"
	}
	return err.Error()
}

// finishReport counts what was left out and writes the error log. The log is written for any import that left rows
// out, has warnings or has errors, and is empty otherwise.
func (r *importRun) finishReport() {
	r.recordDroppedValues()
	// the figures are what was really created
	r.result.Tables = len(r.tables)
	r.result.Views = r.viewsCreated
	r.result.Constraints = r.constraintsCreated
	r.result.Fields = 0
	for _, t := range r.plan.file.Schema.Tables {
		for _, f := range t.Fields {
			if _, made := r.columns[f.Key]; made && !f.System {
				r.result.Fields++
			}
		}
	}
	if r.includeData {
		r.result.Rows = len(r.rows)
	}
	rejected := len(r.rejectedRows())
	r.result.SkippedRows = rejected + len(r.skipped)
	if r.source != nil {
		r.result.EmptyRows = r.source.EmptyRows
		r.result.DuplicateRows = r.source.DuplicateRows
	} else {
		// a Sereni Base file: the counts of the review's cleaning
		r.result.EmptyRows = r.plan.file.EmptyRows
		r.result.DuplicateRows = r.plan.file.DuplicateRows
	}
	if rejected > 0 {
		r.warn("%d row(s) were not imported because a value did not fit the type chosen for its column; the error log says which and why", rejected)
	}
	if len(r.skipped) > 0 {
		r.warn("%d row(s) were not imported because the database refused them; the error log says which and why", len(r.skipped))
	}
	r.result.NotImported = len(r.entries)
	r.result.TimedOut = r.timedOut
	r.result.ErrorLog = r.errorLog()
}

// errorLog is the text of the report: a header (format, file, base), a summary, the warnings, the errors (what was not
// created and why), then each row that was left out with its file, line, reason and cells, then the raw rows. The rows
// part has the form of the log of the import of a table from a CSV. It is empty when nothing was left out and there is no
// warning: blank and repeated rows alone are only counted, they are not an error. Nothing is cut: every entry is written.
func (r *importRun) errorLog() string {
	skipped := r.everySkipped()
	if len(skipped) == 0 && len(r.result.Warnings) == 0 && len(r.entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Import Issues Report\n")
	b.WriteString(fmt.Sprintf("Generated: %s\n", time.Now().Format(time.RFC3339)))
	writeLogHeader(&b, r.format, r.fileName, r.result.Title)
	if r.timedOut {
		b.WriteString("Result: completed with issues (the import timed out; the base is partial)\n")
	} else {
		b.WriteString("Result: completed with issues\n")
	}
	b.WriteString(strings.Repeat("=", 100) + "\n\n")
	b.WriteString("SUMMARY:\n")
	b.WriteString(fmt.Sprintf("Total Error Rows: %d\n", len(skipped)))
	b.WriteString(fmt.Sprintf("Total Empty Rows: %d\n", r.result.EmptyRows))
	b.WriteString(fmt.Sprintf("Total Duplicate Rows: %d\n", r.result.DuplicateRows))
	b.WriteString(fmt.Sprintf("Tables: %d   Fields: %d   Rows imported: %d\n", r.result.Tables, r.result.Fields, r.result.Rows))
	if len(r.entries) > 0 {
		b.WriteString(fmt.Sprintf("Errors: %d (%s)\n", len(r.entries), r.entriesSummary()))
	} else {
		b.WriteString("Errors: 0\n")
	}
	b.WriteString(fmt.Sprintf("Warnings: %d\n", len(r.result.Warnings)))
	b.WriteString(strings.Repeat("-", 100) + "\n\n")

	if len(r.result.Warnings) > 0 {
		b.WriteString("WARNINGS:\n")
		for _, w := range r.result.Warnings {
			b.WriteString("- " + w + "\n")
		}
		b.WriteString("\n")
	}

	r.writeErrors(&b)

	if len(skipped) > 0 {
		r.writeSkippedRows(&b, skipped)
	}
	return b.String()
}

// entriesText is the ERRORS section alone, for the log of an import that failed after some errors were recorded
func (r *importRun) entriesText() string {
	var b strings.Builder
	r.writeErrors(&b)
	return b.String()
}

// sbaseFileName is the name of the file the rows of a Sereni Base import were read from: the base file of a zip, or the
// uploaded file itself
func (r *importRun) sbaseFileName() string {
	if r.fileName == "" || strings.HasSuffix(strings.ToLower(r.fileName), ".zip") {
		return sbase.BaseFileInZip
	}
	return r.fileName
}

// sourceOfSkipped says where a row that was left out was in its file. The CSV, Excel and JSON readers know it (file, line,
// header and cells). A Sereni Base file has no lines, so its place is the position of the row in the rows of its table, and
// the cells are the values of the fields of the table in their order: one cell for each field, empty ones included.
func (r *importRun) sourceOfSkipped(s skippedRow) (src dto.ImportRowSource, positional bool) {
	if s.src != nil {
		return *s.src, false
	}
	if known, ok := rowSourceOf(r.source, s.rid); ok {
		return known, false
	}
	src = dto.ImportRowSource{File: r.sbaseFileName(), Table: s.table.Title, Line: r.positionsOf(s.table.Key)[s.rid]}
	for _, f := range sortedFields(s.table.Fields) {
		if f.System {
			continue
		}
		src.Headers = append(src.Headers, f.Title)
		src.Cells = append(src.Cells, r.cellText(f, s.cells[f.Key]))
	}
	return src, true
}

// cellText is the value of a cell as text: a list (links, attachments, several choices) is its items joined with "; ", an
// attachment is shown by its file name
func (r *importRun) cellText(f dto.BaseExportField, v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []interface{}:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			parts = append(parts, r.cellText(f, item))
		}
		return strings.Join(parts, "; ")
	case map[string]interface{}:
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(raw)
	}
	return fmt.Sprint(v)
}

// writeSkippedRows writes the rows that were left out, and then the same rows as they were in the files
func (r *importRun) writeSkippedRows(b *strings.Builder, skipped []skippedRow) {
	b.WriteString("ROW ERRORS (rows that could not be imported, and why):\n\n")
	var raw strings.Builder
	var lastHeader string
	sbaseRows := false
	for i, s := range skipped {
		src, positional := r.sourceOfSkipped(s)
		known := src.File != ""
		where := fmt.Sprintf("table %q", s.table.Title)
		cells := cellsOf(s)
		if known {
			where, cells = auxSkippedPlace(src, positional)
			sbaseRows = sbaseRows || positional
		}
		b.WriteString(fmt.Sprintf("[Row error %d] %s\n", i+1, where))
		b.WriteString(fmt.Sprintf("Reason: %s\n", s.reason))
		b.WriteString(fmt.Sprintf("Row Data: %s\n\n", strings.Join(cells, " | ")))
		if known && len(src.Headers) > 0 {
			auxWriteRawRow(&raw, &lastHeader, src, positional)
		}
	}
	if raw.Len() > 0 {
		b.WriteString(strings.Repeat("-", 100) + "\n")
		if sbaseRows {
			b.WriteString("RAW CSV DATA (the rows that were not imported; link and attachment cells are shown as text, so importing these rows from a CSV does not restore links or files):\n")
		} else {
			b.WriteString("RAW CSV DATA (the rows that were not imported, as they were in the files):\n")
		}
		b.WriteString(raw.String())
	}
}

// auxSkippedPlace describes where a skipped row was in its file, and the cells it had there.
func auxSkippedPlace(src dto.ImportRowSource, positional bool) (string, []string) {
	place := "line"
	if positional {
		place = "row"
	}
	return fmt.Sprintf("%s, %s %d (table %q)", src.File, place, src.Line, src.Table), src.Cells
}

// auxWriteRawRow adds a skipped row to the raw data, with its header when the file or table changed.
func auxWriteRawRow(raw *strings.Builder, lastHeader *string, src dto.ImportRowSource, positional bool) {
	header := src.File + "\n" + src.Table + "\n" + strings.Join(escapeCells(src.Headers), ",")
	if header != *lastHeader {
		name := src.File
		if positional {
			name = src.Table
		}
		raw.WriteString("\n# " + name + "\n" + strings.Join(escapeCells(src.Headers), ",") + "\n")
		*lastHeader = header
	}
	raw.WriteString(strings.Join(escapeCells(src.Cells), ",") + "\n")
}

// formatLabel is the name of an import format in a log
func formatLabel(format string) string {
	switch format {
	case "csv":
		return "CSV"
	case "xlsx":
		return "Excel"
	case "json":
		return "JSON"
	case "", "sbase":
		return "Sereni Base"
	}
	return format
}

// writeLogHeader writes the lines that say what was imported: the format, the file and the base. A line of which
// nothing is known is left out.
func writeLogHeader(b *strings.Builder, format, fileName, baseTitle string) {
	line := "Format: " + formatLabel(format)
	if fileName != "" {
		line += "      File: " + fileName
	}
	b.WriteString(line + "\n")
	if baseTitle != "" {
		b.WriteString("Base: " + baseTitle + "\n")
	}
}

// rowSource finds where a row came from; a nil source knows nothing
func rowSourceOf(src *dto.ImportSource, rid string) (dto.ImportRowSource, bool) {
	if src == nil {
		return dto.ImportRowSource{}, false
	}
	row, ok := src.Rows[rid]
	return row, ok
}

// cellsOf is the values of a row by field key, for a row that has no source line
func cellsOf(s skippedRow) []string {
	var out []string
	for _, f := range s.table.Fields {
		if v, ok := s.cells[f.Key]; ok {
			out = append(out, fmt.Sprint(v))
		}
	}
	return out
}

// escapeCells quotes the cells that need it, so a line of them is a line of a CSV
func escapeCells(cells []string) []string {
	out := make([]string, len(cells))
	for i, c := range cells {
		if strings.ContainsAny(c, ",\"\n\r") {
			c = "\"" + strings.ReplaceAll(c, "\"", "\"\"") + "\""
		}
		out[i] = c
	}
	return out
}
