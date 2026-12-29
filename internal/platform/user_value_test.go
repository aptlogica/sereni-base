package platform

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The users of a user field: IDs, the objects the API returns, or lists of them
func TestUserIDsOf(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		ok   bool
	}{
		{`"u1"`, []string{"u1"}, true},
		{`" u1, u2 "`, []string{"u1", "u2"}, true},
		{`["u1", "u1", "u2"]`, []string{"u1", "u2"}, true},
		{`{"id": "u1", "type": "app_user", "name": "Asha"}`, []string{"app_user:u1"}, true},
		{`[{"id": "u1", "type": "serenibase_user"}, "app_user:u2"]`, []string{"u1", "app_user:u2"}, true},
		{`[]`, []string{}, true},
		{`{"name": "Asha"}`, nil, false},
		{`true`, nil, false},
	}
	for _, c := range cases {
		var v interface{}
		require.NoError(t, json.Unmarshal([]byte(c.in), &v))
		ids, ok := userIDsOf(v)
		assert.Equal(t, c.ok, ok, c.in)
		assert.Equal(t, c.want, ids, c.in)
	}
}

func TestUserValuesAreReturnedWithTheirKind(t *testing.T) {
	show := func(f *field, v interface{}) string {
		out, err := json.Marshal(apiValue(f, v))
		require.NoError(t, err)
		return string(out)
	}
	single := &field{Type: typeUser}
	multi := &field{Type: typeUser, Multiple: true}
	assert.JSONEq(t, `{"id":"u1","type":"serenibase_user","name":null}`, show(single, "u1"))
	assert.JSONEq(t, `{"id":"u2","type":"app_user","name":null}`, show(single, "app_user:u2"))
	assert.Equal(t, "null", show(single, ""), "an emptied field")
	assert.JSONEq(t, `[{"id":"u1","type":"serenibase_user","name":null},{"id":"u2","type":"app_user","name":null}]`, show(multi, "u1, app_user:u2"))
	assert.Equal(t, "[]", show(multi, nil))
}

func TestAcceptsPerson(t *testing.T) {
	for source, want := range map[string][2]bool{ // SereniBase user, app user
		"": {true, false}, UserSourceSereniBase: {true, false}, UserSourceApp: {false, true}, UserSourceBoth: {true, true},
	} {
		assert.Equal(t, want[0], AcceptsPerson(source, PersonSereniBase), source)
		assert.Equal(t, want[1], AcceptsPerson(source, PersonApp), source)
		assert.False(t, AcceptsPerson(source, PersonKey), source)
	}
	assert.Equal(t, UserSourceSereniBase, UserSourceOf(nil))
	assert.Equal(t, UserSourceSereniBase, UserSourceOf(map[string]interface{}{"userSource": "everyone"}))
	assert.Equal(t, UserSourceBoth, UserSourceOf(map[string]interface{}{"userSource": "both"}))
}
