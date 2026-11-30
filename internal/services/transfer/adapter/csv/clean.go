// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package csv

import (
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
)

// cleaning is the switches a review chose for the file, or nil when it had none
func (s *tableShape) cleaning() *dto.ImportSettings {
	if s == nil {
		return nil
	}
	return s.settings
}

// withHeaderLine is the lines of the records of a file when its body has the given lines: the header's line first
func withHeaderLine(lines, body []int) []int {
	out := make([]int, 0, len(body)+1)
	if len(lines) > 0 {
		out = append(out, lines[0])
	}
	return append(out, body...)
}

// cleanRows applies the cleaning switches of a review to the rows of a file, in the order the Single import does: trim
// the cells, then leave out the rows that are blank, then the rows that repeat an earlier row. lines are the lines the
// rows came from and stay with their rows. The third result says the rows were cleaned, so the blank rows were dealt
// with here. Without switches (a file with no review) the rows are returned as they are. The rows left out are counted
// in source, for the report.
func cleanRows(body [][]string, lines []int, settings *dto.ImportSettings, source *dto.ImportSource) ([][]string, []int, bool) {
	if settings == nil {
		return body, lines, false
	}
	rows := body
	if settings.TrimSpaces {
		rows = make([][]string, len(body))
		for i, rec := range body {
			rows[i] = trimCells(rec, settings.RemoveEmptyRows)
		}
	}
	out := make([][]string, 0, len(rows))
	outLines := make([]int, 0, len(rows))
	seen := map[string]bool{}
	for i, rec := range rows {
		if settings.RemoveEmptyRows && allEmpty(rec) {
			source.EmptyRows++
			continue
		}
		if settings.RemoveDuplicateRecords {
			sig := exactSignature(rec)
			if seen[sig] {
				source.DuplicateRows++
				continue
			}
			seen[sig] = true
		}
		out = append(out, rec)
		outLines = append(outLines, lines[i])
	}
	return out, outLines, true
}

// trimCells trims every cell, as the Single import does; with collapse (its "remove empty rows" switch does this there
// too) runs of spaces inside a cell become one space
func trimCells(rec []string, collapse bool) []string {
	out := make([]string, len(rec))
	for i, cell := range rec {
		cell = strings.TrimSpace(cell)
		if collapse {
			cell = strings.Join(strings.Fields(cell), " ")
		}
		out[i] = cell
	}
	return out
}

// allEmpty reports whether every cell of a row is the empty text (a cell of spaces is not empty unless it was trimmed)
func allEmpty(rec []string) bool {
	for _, cell := range rec {
		if cell != "" {
			return false
		}
	}
	return true
}

// exactSignature identifies a row by its cells as they are, to find a row that repeats an earlier one
func exactSignature(rec []string) string {
	return strings.Join(rec, "\x1f")
}
