// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
)

var dbNameUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

// MaxColumnTitleLength is the most letters, digits and spaces a plain title can have: what is left of the database
// limit once the suffix slugify adds is taken out. Symbols in a title don't count, as slugify drops them.
const MaxColumnTitleLength = MaxDBNameLength - dbNameSuffixLength

// ValidateColumnTitle refuses a title that is empty, or whose database name (made by slugify) would be longer than
// Postgres allows. Without this the column is refused by the database and the user only sees "database error".
// The error wraps app_errors.ColumnTitleInvalid; what follows its text is the message to show.
func ValidateColumnTitle(title string) error {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return fmt.Errorf("%w: Column title is required", app_errors.ColumnTitleInvalid)
	}
	length := len(slugBase(trimmed)) + dbNameSuffixLength
	if length > MaxDBNameLength {
		return fmt.Errorf("%w: Column title %q is too long: its database name would be %d characters and the limit is %d (letters, digits and spaces count, symbols don't; at most %d). Shorten it by at least %d characters",
			app_errors.ColumnTitleInvalid, shortColumnTitle(trimmed), length, MaxDBNameLength, MaxColumnTitleLength, length-MaxDBNameLength)
	}
	return nil
}

func shortColumnTitle(title string) string {
	if utf8.RuneCountInString(title) <= 40 {
		return title
	}
	return string([]rune(title)[:40]) + "…"
}
