package tests

import (
	"fmt"
	"testing"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/utils/response/constants"
)

// TestMappingHasErrorCodes ensures each mapped error has a corresponding ErrorCodes entry.
func TestMappingHasErrorCodes(t *testing.T) {
	for _, entry := range constants.AllErrorMappings() {
		if _, ok := constants.ErrorCodes[entry.Code]; !ok {
			t.Fatalf("no ErrorCodes entry for mapped error %v -> %s", entry.Err, entry.Code)
		}
	}
}

// TestMapErrorUsesErrorsIs ensures wrapped errors still resolve.
func TestMapErrorUsesErrorsIs(t *testing.T) {
	for _, entry := range constants.AllErrorMappings() {
		wrapped := fmt.Errorf("wrap: %w", entry.Err)
		code := constants.MapError(wrapped)
		if code != entry.Code {
			t.Fatalf("expected code %s for wrapped error %v, got %s", entry.Code, entry.Err, code)
		}
	}
}

// TestRowIDInvalidMapsToRowIdInvalid ensures a malformed row id is reported as the row id error (400), also when wrapped.
func TestRowIDInvalidMapsToRowIdInvalid(t *testing.T) {
	if got := constants.MapError(app_errors.RowIDInvalid); got != constants.TableError.RowIdInvalid {
		t.Fatalf("MapError(RowIDInvalid) = %s, want %s", got, constants.TableError.RowIdInvalid)
	}
	if got := constants.MapError(fmt.Errorf("wrap: %w", app_errors.RowIDInvalid)); got != constants.TableError.RowIdInvalid {
		t.Fatalf("MapError(wrapped RowIDInvalid) = %s, want %s", got, constants.TableError.RowIdInvalid)
	}
}
