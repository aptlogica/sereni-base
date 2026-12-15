package transfer_test

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	transfer "github.com/aptlogica/sereni-base/internal/services/transfer"
)

// the default value of the review is kept in the meta the way each type stores it
func TestApplySelectionKeepsTheDefaultValueOfTheNewType(t *testing.T) {
	file, _ := loadSelectionCases(t)
	for _, tc := range []struct {
		uidt, value string
		key         string
		want        interface{}
	}{
		{"boolean", "true", "defaultValue", true},
		{"boolean", "no", "defaultValue", false},
		{"rating", "9", "ratingDefault", 5},
		{"rating", "3", "defaultValue", 3},
		{"rating", "-2", "ratingDefault", nil}, // 0 is no default
		{"text", "abc", "defaultValue", "abc"},
	} {
		got, _, err := transfer.ApplySelection(&file, typeConfig("t_orders", map[string]dto.SbaseFieldConfig{
			"f_total": {UIDT: strPtr(tc.uidt), DefaultValue: strPtr(tc.value)}}))
		if err != nil {
			t.Fatalf("%s: %v", tc.uidt, err)
		}
		if v := fieldOf(t, got, "t_orders", "f_total").Meta[tc.key]; v != tc.want {
			t.Errorf("%s %q: %s = %#v, want %#v", tc.uidt, tc.value, tc.key, v, tc.want)
		}
	}
}
