package appauth_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// brokenMailer can't save emails
type brokenMailer struct{}

func (brokenMailer) Enqueue(email.EmailJob) error { return errors.New("no database") }
func (brokenMailer) Latest(context.Context, string) (email.Latest, bool, error) {
	return email.Latest{}, false, nil
}

func expectWorkspaceSettings(m sqlmock.Sqlmock, sender string, verifyInvited bool, inviteDays, verifyDays, resetHours int) {
	expectVerifySettings(m, sender, verifyInvited, true, inviteDays, verifyDays, resetHours)
}

func expectVerifySettings(m sqlmock.Sqlmock, sender string, verifyInvited, verifyAdded bool, inviteDays, verifyDays, resetHours int) {
	m.ExpectQuery(q(`SELECT require_email_verification`)).WithArgs(wsID).WillReturnRows(
		sqlmock.NewRows([]string{"r", "s", "v", "i", "e", "h", "a"}).AddRow(true, sender, verifyInvited, inviteDays, verifyDays, resetHours, verifyAdded))
}

func expectTemplate(m sqlmock.Sqlmock, kind, subject, body string) {
	m.ExpectQuery(q(`SELECT kind, subject, body_html`)).WithArgs(wsID).WillReturnRows(
		sqlmock.NewRows([]string{"k", "s", "b"}).AddRow(kind, subject, body))
	m.ExpectQuery(q(`SELECT title FROM`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme & Co"))
}

// expectUsersScope is what a call about the users of a base asks, with a redirect address for links
func expectUsersScope(m sqlmock.Sqlmock) {
	expectRealm(m, "on")
	expectLoginOn(m)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
	expectUserApps(m)
}

func receive(t *testing.T, mail outbox) email.EmailJob {
	t.Helper()
	select {
	case j := <-mail:
		return j
	case <-time.After(2 * time.Second):
		t.Fatal("no email")
		return email.EmailJob{}
	}
}

func refusalOf(t *testing.T, err error) *app_errors.APIError {
	t.Helper()
	var e *app_errors.APIError
	require.ErrorAs(t, err, &e)
	return e
}

// Settings reach sereni-auth with the invite; values are escaped in the body and plain in the subject
func TestInviteUsesTheWorkspacesEmailSettings(t *testing.T) {
	for _, verify := range []bool{true, false} {
		m, _, auth, mail, svc := requestSetup(t)
		auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", FirstName: `<b>x</b> {{link}}`, PendingActivation: true, PendingReason: "invite"}
		expectUsersScope(m)
		expectWorkspaceSettings(m, "Acme", verify, 1, 7, 1)
		expectTemplate(m, "invite", "{{first_name}} at {{workspace}}", `{{first_name}}|{{workspace}}|{{expires_in}}|<a href="{{link}}">`)

		out, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Invite: true, BaseID: baseID})
		require.NoError(t, err)
		require.Len(t, auth.created, 1)
		assert.Equal(t, verify, auth.created[0].VerifyEmail)
		assert.EqualValues(t, 86400, auth.created[0].TTLSeconds)
		assert.Equal(t, "invite", out.PendingReason)
		assert.False(t, auth.verified, "only opening the invite verifies the email")
		require.NotNil(t, out.LastEmail)
		assert.Equal(t, "queued", out.LastEmail.Status)

		job := receive(t, mail)
		assert.Equal(t, `<b>x</b> {{link}} at Acme & Co`, job.Subject)
		assert.Equal(t, `&lt;b&gt;x&lt;/b&gt; {{link}}|Acme &amp; Co|1 day|<a href="https://app.example.com/cb?token=tok&amp;type=invite">`, job.Body)
		assert.Equal(t, "Acme invite u1", job.FromName+" "+job.Kind+" "+job.UserID)
		assert.WithinDuration(t, time.Now().Add(24*time.Hour), job.ExpiresAt, time.Minute)
	}
}

// sereni-auth answers 400 to invite options without an invite
func TestUserWithAPasswordGetsAWelcomeAndNoInviteOptions(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", FirstName: "Asha", Enabled: true, EmailVerified: true}
	expectUsersScope(m)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
	expectWorkspaceSettings(m, "Acme", true, 7, 7, 1)
	expectTemplate(m, "welcome", "Welcome to {{workspace}}", `{{first_name}}|{{link}}`)
	_, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Password: "s3cret-pw", BaseID: baseID})
	require.NoError(t, err)
	assert.False(t, auth.created[0].VerifyEmail)
	assert.Zero(t, auth.created[0].TTLSeconds)

	job := receive(t, mail)
	assert.Equal(t, "Acme welcome u1 a@b.co", job.FromName+" "+job.Kind+" "+job.UserID+" "+job.To)
	assert.Equal(t, "Welcome to Acme & Co", job.Subject)
	assert.Equal(t, "Asha|https://app.example.com/cb", job.Body)
	assert.True(t, job.ExpiresAt.IsZero())
	assert.Empty(t, auth.tokens)
	assert.Empty(t, mail, "one email only")
}

// verify_added_users decides whether the email of a user added with a password counts as confirmed
func TestUserWithAPasswordIsVerifiedWhenTheSettingIsOn(t *testing.T) {
	for _, on := range []bool{true, false} {
		m, _, auth, _, svc := requestSetup(t)
		auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}
		expectUsersScope(m)
		expectLoginSettings(m, "[]", "[]", true)
		expectVerifySettings(m, "", true, on, 7, 7, 1)
		out, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Password: "s3cret-pw", BaseID: baseID})
		require.NoError(t, err)
		assert.Equal(t, on, auth.verified)
		assert.Equal(t, on, out.EmailVerified)
		assert.Equal(t, "active", out.Status)
		assert.Empty(t, auth.deleted)
	}
}

// Left behind, the account would answer user_exists to a retry
func TestNoAccountIsLeftWhenItCannotBeVerified(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}
	auth.verifiedErr = sereniauth.ErrUnavailable
	expectUsersScope(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Password: "s3cret-pw", BaseID: baseID})
	require.Error(t, err)
	assert.Equal(t, []string{"u1"}, auth.deleted)
	assert.Empty(t, mail)
}

// Without a redirect address, or when the email can't be queued, the user is still added
func TestWelcomeNeverStopsAddingAUser(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	m.MatchExpectationsInOrder(false)
	auth := &requestAuth{fakeAuth: fakeAuth{configured: true}, user: sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}}
	req := dto.CreateAppUserRequest{Email: "a@b.co", Password: "pw", BaseID: baseID}
	create := func(mailer appauth.Mailer) dto.AppUserDetail {
		expectRealm(m, "on")
		expectLoginOn(m)
		expectLoginSettings(m, "[]", "[]", true)
		expectWorkspaceSettings(m, "", true, 7, 7, 1)
		out, err := appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), mailer).
			CreateUser(context.Background(), schema, wsID, req)
		require.NoError(t, err)
		assert.Equal(t, "u1", out.ID)
		return out
	}
	mail := make(outbox, 1)
	create(mail)
	assert.Equal(t, "welcome", receive(t, mail).Kind)

	out := create(brokenMailer{})
	require.NotNil(t, out.LastEmail)
	assert.Equal(t, "welcome failed", out.LastEmail.Kind+" "+out.LastEmail.Status)
}

// The invited user exists when their email can't be queued: they are returned, with the email as failed
func TestInviteThatCannotBeQueued(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	m.MatchExpectationsInOrder(false)
	auth := &requestAuth{fakeAuth: fakeAuth{configured: true}, user: sereniauth.User{ID: "u1", Email: "a@b.co", PendingActivation: true}}
	svc := appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), brokenMailer{})

	expectUsersScope(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	out, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Invite: true, BaseID: baseID})
	require.NoError(t, err)
	assert.Equal(t, "u1", out.ID)
	require.NotNil(t, out.LastEmail)
	assert.Equal(t, "failed", out.LastEmail.Status)

	expectUsersScope(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err = svc.UserAction(context.Background(), schema, wsID, baseID, "u1", "resend-invite", "")
	assert.Equal(t, http.StatusServiceUnavailable, refusalOf(t, err).StatusCode)
}

func TestUserActionTokens(t *testing.T) {
	for action, want := range map[string]sereniauth.OneTimeTokenRequest{
		"resend-invite":       {Purpose: "set_password", VerifyEmail: true, TTLSeconds: 2 * 86400},
		"resend-verification": {Purpose: "verify_email", Activate: true, TTLSeconds: 3 * 86400},
		"password-reset":      {Purpose: "reset", TTLSeconds: 4 * 3600},
	} {
		t.Run(action, func(t *testing.T) {
			m, _, auth, mail, svc := requestSetup(t)
			auth.user = sereniauth.User{ID: "u1", Email: "a@b.co"}
			expectUsersScope(m)
			expectWorkspaceSettings(m, "", true, 2, 3, 4)
			_, err := svc.UserAction(context.Background(), schema, wsID, baseID, "u1", action, "")
			require.NoError(t, err)
			assert.Equal(t, []sereniauth.OneTimeTokenRequest{want}, auth.tokens)
			assert.Contains(t, receive(t, mail).Body, "The link works for ")
		})
	}
}

func TestWelcomeFollowsVerification(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", FirstName: "Asha", Enabled: true}
	auth.answer = `{"user_id":"u1","username":"a@b.co","email":"a@b.co","activated":true}`
	expectLoginOn(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	out, err := svc.VerifyEmail(context.Background(), from, "tok")
	require.NoError(t, err)
	assert.JSONEq(t, auth.answer, string(out))
	job := receive(t, mail)
	assert.Equal(t, "welcome", job.Kind)
	assert.Contains(t, job.Body, "Hi Asha")
	assert.True(t, job.ExpiresAt.IsZero())

	auth.answer = `{"user_id":"u1","activated":false}`
	expectLoginOn(m)
	_, err = svc.VerifyEmail(context.Background(), from, "tok")
	require.NoError(t, err)
	select {
	case <-mail:
		t.Fatal("welcome without activation")
	case <-time.After(100 * time.Millisecond):
	}
}

func expectLoginRead(m sqlmock.Sqlmock) {
	expectRealm(m, "on")
	expectWorkspaceSettings(m, "Acme", true, 7, 7, 1)
	m.ExpectQuery(q(`SELECT kind, subject, body_html`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"k", "s", "b"}))
	expectAccessState(m, "every_app")
	expectSharedUnsaved(m)
}

// expectSharedUnsaved: the settings moved from each base are not saved for the workspace, so what saving would
// set is read from the bases (none here)
func expectSharedUnsaved(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`SELECT allowed_origins::text, default_roles::text, anonymous_for_signed_in FROM "public".workspace_auth_settings`)).
		WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"o", "d", "a"}).AddRow(nil, nil, nil))
	m.ExpectQuery(q(`FROM "public".base_auth_app a LEFT JOIN "public".base_auth_settings s`)).WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"o", "d", "a"}))
}

func TestSaveEmailSettings(t *testing.T) {
	off, days, hours := false, 1, 72
	m, _, _, _, svc := requestSetup(t)
	expectRealm(m, "on")
	expectLoginRead(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WithArgs(wsID, sqlmock.AnyArg(), "Acme", false, 1, 7, 72, false).WillReturnResult(ok())
	expectLoginRead(m)
	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID,
		dto.UpdateWorkspaceLoginSettings{VerifyInvitedUsers: &off, VerifyAddedUsers: &off, InviteLinkDays: &days, ResetLinkHours: &hours})
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())

	zero, many, long := 0, 31, 73
	for _, req := range []dto.UpdateWorkspaceLoginSettings{
		{InviteLinkDays: &zero}, {InviteLinkDays: &many}, {VerifyLinkDays: &zero}, {VerifyLinkDays: &many}, {ResetLinkHours: &zero}, {ResetLinkHours: &long},
	} {
		expectRealm(m, "on")
		_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID, req)
		assert.Equal(t, http.StatusBadRequest, refusalOf(t, err).StatusCode)
	}
}

// A failed read must not look like default settings
func TestSettingsReadErrorIsNotHidden(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co"}
	expectUsersScope(m)
	m.ExpectQuery(q(`SELECT require_email_verification`)).WillReturnError(errors.New("column does not exist"))
	_, err := svc.UserAction(context.Background(), schema, wsID, baseID, "u1", "resend-invite", "")
	assert.Error(t, err)
	assert.Empty(t, auth.tokens)

	expectUsersScope(m)
	m.ExpectQuery(q(`SELECT require_email_verification`)).WillReturnError(sql.ErrNoRows)
	_, err = svc.UserAction(context.Background(), schema, wsID, baseID, "u1", "resend-invite", "")
	require.NoError(t, err, "no row: defaults")
	assert.EqualValues(t, 7*86400, auth.tokens[0].TTLSeconds)
}
