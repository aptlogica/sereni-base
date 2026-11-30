package platform

import "testing"

const idFieldTestID = "00000000-0000-0000-0000-0000000000a1"

// id is the record id while it is the table's whole primary key; once the key is other fields it is an ordinary field
func TestNewFieldIDIsAFieldOnlyWhenNotTheKey(t *testing.T) {
	if _, ok := newField(idFieldTestID, "Id", "id", "uuid", "", false, true, 0, nil); ok {
		t.Fatal("id is the key: it must not be a field")
	}
	f, ok := newField(idFieldTestID, "Id", "id", "uuid", "", false, false, 0, nil)
	if !ok || f.ColumnName != "id" {
		t.Fatal("id is not the key: it must be an ordinary field")
	}
	if _, ok := newField(idFieldTestID, "Id", "id", "number", "", true, false, 0, nil); ok {
		t.Fatal("a system id (older tables) is never a field")
	}
	if _, ok := newField(idFieldTestID, "Created", "created_time", "datetime", "", true, false, 0, nil); ok {
		t.Fatal("system columns are never fields")
	}
}
