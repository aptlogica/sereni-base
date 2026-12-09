package platform

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// User fields are written as the app stores them: one ID, or the IDs joined with commas
func TestUserFieldValues(t *testing.T) {
	single := &field{Name: "Owner", Type: typeUser}
	multi := &field{Name: "Owners", Type: typeUser, Multiple: true}

	value, issue := dbValue(single, " u1 ")
	assert.Empty(t, issue)
	assert.Equal(t, "u1", value)

	value, issue = dbValue(single, nil)
	assert.Empty(t, issue)
	assert.Nil(t, value, "null clears the field")

	_, issue = dbValue(single, []interface{}{"u1"})
	assert.Equal(t, "must be a user ID", issue)
	_, issue = dbValue(single, "u1,u2")
	assert.Equal(t, "holds one user only", issue)

	value, issue = dbValue(multi, []interface{}{"u1", " u2", "u1"})
	assert.Empty(t, issue)
	assert.Equal(t, "u1,u2", value, "trimmed, duplicates dropped, order kept")

	value, issue = dbValue(multi, []interface{}{})
	assert.Empty(t, issue)
	assert.Equal(t, "", value)

	for _, bad := range []interface{}{"u1", []interface{}{"u1", 2}, []interface{}{""}, []interface{}{"u1,u2"}} {
		_, issue = dbValue(multi, bad)
		assert.Equal(t, "must be a list of user IDs", issue, "%v", bad)
	}
}
