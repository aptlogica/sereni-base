package appauth_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// People in records: names for stored references, and who may be picked

const (
	staffID   = "11111111-1111-4111-8111-111111111111"
	appID     = "22222222-2222-4222-8222-222222222222"
	otherApp  = "33333333-3333-4333-8333-333333333333" // an app user without access to the app
	goneID    = "44444444-4444-4444-8444-444444444444"
	peopleKey = "55555555-5555-4555-8555-555555555555"
)

// peopleAuth knows two app users; only appID holds the access role
type peopleAuth struct {
	fakeAuth
	down  bool
	reads int
	asked []sereniauth.UserQuery
}

func (f *peopleAuth) GetUser(_ context.Context, _, id string) (sereniauth.User, error) {
	f.reads++
	switch {
	case f.down:
		return sereniauth.User{}, errors.New("no answer")
	case id == appID:
		return sereniauth.User{ID: appID, Email: "ben@example.com", FirstName: "Ben", LastName: "Lee"}, nil
	case id == otherApp:
		return sereniauth.User{ID: otherApp, Email: "kim@example.com"}, nil
	}
	return sereniauth.User{}, &sereniauth.APIError{Status: http.StatusNotFound, Code: sereniauth.CodeUserNotFound}
}

func (f *peopleAuth) GetUserRoles(_ context.Context, _, id string) (sereniauth.UserRoles, error) {
	if id == appID {
		return accessRoles(bsID), nil
	}
	return sereniauth.UserRoles{}, nil
}

func (f *peopleAuth) ListUsers(_ context.Context, _ string, query sereniauth.UserQuery) (sereniauth.UserPage, error) {
	f.asked = append(f.asked, query)
	return sereniauth.UserPage{Items: []sereniauth.User{{ID: appID, FirstName: "Ben"}, {ID: otherApp}}, HasMore: true}, nil
}

func peopleSetup(t *testing.T) (sqlmock.Sqlmock, *peopleAuth, appauth.Developer) {
	t.Helper()
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	m.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	auth := &peopleAuth{fakeAuth: fakeAuth{configured: true}}
	return m, auth, appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), make(outbox, 1))
}

func expectStaff(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`FROM "public".users WHERE id::text = ANY($1)`)).WillReturnRows(
		sqlmock.NewRows([]string{"id", "n", "e", "a"}).AddRow(staffID, "Asha", "asha@example.com", "a.png"))
}

func TestFindPeopleNamesEveryKind(t *testing.T) {
	m, auth, svc := peopleSetup(t)
	expectBase(m)
	expectStaff(m)
	m.ExpectQuery(q(`FROM "public".api_tokens WHERE id::text = ANY($1) AND workspace_id::text = $2`)).WithArgs(sqlmock.AnyArg(), wsID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "n"}).AddRow(peopleKey, "Import"))
	expectRealm(m, "on")
	refs := []string{staffID, "app_user:" + appID, "api_key:" + peopleKey, "app_user:" + goneID, "app_user:not-an-id"}
	got, err := svc.FindPeople(context.Background(), schema, baseID, refs)
	require.NoError(t, err)
	assert.Equal(t, map[string]platform.Person{
		staffID:                {ID: staffID, Type: platform.PersonSereniBase, Name: "Asha"},
		"app_user:" + appID:    {ID: appID, Type: platform.PersonApp, Name: "Ben Lee"},
		"api_key:" + peopleKey: {ID: peopleKey, Type: platform.PersonKey, Name: "Import"},
	}, got)

	// The second read answers from memory, for people who don't exist too
	reads := auth.reads
	expectBase(m)
	again, err := svc.FindPeople(context.Background(), schema, baseID, refs)
	require.NoError(t, err)
	assert.Equal(t, got, again)
	assert.Equal(t, reads, auth.reads)
	assert.NoError(t, m.ExpectationsWereMet())
}

func TestFindPeopleTakesAnUnmarkedAppUser(t *testing.T) {
	m, _, svc := peopleSetup(t)
	expectBase(m)
	expectStaff(m)
	expectRealm(m, "on")
	got, err := svc.FindPeople(context.Background(), schema, baseID, []string{appID})
	require.NoError(t, err)
	assert.Equal(t, platform.PersonApp, got[appID].Type)
}

func TestFindPeopleWhileTheLoginServiceIsDown(t *testing.T) {
	m, auth, svc := peopleSetup(t)
	auth.down = true
	expectBase(m)
	expectRealm(m, "on")
	got, err := svc.FindPeople(context.Background(), schema, baseID, []string{"app_user:" + appID})
	require.NoError(t, err, "records are still shown, without the name")
	assert.Empty(t, got)

	auth.down = false
	expectBase(m)
	expectRealm(m, "on")
	got, err = svc.FindPeople(context.Background(), schema, baseID, []string{"app_user:" + appID})
	require.NoError(t, err)
	assert.Len(t, got, 1, "the failure was not remembered")
}

func TestOnlyTheDashboardSeesEmails(t *testing.T) {
	m, _, svc := peopleSetup(t)
	expectBase(m)
	expectRealm(m, "on")
	got, err := svc.LookupPeople(context.Background(), schema, baseID, []string{"app_user:" + otherApp})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "kim@example.com", got[0].Email)
	assert.Equal(t, "App user", got[0].Name, "the email never stands in for a missing name: the API shows names")
}

func TestAssignablePeopleNeedAccessToTheApp(t *testing.T) {
	m, _, svc := peopleSetup(t)
	expectStaff(m)
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	got, err := svc.AssignablePeople(context.Background(), schema, baseID,
		[]string{staffID, "app_user:" + appID, "app_user:" + otherApp, "app_user:" + goneID, "api_key:" + peopleKey, "x"})
	require.NoError(t, err)
	assert.Len(t, got, 2)
	assert.Contains(t, got, staffID)
	assert.Contains(t, got, "app_user:"+appID)

	expectLoginOn(m)
	expectAppAccess(m, "every_app")
	unknown, err := svc.UnknownAppUsers(context.Background(), schema, baseID, []string{appID, otherApp, goneID})
	require.NoError(t, err)
	assert.Equal(t, []string{goneID}, unknown, "with access for everyone, only a missing user is unknown")
}

func TestSearchPeopleLeavesOutUsersWithoutAccess(t *testing.T) {
	m, auth, svc := peopleSetup(t)
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	page, err := svc.SearchPeople(context.Background(), schema, baseID, " be ", 0)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "app_user:"+appID, page.Items[0].Ref)
	assert.True(t, page.HasMore)
	require.Len(t, auth.asked, 1)
	assert.Equal(t, "be", auth.asked[0].Search)
	assert.Equal(t, 1, auth.asked[0].Page)
	assert.True(t, *auth.asked[0].Enabled, "a disabled user can't be picked")
}

func TestSearchPeopleIsEmptyWithoutAppLogin(t *testing.T) {
	_, auth, svc := peopleSetup(t)
	auth.configured = false
	page, err := svc.SearchPeople(context.Background(), schema, baseID, "", 1)
	require.NoError(t, err)
	assert.Empty(t, page.Items)
}
