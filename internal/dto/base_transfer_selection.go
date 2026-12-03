// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

// SbaseImportConfig is what the review of a Sereni Base import chose, by the keys of the file. A table or field that is
// not named is imported as it is in the file.
type SbaseImportConfig struct {
	Tables map[string]SbaseTableConfig `json:"tables"`
	// SkipFailedRows makes a row with a value that does not fit the type the review gave a field a skipped row (it goes to the
	// error log) instead of stopping the import. The other formats always skip.
	SkipFailedRows bool `json:"skip_failed_rows,omitempty"`
}

// SbaseTableConfig is the choice for one table: leave it out (Include false), give it another title, and choose its fields
type SbaseTableConfig struct {
	Include *bool                       `json:"include,omitempty"`
	Title   *string                     `json:"title,omitempty"`
	Fields  map[string]SbaseFieldConfig `json:"fields,omitempty"`
	// Settings are the cleaning switches for the rows of this table (the same three as the CSV review): remove duplicate
	// records, trim extra spaces and remove empty rows. They look at the fields that are imported only. Nil leaves the rows as they are.
	Settings *ImportSettings `json:"settings,omitempty"`
}

// SbaseFieldConfig is the choice for one field: leave it out (Include false), give it another title or another type,
// or a default value (the column default of the new field, as in the other imports)
type SbaseFieldConfig struct {
	Include *bool   `json:"include,omitempty"`
	Title   *string `json:"title,omitempty"`
	// UIDT is the field type to create instead of the type of the file: one of the types of the other reviews
	UIDT *string `json:"uidt,omitempty"`
	// DefaultValue is the default of the column; ignored for a type that has none (links, lookups, formulas, attachments)
	DefaultValue *string `json:"default_value,omitempty"`
}
