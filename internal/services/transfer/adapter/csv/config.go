// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package csv

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/datetext"
)

// tableShape is what the review chose for one file, after the columns that were left out have been dropped: for each
// remaining column the type to use instead of the detected one (nil keeps the detected one) and the settings of its field
type tableShape struct {
	types []*columnType
	metas []map[string]interface{}
	// settings are the cleaning switches the review chose for the file; nil keeps the way a file is read without a review
	settings *dto.ImportSettings
}

// supportedConfigTypes are the field types a review can choose, the ones the Single CSV review offers
var supportedConfigTypes = []string{"text", "longText", "number", "decimal", "boolean", "currency", "percent", "year", "email", "phoneNumber", "url", "rating", "json", "date", "datetime", "time", "attachment"}

// checkConfigFiles refuses a config that names a file that is not among the table files of the upload (by the name of
// the file in the zip), so a typo is reported instead of silently importing the file whole
func checkConfigFiles(cfg *dto.CSVImportConfig, tableFiles []string) error {
	if cfg == nil {
		return nil
	}
	have := map[string]bool{}
	for _, n := range tableFiles {
		have[n] = true
	}
	for name := range cfg.Tables {
		if !have[name] {
			return fmt.Errorf("the settings name %s, which is not one of the files", name)
		}
	}
	return nil
}

// shapeTable applies the columns chosen for one file to its records (header first): the columns that are not listed are
// dropped, the others keep the order they have in the file, a listed title replaces the header, and a listed type is
// used instead of the detected one. A column that is not in the file, a type that is not supported, or no column at
// all is an error that names the file.
func shapeTable(file string, records [][]string, cfg dto.CSVTableConfig) ([][]string, *tableShape, error) {
	if len(cfg.Columns) == 0 {
		return nil, nil, fmt.Errorf("%s: choose at least one column to import", file)
	}
	if len(records) == 0 {
		return nil, nil, fmt.Errorf("%s has no columns", file)
	}
	header := records[0]

	taken, byIndex, err := matchColumns(file, header, cfg.Columns)
	if err != nil {
		return nil, nil, err
	}

	var keep []int
	for i := range header {
		if taken[i] {
			keep = append(keep, i)
		}
	}

	projected := projectRecords(records, keep)
	shape, err := applyColumns(file, projected[0], keep, byIndex)
	if err != nil {
		return nil, nil, err
	}
	shape.settings = cfg.Settings
	return projected, shape, nil
}

// matchColumns finds the column of the file for each listed column: it takes the first column with that name that no
// other listed column has taken. It returns which columns of the file are taken and the setting of each.
func matchColumns(file string, header []string, columns []dto.ColumnConfig) ([]bool, map[int]dto.ColumnConfig, error) {
	taken := make([]bool, len(header))
	byIndex := map[int]dto.ColumnConfig{}
	for _, col := range columns {
		idx := firstFreeColumn(header, taken, col.ColumnName)
		if idx < 0 {
			return nil, nil, fmt.Errorf("%s has no column %q", file, col.ColumnName)
		}
		taken[idx] = true
		byIndex[idx] = col
	}
	return taken, byIndex, nil
}

// firstFreeColumn is the index of the first column called name that is not taken, or -1
func firstFreeColumn(header []string, taken []bool, name string) int {
	for i, h := range header {
		if !taken[i] && strings.TrimSpace(h) == strings.TrimSpace(name) {
			return i
		}
	}
	return -1
}

// projectRecords keeps only the columns at the given indexes of every record
func projectRecords(records [][]string, keep []int) [][]string {
	projected := make([][]string, len(records))
	for r, rec := range records {
		row := make([]string, len(keep))
		for k, i := range keep {
			if i < len(rec) {
				row[k] = rec[i]
			}
		}
		projected[r] = row
	}
	return projected
}

// applyColumns sets the title in the header and the type and settings in the shape for each kept column
func applyColumns(file string, header []string, keep []int, byIndex map[int]dto.ColumnConfig) (*tableShape, error) {
	shape := &tableShape{types: make([]*columnType, len(keep)), metas: make([]map[string]interface{}, len(keep))}
	for k, i := range keep {
		col := byIndex[i]
		if title := strings.TrimSpace(col.Title); title != "" {
			header[k] = title
		}
		t, ok := columnTypeFor(col.UIDT)
		if !ok {
			return nil, fmt.Errorf("%s: the type %q of column %q is not supported (use one of %s)", file, col.UIDT, col.ColumnName, strings.Join(supportedConfigTypes, ", "))
		}
		shape.types[k] = &t
		shape.metas[k] = col.Meta
	}
	return shape, nil
}

// rowProblems lists what is wrong with the cells of a row, for the columns that have a type chosen in a review. The
// wording is that of the Single CSV import: "Column 'Quantity' [number]: Invalid number format '12.5' - ...".
func rowProblems(rec []string, cols columnSet, header []string, refs *attachmentIndex) []string {
	var out []string
	for c := range cols.keys {
		t := cols.types[c]
		if t.problem == nil && t.refProblem == nil {
			continue
		}
		cell := rec[c]
		if cols.trim {
			cell = strings.TrimSpace(cell)
		}
		if cell == "" {
			continue
		}
		p := ""
		if t.problem != nil {
			p = t.problem(cell)
		}
		if p == "" && t.refProblem != nil {
			p = t.refProblem(cell, refs)
		}
		if p != "" {
			out = append(out, fmt.Sprintf("Column '%s' [%s]: %s", cols.titles[c], t.uidt, p))
		}
	}
	return out
}

// textColumn is a type that holds any text
func textColumn(uidt string) columnType {
	return columnType{uidt: uidt, convert: func(cell string, _ *attachmentIndex) (interface{}, bool) { return cell, cell != "" }}
}

// emailColumn is a text type whose cell must contain an @, as the Single import checks it (and nothing more)
func emailColumn(uidt string) columnType {
	col := textColumn(uidt)
	col.problem = func(cell string) string {
		if !strings.Contains(cell, "@") {
			return fmt.Sprintf("Column type 'email' expects valid email format, got '%s'", cell)
		}
		return ""
	}
	return col
}

// numberColumn is a type read from a number: parse reads the cell and says why it cannot, or "" when it can
func numberColumn(uidt string, parse func(cell string) (float64, string)) columnType {
	return columnType{
		uidt: uidt,
		convert: func(cell string, _ *attachmentIndex) (interface{}, bool) {
			f, problem := parse(cell)
			return f, problem == ""
		},
		problem: func(cell string) string { _, p := parse(cell); return p },
	}
}

// columnTypeFor is the type of a field type chosen in a review, with the way to read a cell. These are the types the
// Single CSV review offers; the names are the field types that review sends. A cell that cannot be read as the type is
// a problem: the row is not imported and the report says which cell and why, as the Single import does.
func columnTypeFor(uidt string) (columnType, bool) {
	switch uidt {
	case "text", "longText", "phoneNumber", "url", "json":
		return textColumn(uidt), true
	case "email":
		return emailColumn(uidt), true
	case "number":
		return numberColumn(uidt, parseIntegerCell), true
	case "decimal":
		return numberColumn(uidt, parseDecimalCell), true
	case "currency":
		return numberColumn(uidt, symbolNumber("$€£¥₹ ,")), true
	case "percent":
		return numberColumn(uidt, symbolNumber("% ,")), true
	case "year":
		return numberColumn(uidt, parseYearCell), true
	case "rating":
		return numberColumn(uidt, parseRatingCell), true
	case "boolean":
		return booleanColumn(uidt), true
	case "date":
		return dateColumn(uidt, "a date like 2026-12-31", datetext.Date), true
	case "datetime":
		return dateColumn(uidt, "a date and time like 2026-12-31 18:30", datetext.DateTime), true
	case "time":
		return dateColumn(uidt, "a time like 18:30 or 18:30:00", datetext.Time), true
	case "attachment":
		return attachmentConfigColumn(), true
	}
	return columnType{}, false
}

// dateColumn is a date, a date and time, or a time of day: the cell is read by datetext and stored in its one form
func dateColumn(uidt, expects string, read func(string) (string, bool)) columnType {
	return columnType{
		uidt: uidt,
		convert: func(cell string, _ *attachmentIndex) (interface{}, bool) {
			out, ok := read(cell)
			return out, ok
		},
		problem: func(cell string) string {
			if _, ok := read(cell); ok {
				return ""
			}
			return fmt.Sprintf("Column type '%s' expects %s, got '%s'", uidt, expects, cell)
		},
	}
}

// parseIntegerCell reads a whole number that fits the database integer
func parseIntegerCell(cell string) (float64, string) {
	if strings.Contains(cell, ".") {
		return 0, fmt.Sprintf("Invalid number format '%s' - integer field cannot contain decimal point", cell)
	}
	n, err := strconv.ParseInt(cell, 10, 64)
	if err != nil {
		return 0, fmt.Sprintf("Invalid number format '%s' - cannot parse as integer", cell)
	}
	if n > math.MaxInt32 || n < math.MinInt32 {
		return 0, fmt.Sprintf("Value %s is out of range for integer type (must be between %d and %d)", cell, math.MinInt32, math.MaxInt32)
	}
	return float64(n), ""
}

// parseDecimalCell reads a decimal number
func parseDecimalCell(cell string) (float64, string) {
	f, err := strconv.ParseFloat(cell, 64)
	if err != nil {
		return 0, fmt.Sprintf("Invalid decimal format '%s' - must be a valid floating point number", cell)
	}
	return f, ""
}

// parseYearCell reads a four digit year
func parseYearCell(cell string) (float64, string) {
	year := strings.TrimSpace(cell)
	n, err := strconv.ParseInt(year, 10, 32)
	if err != nil || len(year) != 4 {
		return 0, fmt.Sprintf("Invalid year format '%s' - must be a four digit year", cell)
	}
	return float64(n), ""
}

// parseRatingCell reads a whole number from 0 to 5
func parseRatingCell(cell string) (float64, string) {
	n, err := strconv.ParseInt(strings.TrimSpace(cell), 10, 32)
	if err != nil || n < 0 || n > 5 {
		return 0, fmt.Sprintf("Invalid rating '%s' - must be a whole number from 0 to 5", cell)
	}
	return float64(n), ""
}

// booleanColumn is a type read from true, 1 or yes (false, 0 and no are false); any other cell is a problem, as the
// Single import says, instead of being saved as false
func booleanColumn(uidt string) columnType {
	return columnType{
		uidt: uidt,
		convert: func(cell string, _ *attachmentIndex) (interface{}, bool) {
			switch strings.ToLower(cell) {
			case "true", "1", "yes":
				return true, true
			}
			return false, true
		},
		problem: func(cell string) string {
			switch strings.ToLower(cell) {
			case "true", "false", "1", "0", "yes", "no":
				return ""
			}
			return fmt.Sprintf("Column type 'boolean' expects true/false/yes/no/1/0, got '%s'", cell)
		},
	}
}

// symbolNumber reads a number that may carry symbols (a currency sign, a percent sign, thousands separators)
func symbolNumber(symbols string) func(cell string) (float64, string) {
	return func(cell string) (float64, string) {
		clean := strings.Map(func(r rune) rune {
			if strings.ContainsRune(symbols, r) {
				return -1
			}
			return r
		}, cell)
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			return 0, fmt.Sprintf("Invalid number format '%s' - must be a number", cell)
		}
		return f, ""
	}
}

// attachmentConfigColumn is the attachment type chosen in a review of a zip: the cell names files of the zip's attachments/
// folder. A file that is not there makes the row left out, with the reason in the error log, instead of the file being
// silently dropped from the cell.
func attachmentConfigColumn() columnType {
	col := attachmentColumnType()
	col.refProblem = func(cell string, refs *attachmentIndex) string {
		if refs == nil {
			return fmt.Sprintf("'%s' is not a file in the attachments folder of the zip", cell)
		}
		for _, p := range splitCell(cell) {
			if !refs.isFilePath(p) {
				return fmt.Sprintf("'%s' is not a file in the attachments folder of the zip", p)
			}
		}
		return ""
	}
	return col
}
