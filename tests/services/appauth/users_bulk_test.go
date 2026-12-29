package appauth_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bulkAuth adds users from several goroutines, and fails for the usernames in errs
type bulkAuth struct {
	*wsAuth
	mu    sync.Mutex
	errs  map[string]error
	added map[string]sereniauth.CreateUserRequest
	roles map[string][]string // user → "client role"
}

func (f *bulkAuth) CreateUser(_ context.Context, _ string, req sereniauth.CreateUserRequest) (sereniauth.CreatedUser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[req.Username]; err != nil {
		return sereniauth.CreatedUser{}, err
	}
	f.added[req.Username] = req
	return sereniauth.CreatedUser{User: sereniauth.User{ID: "id-" + req.Username, Email: req.Email, Enabled: true}}, nil
}

func (f *bulkAuth) AssignApplicationRoles(_ context.Context, _, userID, clientID string, roles []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range roles {
		f.roles[userID] = append(f.roles[userID], clientID+" "+r)
	}
	return nil
}

func (f *bulkAuth) GetUser(_ context.Context, _, id string) (sereniauth.User, error) {
	return sereniauth.User{ID: id, Enabled: true}, nil
}

func (f *bulkAuth) GetUserRoles(context.Context, string, string) (sereniauth.UserRoles, error) {
	return sereniauth.UserRoles{}, nil
}

func bulkSetup(t *testing.T) (*bulkAuth, sqlmock.Sqlmock, appauth.Developer) {
	auth := &bulkAuth{wsAuth: newWSAuth(), errs: map[string]error{}, added: map[string]sereniauth.CreateUserRequest{}, roles: map[string][]string{}}
	m, dev := developer(t, auth)
	m.MatchExpectationsInOrder(false)
	return auth, m, dev
}

func TestCreateUsersAnswersPerEmail(t *testing.T) {
	auth, m, dev := bulkSetup(t)
	auth.errs["old@x.io"] = &sereniauth.APIError{Status: http.StatusConflict, Code: "user_exists", Message: "The user exists."}
	auth.errs["down@x.io"] = sereniauth.ErrUnavailable
	auth.errs["odd@x.io"] = errors.New("secret detail")
	expectRealm(m, "on")
	expectRolesImported(m, true)
	for range 5 { // every email but the invalid one, which is refused before anything is read
		expectRealm(m, "on")
		expectRolesImported(m, true)
		expectWorkspaceRoles(m, "editor")
		expectWorkspaceApps(m)
		expectWorkspaceSettings(m, "", true, 7, 7, 1)
	}
	expectDetail(m)
	expectDetail(m)

	got, err := dev.CreateUsers(context.Background(), schema, wsID, dto.CreateAppUsersRequest{
		Emails:   []string{" one@x.io ", "ONE@x.io", "old@x.io", "", "not-an-email", "down@x.io", "odd@x.io", "two@x.io"},
		Password: "pw-1234567", Roles: []string{"editor"}, BaseIDs: []string{"base-2"},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, got.Added)
	seen := []string{}
	for _, r := range got.Results {
		seen = append(seen, r.Email+" "+r.Status+" "+r.Code)
		assert.NotContains(t, r.Message, "secret detail")
	}
	assert.Equal(t, []string{
		"one@x.io added ", "old@x.io exists user_exists", "not-an-email failed invalid_email",
		"down@x.io failed login_service_unavailable", "odd@x.io failed failed", "two@x.io added ",
	}, seen)
	assert.Equal(t, "id-one@x.io", got.Results[0].ID)
	for _, name := range []string{"one@x.io", "two@x.io"} {
		assert.Equal(t, "pw-1234567", auth.added[name].Password)
		assert.Equal(t, []string{"bs_2 app-access", bsID + " editor", "bs_2 editor"}, auth.roles["id-"+name])
	}
	require.NoError(t, m.ExpectationsWereMet())
}

func TestCreateUsersRefusesWhatIsWrongForEverybody(t *testing.T) {
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("u%d@x.io", i)
	}
	for code, req := range map[string]dto.CreateAppUsersRequest{
		"emails_required":   {Emails: []string{" "}, Invite: true},
		"too_many_emails":   {Emails: many, Invite: true},
		"password_required": {Emails: []string{"a@x.io"}},
		"builtin_role":      {Emails: []string{"a@x.io"}, Invite: true, Roles: []string{"authenticated"}},
	} {
		auth, _, dev := bulkSetup(t)
		_, err := dev.CreateUsers(context.Background(), schema, wsID, req)
		assert.Equal(t, code, refusalOf(t, err).Code)
		assert.Empty(t, auth.added)
	}
}
