// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package transfer_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aptlogica/sereni-base/internal/dto"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
)

// The split and the merge filter rows read straight from the table: a date is a time.Time there, the others are texts.
func TestRowFilterDateTimePhoneUser(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.FixedZone("", 0)) }
	rows := []map[string]interface{}{
		{"id": int64(1), "date": day(1, 10), "time": "09:00", "phoneNumber": "+911111111111", "user": "u1"},
		{"id": int64(2), "date": day(1, 31), "time": "13:30", "phoneNumber": "+912222222222", "user": "u2"},
		{"id": int64(3), "date": nil, "time": nil, "phoneNumber": "", "user": nil},
	}
	var columns []dto.ColumnResponse
	ids := map[string]string{}
	for _, uidt := range []string{"date", "time", "phoneNumber", "user"} {
		id := uuid.New()
		ids[uidt] = id.String()
		columns = append(columns, dto.ColumnResponse{ID: id, Title: uidt, ColumnName: uidt, UIDT: uidt})
	}
	for _, c := range []struct {
		uidt, op, value string
		want            []int64
	}{
		{"date", "range", `{"from":"2026-01-10","to":"2026-01-31"}`, []int64{1, 2}},
		{"date", "range", `{"from":"2026-01-31","to":""}`, []int64{2}},
		{"date", "range", `{"from":"2026-02-01","to":"2026-02-28"}`, nil},
		{"time", "is equal", "09:00", []int64{1}},
		{"time", "is not equal", "09:00", []int64{2, 3}},
		{"time", "before", "13:30", []int64{1}},
		{"time", "after", "09:00", []int64{2}},
		{"time", "is empty", "", []int64{3}},
		{"time", "is not empty", "", []int64{1, 2}},
		{"phoneNumber", "is equal", "+911111111111", []int64{1}},
		{"phoneNumber", "is not equal", "+911111111111", []int64{2, 3}},
		{"phoneNumber", "is empty", "", []int64{3}},
		{"phoneNumber", "is not empty", "", []int64{1, 2}},
		{"user", "is equal", "u2", []int64{2}},
		{"user", "is not equal", "u2", []int64{1, 3}},
		{"user", "is empty", "", []int64{3}},
		{"user", "is not empty", "", []int64{1, 2}},
	} {
		t.Run(c.uidt+" "+c.op+" "+c.value, func(t *testing.T) {
			f := dto.ExportTableFilter{Conditions: []dto.ExportFilterCondition{{Column: ids[c.uidt], Operator: c.op, Value: c.value}}}
			if problems := transfer.ValidateRowFilter("T", columns, f); len(problems) > 0 {
				t.Fatalf("refused: %v", problems)
			}
			var got []int64
			for _, r := range transfer.FilterRecordsByConditions(rows, columns, f) {
				got = append(got, r["id"].(int64))
			}
			if len(got) != len(c.want) {
				t.Fatalf("rows = %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("rows = %v, want %v", got, c.want)
				}
			}
		})
	}
}
