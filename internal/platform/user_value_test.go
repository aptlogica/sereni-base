package platform

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// User fields are stored as given, without checks: a string as sent, a list joined with commas
func TestUserFieldValues(t *testing.T) {
	single := &field{Name: "Owner", Type: typeUser}
	multi := &field{Name: "Owners", Type: typeUser, Multiple: true}

	cases := []struct {
		f    *field
		in   interface{}
		want interface{}
	}{
		{single, "u1", "u1"},
		{single, " u1,u2 ", " u1,u2 "},
		{single, nil, nil},
		{multi, []interface{}{"u1", "u2"}, "u1,u2"},
		{multi, []interface{}{}, ""},
		{multi, "u1,u2", "u1,u2"},
	}
	for _, c := range cases {
		value, issue := dbValue(c.f, c.in)
		assert.Empty(t, issue, "%v", c.in)
		assert.Equal(t, c.want, value, "%v", c.in)
	}
}
