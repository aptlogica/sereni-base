package core_test

import (
	"github.com/DATA-DOG/go-sqlmock"
)

// expectDDLLimits expects the time limits every key-rebuilding schema change sets first in its transaction
// (primary key and unique key changes): a lock wait of at most 10 seconds and a statement of at most 30
func expectDDLLimits(m sqlmock.Sqlmock) {
	m.ExpectExec(`^SET LOCAL lock_timeout = '10s'$`).WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectExec(`^SET LOCAL statement_timeout = '30s'$`).WillReturnResult(sqlmock.NewResult(0, 0))
}

// expectUniqueKeyTx expects the transaction that adds a unique key: begin and the limits; the caller adds the
// ADD CONSTRAINT expectation and then ExpectCommit or ExpectRollback
func expectUniqueKeyTx(m sqlmock.Sqlmock) {
	m.ExpectBegin()
	expectDDLLimits(m)
}
