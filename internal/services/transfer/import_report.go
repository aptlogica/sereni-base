// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
)

// maxLoggedRows is how many skipped rows the error log describes; the rest are only counted
const maxLoggedRows = 1000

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
func (r *importRun) skipRow(t dto.BaseExportTable, row dto.BaseExportRow, cause error, assetIDs []string) {
	r.skipped = append(r.skipped, skippedRow{table: t, rid: row.RID, reason: reasonOf(cause), cells: row.Values})
	if len(assetIDs) == 0 {
		return
	}
	gone := map[string]bool{}
	for _, id := range assetIDs {
		if err := r.s.assets.DeleteAsset(context.WithoutCancel(r.ctx), id, r.schema); err == nil {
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

// finishReport counts what was left out and writes the error log. The counts are only for an import that skips
// failed rows; the log is written for any import that left rows out or has warnings, and is empty otherwise.
func (r *importRun) finishReport() {
	if r.skipFailed {
		rejected := len(r.rejectedRows())
		r.result.SkippedRows = rejected + len(r.skipped)
		// the rows the reader left out were never in the model, so only the database's are taken off the count
		r.result.Rows -= len(r.skipped)
		if r.source != nil {
			r.result.EmptyRows = r.source.EmptyRows
			r.result.DuplicateRows = r.source.DuplicateRows
		}
		if rejected > 0 {
			r.warn("%d row(s) were not imported because a value did not fit the type chosen for its column; the error log says which and why", rejected)
		}
		if len(r.skipped) > 0 {
			r.warn("%d row(s) were not imported because the database refused them; the error log says which and why", len(r.skipped))
		}
	}
	r.result.NotImported = len(r.leftOutItems)
	r.result.ErrorLog = r.errorLog()
}

// errorLog is the text of the report: a header (format, file, base), a summary, the warnings, then each row that was
// left out with its file, line, reason and cells, then the raw rows. The rows part has the form of the log of the
// import of a table from a CSV. It is empty when no row was left out and there is no warning: blank and repeated
// rows alone are only counted, they are not an error.
func (r *importRun) errorLog() string {
	skipped := r.everySkipped()
	if len(skipped) == 0 && len(r.result.Warnings) == 0 && len(r.leftOutItems) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Import Issues Report\n")
	b.WriteString(fmt.Sprintf("Generated: %s\n", time.Now().Format(time.RFC3339)))
	writeLogHeader(&b, r.format, r.fileName, r.result.Title)
	b.WriteString("Result: completed with issues\n")
	b.WriteString(strings.Repeat("=", 100) + "\n\n")
	b.WriteString("SUMMARY:\n")
	b.WriteString(fmt.Sprintf("Total Error Rows: %d\n", len(skipped)))
	b.WriteString(fmt.Sprintf("Total Empty Rows: %d\n", r.result.EmptyRows))
	b.WriteString(fmt.Sprintf("Total Duplicate Rows: %d\n", r.result.DuplicateRows))
	b.WriteString(fmt.Sprintf("Tables: %d   Fields: %d   Rows imported: %d\n", r.result.Tables, r.result.Fields, r.result.Rows))
	if len(r.leftOutItems) > 0 {
		b.WriteString(fmt.Sprintf("Items not imported (errors): %d (%s)\n", len(r.leftOutItems), r.leftOutSummary()))
	} else {
		b.WriteString("Items not imported (errors): 0\n")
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

	r.writeLeftOut(&b)

	if len(skipped) > 0 {
		r.writeSkippedRows(&b, skipped)
	}
	return capLog(b.String())
}

// writeSkippedRows writes the rows that were left out, and then the same rows as they were in the files
func (r *importRun) writeSkippedRows(b *strings.Builder, skipped []skippedRow) {
	b.WriteString("ROWS NOT IMPORTED (a value did not fit its column type, or the database refused the row):\n\n")
	logged := skipped
	if len(logged) > maxLoggedRows {
		logged = logged[:maxLoggedRows]
	}
	var raw strings.Builder
	var lastHeader string
	for i, s := range logged {
		src, known := rowSourceOf(r.source, s.rid)
		if s.src != nil {
			src, known = *s.src, true
		}
		where := fmt.Sprintf("table %q", s.table.Title)
		cells := cellsOf(s)
		if known {
			where = fmt.Sprintf("%s, line %d (table %q)", src.File, src.Line, src.Table)
			cells = src.Cells
		}
		b.WriteString(fmt.Sprintf("[Error %d] %s\n", i+1, where))
		b.WriteString(fmt.Sprintf("Reason: %s\n", s.reason))
		b.WriteString(fmt.Sprintf("Row Data: %s\n\n", strings.Join(cells, " | ")))
		if known {
			if header := src.File + "\n" + strings.Join(escapeCells(src.Headers), ","); header != lastHeader {
				raw.WriteString("\n# " + src.File + "\n" + strings.Join(escapeCells(src.Headers), ",") + "\n")
				lastHeader = header
			}
			raw.WriteString(strings.Join(escapeCells(src.Cells), ",") + "\n")
		}
	}
	if len(skipped) > len(logged) {
		b.WriteString(fmt.Sprintf("... and %d more rows that are not listed.\n\n", len(skipped)-len(logged)))
	}
	if raw.Len() > 0 {
		b.WriteString(strings.Repeat("-", 100) + "\n")
		b.WriteString("RAW CSV DATA (the rows that were not imported, as they were in the files):\n")
		b.WriteString(raw.String())
	}
}

// maxLogBytes caps the text of a log; a log that is longer is cut and says so on its last line
const maxLogBytes = 1 << 20

// capLog cuts a log that is over maxLogBytes (on a line end) and adds a last line that says it was cut
func capLog(text string) string {
	if len(text) <= maxLogBytes {
		return text
	}
	cut := text[:maxLogBytes]
	if i := strings.LastIndex(cut, "\n"); i > 0 {
		cut = cut[:i+1]
	}
	return cut + "... the log was cut here because it is too long.\n"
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
