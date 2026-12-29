package appauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// requestAuth answers rule checks from the grants each subject holds ("" is Anonymous) and records sign-in calls
type requestAuth struct {
	fakeAuth
	grants   map[string][]string
	tokenErr error
	calls    []sereniauth.PublicCall
	answer   string
	err      error
	users    []sereniauth.User
	assigned []string
	issued   []string
	tokens   []sereniauth.OneTimeTokenRequest
	user     sereniauth.User
	created  []sereniauth.CreateUserRequest
	verifies []sereniauth.VerifyRequest
	noAccess map[string]bool // subjects (token or user ID) without access to the app
	held     sereniauth.UserRoles
	mu       sync.Mutex
	given    []string // "client role" given
	taken    []string // "client role" taken

	verified    bool // SetEmailVerified was called
	verifiedErr error
	deleted     []string
}

var errAccess = &sereniauth.APIError{Status: http.StatusForbidden, Code: sereniauth.CodeAppAccessRequired}

func (f *requestAuth) check(subject string, req sereniauth.VerifyRequest) (sereniauth.Verified, error) {
	for _, g := range f.grants[subject] {
		if req.Author.Type == "grant-meta" || req.Author.Value == g {
			var v sereniauth.Verified
			user := ""
			if subject != "" {
				user = "user-" + subject // the token's user, as verify-token names them
			}
			_ = json.Unmarshal([]byte(`{"valid":true,"user_id":"`+user+`","matched_grant":{"name":"`+g+`"}}`), &v)
			return v, nil
		}
	}
	return sereniauth.Verified{}, &sereniauth.APIError{Status: http.StatusForbidden, Code: sereniauth.CodeInsufficientGrant}
}

func (f *requestAuth) Verify(_ context.Context, _ string, req sereniauth.VerifyRequest) (sereniauth.Verified, error) {
	f.verifies = append(f.verifies, req)
	if req.UserID != "" {
		if len(req.RequiredRoles) > 0 && f.noAccess[req.UserID] {
			return sereniauth.Verified{}, errAccess
		}
		return f.check(req.UserID, req)
	}
	if req.AsRole != "anonymous" || req.Token != "" {
		return sereniauth.Verified{}, errors.New("only Anonymous is asked with the service credential")
	}
	return f.check("", req)
}

func (f *requestAuth) VerifyUserToken(_ context.Context, _ string, req sereniauth.VerifyRequest) (sereniauth.Verified, error) {
	f.verifies = append(f.verifies, req)
	if f.tokenErr != nil {
		return sereniauth.Verified{}, f.tokenErr
	}
	if len(req.RequiredRoles) > 0 && f.noAccess[req.Token] {
		return sereniauth.Verified{}, errAccess
	}
	if req.Author == nil {
		return sereniauth.Verified{Valid: true, UserID: "user-" + req.Token}, nil
	}
	return f.check(req.Token, req)
}

func (f *requestAuth) Public(_ context.Context, _ string, call sereniauth.PublicCall) (json.RawMessage, error) {
	f.calls = append(f.calls, call)
	return json.RawMessage(f.answer), f.err
}

func (f *requestAuth) ListUsers(context.Context, string, sereniauth.UserQuery) (sereniauth.UserPage, error) {
	return sereniauth.UserPage{Items: f.users}, nil
}

func (f *requestAuth) AssignApplicationRoles(_ context.Context, _, _, clientID string, roles []string) error {
	if len(roles) == 1 && roles[0] == appauth.RoleAppAccess {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.given = append(f.given, clientID+" "+roles[0])
		return nil
	}
	f.assigned = roles
	return nil
}

func (f *requestAuth) UnassignApplicationRole(_ context.Context, _, _, clientID, role string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taken = append(f.taken, clientID+" "+role)
	return nil
}

func (f *requestAuth) IssueOneTimeToken(_ context.Context, _, userID string, req sereniauth.OneTimeTokenRequest) (sereniauth.IssuedToken, error) {
	f.issued, f.tokens = append(f.issued, userID+" "+req.Purpose), append(f.tokens, req)
	return sereniauth.IssuedToken{Token: "tok"}, nil
}

func (f *requestAuth) SetEmailVerified(_ context.Context, _, _ string, verified bool) (sereniauth.User, error) {
	if f.verifiedErr != nil {
		return sereniauth.User{}, f.verifiedErr
	}
	f.verified, f.user.EmailVerified = true, verified
	return f.user, nil
}

func (f *requestAuth) DeleteUser(_ context.Context, _, userID string) error {
	f.deleted = append(f.deleted, userID)
	return nil
}

func (f *requestAuth) GetUser(context.Context, string, string) (sereniauth.User, error) {
	return f.user, nil
}

func (f *requestAuth) CreateUser(_ context.Context, _ string, req sereniauth.CreateUserRequest) (sereniauth.CreatedUser, error) {
	f.created = append(f.created, req)
	out := sereniauth.CreatedUser{User: f.user}
	if req.Invite {
		out.SetPasswordToken = &sereniauth.IssuedToken{Token: "tok"}
	}
	return out, nil
}

func (f *requestAuth) GetRealm(context.Context, string) (sereniauth.Realm, error) {
	return sereniauth.Realm{}, nil
}

func (f *requestAuth) GetUserRoles(context.Context, string, string) (sereniauth.UserRoles, error) {
	return f.held, nil
}

func (f *requestAuth) ListSessions(context.Context, string, string) ([]sereniauth.Session, error) {
	return nil, nil
}

type outbox chan email.EmailJob

func (o outbox) Enqueue(job email.EmailJob) error { o <- job; return nil }

func (o outbox) Latest(context.Context, string) (email.Latest, bool, error) {
	return email.Latest{Kind: "invite", Status: "queued"}, true, nil
}

func requestSetup(t *testing.T) (sqlmock.Sqlmock, *mocks.MockBaseAPIService, *requestAuth, outbox, appauth.Developer) {
	t.Helper()
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	m.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	api := mocks.NewMockBaseAPIService(gomock.NewController(t))
	auth := &requestAuth{fakeAuth: fakeAuth{configured: true}}
	mail := make(outbox, 5)
	return m, api, auth, mail, appauth.NewDeveloper(db, auth, api, mail)
}

func expectLoginOn(m sqlmock.Sqlmock) {
	expectBase(m)
	expectRealm(m, "on")
	expectApp(m, "on", "in_step", "[]")
}

// baseSettingsQuery matches both reads of a base's login settings: its own (base screen, email links) and what
// applies to its requests (the workspace's shared settings once saved, else its own)
const baseSettingsQuery = `SELECT redirect_urls::text|SELECT COALESCE\(s\.redirect_urls`

func expectLoginSettings(m sqlmock.Sqlmock, redirects, roles string, anonymousForSignedIn bool) {
	m.ExpectQuery(baseSettingsQuery).WithArgs(baseID).WillReturnRows(
		sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow(redirects, "[]", roles, anonymousForSignedIn))
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var e *platform.Error
	require.ErrorAs(t, err, &e)
	return string(e.Code)
}

func TestAuthorize(t *testing.T) {
	const all, own = "orders:read", "orders:read.own"
	for _, tc := range []struct {
		name         string
		token        string
		grants       map[string][]string
		anonymousToo bool
		tokenErr     error
		want         string
		wantOwn      bool
	}{
		{name: "anonymous with a rule", grants: map[string][]string{"": {all}}},
		{name: "anonymous without a rule", want: "forbidden"},
		{name: "user with a rule", token: "jwt", grants: map[string][]string{"jwt": {all}}},
		{name: "own rows only is passed on, not widened", token: "jwt", grants: map[string][]string{"jwt": {own}}, wantOwn: true},
		{name: "own rows and all rows", token: "jwt", grants: map[string][]string{"jwt": {own, all}}},
		{name: "anonymous rule also for users", token: "jwt", grants: map[string][]string{"": {all}}, anonymousToo: true},
		{name: "anonymous rule not for users", token: "jwt", grants: map[string][]string{"": {all}}, want: "forbidden"},
		{name: "a bad token never becomes Anonymous", token: "jwt", grants: map[string][]string{"": {all}}, anonymousToo: true,
			tokenErr: &sereniauth.APIError{Status: 401, Code: "invalid_token"}, want: "invalid_token"},
		{name: "sereni-auth is down", token: "jwt", tokenErr: sereniauth.ErrUnavailable, anonymousToo: true, want: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, auth, _, svc := requestSetup(t)
			auth.grants, auth.tokenErr = tc.grants, tc.tokenErr
			expectLoginOn(m)
			expectAppAccess(m, "every_app")
			expectLoginSettings(m, "[]", "[]", tc.anonymousToo)
			access, err := svc.Authorize(context.Background(), schema, baseID, tc.token, "GET", "/tables/orders/records")
			if tc.want == "" {
				assert.NoError(t, err)
				assert.Equal(t, tc.wantOwn, access.OwnOnly)
				if tc.wantOwn {
					assert.Equal(t, "user-"+tc.token, access.UserID)
				}
				return
			}
			assert.Equal(t, tc.want, codeOf(t, err))
		})
	}
}

func TestCheckKeyIsForItsOwnBaseOnly(t *testing.T) {
	for base, want := range map[string]bool{baseID: true, "base-2": false} {
		m, _, _, _, svc := requestSetup(t)
		m.ExpectQuery(q(`FROM "public".api_tokens`)).WithArgs(appauth.HashKey("sk_live_1")).WillReturnRows(
			sqlmock.NewRows([]string{"id", "base_id", "kind", "scopes"}).AddRow("k1", baseID, "sk", "schema:write"))
		if want {
			expectWorkspaceSwitch(m, "on")
			m.ExpectExec(q(`UPDATE "public".api_tokens SET last_used_at`)).WithArgs("k1").WillReturnResult(ok())
		}
		access, found, err := svc.CheckKey(context.Background(), schema, base, "sk_live_1")
		require.NoError(t, err)
		assert.Equal(t, want, found)
		expected := platform.KeyAccess{}
		if want {
			expected = platform.KeyAccess{ID: "k1", Secret: true, SchemaWrite: true}
		}
		assert.Equal(t, expected, access)
		assert.NoError(t, m.ExpectationsWereMet())
	}
}

func expectWorkspaceSwitch(m sqlmock.Sqlmock, status string) {
	rows := sqlmock.NewRows([]string{"status"})
	if status != "" {
		rows.AddRow(status)
	}
	m.ExpectQuery(q(`SELECT r.status FROM "public".workspace_auth_realm r`)).WithArgs(baseID).WillReturnRows(rows)
}

// Turning the workspace off stops secret keys too; a workspace that never had a realm keeps them working
func TestCheckKeyRefusedWhileTheWorkspaceIsOff(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	m.ExpectQuery(q(`FROM "public".api_tokens`)).WithArgs(appauth.HashKey("sk_live_1")).WillReturnRows(
		sqlmock.NewRows([]string{"id", "base_id", "kind", "scopes"}).AddRow("k1", baseID, "sk", ""))
	expectWorkspaceSwitch(m, "off")
	_, found, err := svc.CheckKey(context.Background(), schema, baseID, "sk_live_1")
	assert.False(t, found)
	assert.Equal(t, "forbidden", codeOf(t, err))
	require.NoError(t, m.ExpectationsWereMet(), "the key's use is not counted")

	m, _, _, _, svc = requestSetup(t)
	m.ExpectQuery(q(`FROM "public".api_tokens`)).WithArgs(appauth.HashKey("sk_live_1")).WillReturnRows(
		sqlmock.NewRows([]string{"id", "base_id", "kind", "scopes"}).AddRow("k1", baseID, "sk", ""))
	expectWorkspaceSwitch(m, "")
	m.ExpectExec(q(`UPDATE "public".api_tokens SET last_used_at`)).WithArgs("k1").WillReturnResult(ok())
	_, found, err = svc.CheckKey(context.Background(), schema, baseID, "sk_live_1")
	require.NoError(t, err)
	assert.True(t, found)
}

var from = platform.LoginClient{SchemaName: schema, BaseID: baseID, IP: "10.0.0.1"}

func TestSignInNamesTheBasesApplication(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.answer = `{"access_token":"a"}`
	expectLoginOn(m)
	expectAppAccess(m, "every_app")
	out, err := svc.SignIn(context.Background(), from, " Asha@Example.com ", "pw")
	require.NoError(t, err)
	assert.JSONEq(t, auth.answer, string(out))
	assert.Equal(t, map[string]string{"application": bsID, "username": "asha@example.com", "password": "pw"}, auth.calls[0].Body)

	auth.err = &sereniauth.APIError{Status: 401, Code: "invalid_credentials", Message: "no"}
	expectLoginOn(m)
	expectAppAccess(m, "every_app")
	_, err = svc.SignIn(context.Background(), from, "a@b.co", "pw")
	assert.Equal(t, "invalid_credentials", codeOf(t, err))
}

func TestSignup(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	req := platform.SignupRequest{Email: "Asha@Example.com", Password: "pw"}

	// Nowhere to send the verification link: nothing is created
	expectLoginOn(m)
	expectLoginSettings(m, "[]", "[]", true)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err := svc.Signup(context.Background(), from, req)
	assert.Equal(t, "no_redirect_address", codeOf(t, err))
	assert.Empty(t, auth.calls)

	auth.answer = `{"id":"u1","email":"asha@example.com","pending_activation":true}`
	expectLoginOn(m)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, `["member"]`, true)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, `["member"]`, true)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err = svc.Signup(context.Background(), from, req)
	require.NoError(t, err)
	assert.Equal(t, []string{"member"}, auth.assigned)
	assert.Equal(t, []string{"u1 verify_email"}, auth.issued)
	assert.Contains(t, (<-mail).Body, "https://app.example.com/cb?token=tok")
}

func TestForgotPasswordDoesNotTellWhoHasAnAccount(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	ask := func(users ...sereniauth.User) {
		auth.users = users
		expectLoginOn(m)
		expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
		expectWorkspaceSettings(m, "", true, 7, 7, 1)
		assert.NoError(t, svc.ForgotPassword(context.Background(), from, "a@b.co", ""))
	}
	sent := func(wait time.Duration) bool {
		select {
		case <-mail:
			return true
		case <-time.After(wait):
			return false
		}
	}
	ask()
	assert.False(t, sent(100*time.Millisecond))
	ask(sereniauth.User{ID: "blocked", Email: "a@b.co"})
	assert.False(t, sent(100*time.Millisecond))
	ask(sereniauth.User{ID: "u1", Email: "A@b.co", Enabled: true})
	assert.True(t, sent(2*time.Second))
}

func TestEnsureLogin(t *testing.T) {
	t.Run("already on", func(t *testing.T) {
		m, _, auth, _, svc := requestSetup(t)
		expectLoginOn(m)
		require.NoError(t, svc.EnsureLogin(context.Background(), schema, baseID, "u1"))
		assert.Empty(t, auth.apps)
	})
	t.Run("never turns the API on", func(t *testing.T) {
		m, api, auth, _, svc := requestSetup(t)
		expectBase(m)
		expectRealm(m, "on")
		expectApp(m, "off", "pending", "[]")
		expectBase(m)
		expectRealm(m, "on")
		api.EXPECT().Get(gomock.Any(), schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)
		assert.Error(t, svc.EnsureLogin(context.Background(), schema, baseID, "u1"))
		assert.Empty(t, auth.apps)
	})
}
