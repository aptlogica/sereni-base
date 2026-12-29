package platform_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Who created a record, and who owns it

func (m *mockAPI) sendWithSecret(method, path, body string) (int, string) {
	m.expectBase()
	req := httptest.NewRequest(method, "/api/v1/"+mockBS+path, strings.NewReader(body))
	req.Header.Set("X-Api-Key", secretKey)
	w := httptest.NewRecorder()
	m.r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestAnAppUserIsTheCreatorAndOwnerWhateverTheirRule(t *testing.T) {
	m, access := ownAPI(t)
	call := "jwt POST " + ownRecords
	access.allow = map[string]bool{call: true} // all rows, not own rows
	access.users = map[string]string{call: ownUser}
	m.expectOwnerColumn()
	m.expectLinkTarget() // the answer has the link field
	code, body := m.sendAsUser("POST", "/tables/Orders/records", `{"fields":{"Title":"Mine"}}`)
	require.Equal(t, http.StatusCreated, code, body)
	saved := m.writer.created[0][0]
	assert.Equal(t, ownUser, saved[platform.OwnerColumn])
	assert.Equal(t, "app_user:"+ownUser, saved["created_by"])
	assert.Equal(t, "app_user:"+ownUser, saved["last_modified_by"])
	assert.Contains(t, body, `"created_by":{"id":"user-1","type":"app_user"}`)
	assert.NotContains(t, body, `"owner"`, "only a secret key sees the owner")
}

func TestARecordMadeWithAKeyNamesTheKeyAndHasNoOwner(t *testing.T) {
	m, _ := ownAPI(t)
	m.expectOwnerColumn()
	m.expectLinkTarget() // the answer has the link field
	code, body := m.sendWithSecret("POST", "/tables/Orders/records", `{"fields":{"Title":"Import"}}`)
	require.Equal(t, http.StatusCreated, code, body)
	saved := m.writer.created[0][0]
	assert.Equal(t, "api_key:key-secret", saved["created_by"])
	assert.NotContains(t, saved, platform.OwnerColumn)
	assert.Contains(t, body, `"owner":null`)
}

func TestASecretKeySetsTheOwner(t *testing.T) {
	m, access := ownAPI(t)
	access.people = map[string]platform.Person{"app_user:" + ownUser: {ID: ownUser, Type: platform.PersonApp, Name: "Asha"}}
	m.expectOwnerColumn()
	m.expectLinkTarget() // the answer has the link field
	code, body := m.sendWithSecret("POST", "/tables/Orders/records", `{"fields":{"Title":"Order"},"owner":"user-1"}`)
	require.Equal(t, http.StatusCreated, code, body)
	assert.Equal(t, ownUser, m.writer.created[0][0][platform.OwnerColumn])
	assert.Contains(t, body, `"owner":"user-1"`)
}

func TestAnOwnerWhoCantUseTheAppIsRefused(t *testing.T) {
	m, _ := ownAPI(t)
	code, body := m.sendWithSecret("POST", "/tables/Orders/records",
		`{"records":[{"fields":{"Title":"A"}},{"fields":{"Title":"B"},"owner":"nobody"}]}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, `"index":1`)
	assert.Empty(t, m.writer.created, "nothing is saved")
}

func TestAnAppUserCantSetTheOwner(t *testing.T) {
	m, _ := ownAPI(t, "POST "+ownRecords)
	code, body := m.sendAsUser("POST", "/tables/Orders/records", `{"fields":{"Title":"Theirs"},"owner":"user-2"}`)
	assert.Equal(t, http.StatusForbidden, code, body)
	assert.Empty(t, m.writer.created)
}
