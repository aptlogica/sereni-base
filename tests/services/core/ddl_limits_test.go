package core_test

// Order 43 (S20): schema changes that rebuild a key run with a lock and a statement time limit, and a change
// that hits one is reported as SchemaChangeTimedOut, while keeping the error kind the dashboard maps.

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestIsSchemaChangeTimeout(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"lock_timeout", &pq.Error{Code: "55P03", Message: "canceling statement due to lock timeout"}, true},
		{"statement_timeout", &pq.Error{Code: "57014", Message: "canceling statement due to statement timeout"}, true},
		{"wrapped lock_timeout", errors.Join(errors.New("statement 3 failed"), &pq.Error{Code: "55P03"}), true},
		{"text only, lock", errors.New("pq: canceling statement due to lock timeout"), true},
		{"text only, statement", errors.New("canceling statement due to statement timeout"), true},
		{"duplicate key", &pq.Error{Code: "23505", Message: "duplicate key value"}, false},
		{"deadlock is not a timeout", &pq.Error{Code: "40P01", Message: "deadlock detected"}, false},
		{"plain error", errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, app_errors.IsSchemaChangeTimeout(tc.err))
		})
	}
}

func TestPrimaryKeyService_UpdateTimesOut(t *testing.T) {
	for _, code := range []pq.ErrorCode{"55P03", "57014"} {
		t.Run(string(code), func(t *testing.T) {
			f := newKeyFixture(t, colID, colCode)
			f.expectKey("id")
			f.expectCounts([]int64{0}, 0, 0)
			f.expectConstraints("org_pkey")
			f.sql.ExpectBegin()
			expectDDLLimits(f.sql)
			f.sql.ExpectExec(`DROP CONSTRAINT`).WillReturnError(&pq.Error{Code: code, Message: "canceling statement due to lock timeout"})
			f.sql.ExpectRollback()

			_, err := f.svc.Update(context.Background(), keySchema, keyModelID.String(), dto.UpdatePrimaryKeyRequest{ColumnIDs: []string{colCode.ID.String()}})

			assert.ErrorIs(t, err, app_errors.SchemaChangeTimedOut)
			assert.ErrorIs(t, err, app_errors.PrimaryKeyUpdateFailed, "the dashboard keeps its error kind")
			var detailed *app_errors.DetailedError
			if assert.ErrorAs(t, err, &detailed) {
				assert.Contains(t, detailed.Message, "Nothing was changed")
			}
		})
	}
}

func TestTableConstraintService_CreateUniqueTimesOut(t *testing.T) {
	f := newConstraintFixture(t)
	f.expectNoOtherKeys()
	f.expectNoDuplicates()
	expectUniqueKeyTx(f.sql)
	f.sql.ExpectExec("ADD CONSTRAINT").WillReturnError(&pq.Error{Code: "55P03", Message: "canceling statement due to lock timeout"})
	f.sql.ExpectRollback()

	_, err := f.svc.Create(context.Background(), constraintSchema, dto.CreateTableConstraintRequest{
		ModelID: "m1", Type: "unique", Title: "Dept code", ColumnIDs: []string{codeCol.ID.String(), emailCol.ID.String()},
	})

	assert.ErrorIs(t, err, app_errors.SchemaChangeTimedOut)
	assert.ErrorIs(t, err, app_errors.ConstraintFailed, "the dashboard keeps its error kind")
	assert.NotErrorIs(t, err, app_errors.ConstraintDuplicateValues)
}

func TestTableConstraintService_CreateUniqueSetsLimitsFirst(t *testing.T) {
	// The limits come before the DDL in the same transaction; sqlmock checks the order
	f := newConstraintFixture(t)
	f.expectNoOtherKeys()
	f.expectNoDuplicates()
	f.sql.ExpectBegin()
	f.sql.ExpectExec(`^SET LOCAL lock_timeout = '10s'$`).WillReturnResult(sqlmock.NewResult(0, 0))
	f.sql.ExpectExec(`^SET LOCAL statement_timeout = '30s'$`).WillReturnResult(sqlmock.NewResult(0, 0))
	f.sql.ExpectExec(`^ALTER TABLE "tenant_1"\."employee" ADD CONSTRAINT "uq_employee_[0-9a-f]{8}" UNIQUE \("email"\)$`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	f.sql.ExpectCommit()
	f.table.On("CreateRecord", constraintsTable, mock.Anything).Return(savedKey(constraintID, []string{emailCol.ID.String()}), nil)

	_, err := f.svc.Create(context.Background(), constraintSchema, dto.CreateTableConstraintRequest{
		ModelID: "m1", Type: "unique", Title: "Email", ColumnIDs: []string{emailCol.ID.String()},
	})
	assert.NoError(t, err)
}
