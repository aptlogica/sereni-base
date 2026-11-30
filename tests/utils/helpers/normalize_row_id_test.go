package tests

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/utils/helpers"
	"github.com/stretchr/testify/assert"
)

// A row key is checked against the table's key columns where it is used, so any non-empty value passes here:
// uuids, numbers, text and the encoded form of a composite key.
func TestNormalizeRowID(t *testing.T) {
	valid := map[string]string{
		"uuid":            "0190f1a2-7b3c-7d4e-8f50-123456789abc",
		"upper case uuid": "0190F1A2-7B3C-7D4E-8F50-123456789ABC",
		"number":          "42",
		"text":            "HR-2024",
		"text with space": "New York",
		"composite":       "k1.WyJIUiIsIjIwMjQiXQ",
		"letters":         "abc",
		"negative":        "-1",
	}
	for name, in := range valid {
		t.Run("valid/"+name, func(t *testing.T) {
			got, ok := helpers.NormalizeRowID(in)
			assert.True(t, ok, in)
			assert.Equal(t, in, got, "the value is kept as it is")
		})
	}

	t.Run("surrounding spaces are removed", func(t *testing.T) {
		got, ok := helpers.NormalizeRowID("  42 ")
		assert.True(t, ok)
		assert.Equal(t, "42", got)
	})

	for name, in := range map[string]string{"empty": "", "blank": "   "} {
		t.Run("invalid/"+name, func(t *testing.T) {
			got, ok := helpers.NormalizeRowID(in)
			assert.False(t, ok)
			assert.Equal(t, "", got)
		})
	}
}
