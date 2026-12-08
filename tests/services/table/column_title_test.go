package table_test

import (
	"errors"
	"strings"
	"testing"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	services "github.com/aptlogica/sereni-base/internal/services/table"

	"github.com/stretchr/testify/assert"
)

func TestValidateColumnTitle(t *testing.T) {
	limit := services.MaxColumnTitleLength // 47

	tests := []struct {
		name    string
		title   string
		wantErr string // empty: valid
	}{
		{"normal title", "First Name", ""},
		{"empty", "", "Column title is required"},
		{"only spaces", "   ", "Column title is required"},
		{"exactly the limit", strings.Repeat("a", limit), ""},
		{"one over the limit", strings.Repeat("a", limit+1), "too long"},
		{"spaces count", strings.Repeat("a ", 30), "too long"},
		{"symbols do not count", strings.Repeat("a", limit) + strings.Repeat("!", 100), ""},
		{"digit first adds table_", "1" + strings.Repeat("a", limit-1), "too long"},
		{"digit first within the limit", "1" + strings.Repeat("a", limit-7), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := services.ValidateColumnTitle(tt.title)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.Error(t, err)
			assert.True(t, errors.Is(err, app_errors.ColumnTitleInvalid))
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestValidateColumnTitleMessageHasTheNumbers(t *testing.T) {
	err := services.ValidateColumnTitle(strings.Repeat("a", 60))
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "76 characters")
	assert.Contains(t, err.Error(), "limit is 63")
	assert.Contains(t, err.Error(), "at least 13 characters")
}
