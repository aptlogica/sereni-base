// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package datetext reads the text of a date, a date and time, or a time of day, and writes it in the one form the fields
// store. The review of a CSV, Excel, JSON or Sereni Base import uses it to check a cell that was given the Date, DateTime
// or Time type, so that all of them accept the same text.
package datetext

import (
	"strings"
	"time"
)

const isoDateLayout = "2006-01-02"

// dateLayouts are the dates that are read. A date with a day and a month is read day first (02/01/2026 is 2 January),
// as the import of a table is.
var dateLayouts = []string{isoDateLayout, "2006/01/02", "02-01-2006", "02/01/2006"}

// dateTimeLayouts are the dates with a time that are read; a time with no zone is a time in UTC
var dateTimeLayouts = []string{
	time.RFC3339Nano, isoDateLayout + "T15:04:05.999999999", isoDateLayout + " 15:04:05.999999999",
	isoDateLayout + "T15:04", isoDateLayout + " 15:04", isoDateLayout + "T15:04:05Z0700", isoDateLayout + "T15:04:05.999999999Z0700",
}

// timeLayouts are the times of day that are read
var timeLayouts = []string{"15:04:05.999999999", "15:04", "3:04PM", "3:04 PM", "3:04:05PM", "3:04:05 PM"}

// Date reads a date and returns it as YYYY-MM-DD. A date with a time is read as its date.
func Date(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(isoDateLayout), true
		}
	}
	if t, ok := parseDateTime(s); ok {
		return t.Format("2006-01-02"), true
	}
	return "", false
}

// DateTime reads a date and time and returns it as UTC in RFC 3339 form. A date with no time is midnight.
func DateTime(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if t, ok := parseDateTime(s); ok {
		return t.UTC().Format(time.RFC3339), true
	}
	if d, ok := Date(s); ok {
		return d + "T00:00:00Z", true
	}
	return "", false
}

// Time reads a time of day and returns it as HH:MM:SS.
func Time(s string) (string, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("15:04:05"), true
		}
	}
	return "", false
}

func parseDateTime(s string) (time.Time, bool) {
	for _, layout := range dateTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
