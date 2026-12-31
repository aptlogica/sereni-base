package appauth_test

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// ---- Keys ----

func TestNewKeyFormatAndHash(t *testing.T) {
	pk, pkHash, err := appauth.NewKey(appauth.KeyKindPublic)
	require.NoError(t, err)
	sk, skHash, err := appauth.NewKey(appauth.KeyKindSecret)
	require.NoError(t, err)

	assert.Regexp(t, `^pk_live_[0-9a-f]{32}$`, pk)
	assert.Regexp(t, `^sk_live_[0-9a-f]{32}$`, sk)
	assert.Equal(t, appauth.HashKey(pk), pkHash, "stored as its SHA-256")
	assert.Len(t, skHash, 64)
	assert.NotEqual(t, pkHash, skHash)

	again, _, _ := appauth.NewKey(appauth.KeyKindPublic)
	assert.NotEqual(t, pk, again, "every key is random")
}

// ---- Storage folders ----

func TestFolderGrantsOpenTheFolderRoutesOnly(t *testing.T) {
	grants := appauth.FolderGrants("avatars")
	names := make([]string, 0, len(grants))
	for _, g := range grants {
		names = append(names, g.Name)
		require.NotNil(t, g.Meta)
		for _, r := range g.Meta.Routes {
			assert.True(t, r.Route == "/storage/avatars" || strings.HasPrefix(r.Route, "/storage/avatars/"), r.Route)
			if strings.HasSuffix(g.Name, ":read") || strings.HasSuffix(g.Name, ":read.own") {
				assert.Equal(t, http.MethodGet, r.Method, "read grants only download and list")
			} else {
				assert.NotEqual(t, http.MethodGet, r.Method, "write grants never download")
			}
		}
	}
	assert.ElementsMatch(t, []string{
		"storage.avatars:read", "storage.avatars:read.own", "storage.avatars:write", "storage.avatars:write.own",
	}, names)
}

// ---- Roles & rules ----

// gridAuth holds roles and their grants like sereni-auth does, and records grant changes
type gridAuth struct {
	appauth.AuthClient
	grants  map[string]map[string]bool
	added   map[string][]string
	removed map[string][]string
	made    []string // grants created
}

func newGridAuth(grants map[string][]string) *gridAuth {
	g := &gridAuth{grants: map[string]map[string]bool{}, added: map[string][]string{}, removed: map[string][]string{}}
	for role, names := range grants {
		g.grants[role] = map[string]bool{}
		for _, n := range names {
			g.grants[role][n] = true
		}
	}
	return g
}

func (g *gridAuth) Configured() bool { return true }
func (g *gridAuth) ListApplicationRoles(context.Context, string, string) ([]sereniauth.Role, error) {
	var out []sereniauth.Role
	for name := range g.grants {
		out = append(out, sereniauth.Role{Name: name})
	}
	return out, nil
}
func (g *gridAuth) ListRoleGrants(_ context.Context, _, _, role string) ([]sereniauth.Grant, error) {
	var out []sereniauth.Grant
	for n := range g.grants[role] {
		out = append(out, sereniauth.Grant{Name: n})
	}
	return out, nil
}
func (g *gridAuth) AddRoleGrants(_ context.Context, _, _, role string, names []string) error {
	g.added[role] = append(g.added[role], names...)
	for _, n := range names {
		g.grants[role][n] = true
	}
	return nil
}
func (g *gridAuth) RemoveRoleGrants(_ context.Context, _, _, role string, names []string) error {
	g.removed[role] = append(g.removed[role], names...)
	for _, n := range names {
		delete(g.grants[role], n)
	}
	return nil
}

func developer(t *testing.T, auth appauth.AuthClient) (sqlmock.Sqlmock, appauth.Developer) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return m, appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), nil)
}

const ordersSynced = `[{"id":"t1","resource":"orders_1765000000_ab12"}]`

// expectGrid is what building the grid reads from SereniBase: app, tables, folders and base settings
func expectGrid(m sqlmock.Sqlmock, synced string) {
	expectApp(m, "on", "in_step", synced)
	expectTables(m, orders)
	expectFolders(m)
	m.ExpectQuery(baseSettingsQuery).WithArgs(baseID).
		WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow("[]", "[]", `["editor"]`, true))
}

func expectOn(m sqlmock.Sqlmock) {
	expectBase(m)
	expectRealm(m, "on")
	expectApp(m, "on", "in_step", ordersSynced)
}

func sorted(v []string) []string { sort.Strings(v); return v }

func TestGetRulesBuildsTheGrid(t *testing.T) {
	auth := newGridAuth(map[string][]string{
		"anonymous":     {},
		"authenticated": {"orders_1765000000_ab12:read.own", "base:read"},
		"editor":        {"orders_1765000000_ab12:read", "orders_1765000000_ab12:write"},
	})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, ordersSynced)

	got, err := dev.GetRules(context.Background(), schema, baseID)
	require.NoError(t, err)
	require.Len(t, got.Roles, 3)
	assert.Equal(t, []string{"anonymous", "authenticated", "editor"}, []string{got.Roles[0].Name, got.Roles[1].Name, got.Roles[2].Name}, "built-in roles first")
	assert.True(t, got.Roles[0].Builtin)
	assert.True(t, got.Roles[2].Default, "editor is a default role")
	assert.Equal(t, dto.RuleCell{Read: "own", Write: "none"}, got.Cells["authenticated"]["t1"])
	assert.Equal(t, dto.RuleCell{Read: "all", Write: "all"}, got.Cells["editor"]["t1"])
	assert.Equal(t, dto.RuleCell{Read: "none", Write: "none"}, got.Cells["anonymous"]["t1"])
	require.Len(t, got.Tables, 1)
	assert.True(t, got.Tables[0].Supported)
	assert.False(t, got.Tables[0].Pending)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestUpdateRulesSwapsScopeAndAddsBaseRead(t *testing.T) {
	auth := newGridAuth(map[string][]string{
		"anonymous":     {},
		"authenticated": {"orders_1765000000_ab12:read"},
	})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, ordersSynced)
	expectTables(m, orders)
	expectGrid(m, ordersSynced) // the answer

	got, err := dev.UpdateRules(context.Background(), schema, baseID, dto.UpdateAppRulesRequest{Changes: []dto.RuleChange{
		{Role: "authenticated", Kind: "table", Target: "t1", Read: "own", Write: "own"},
		{Role: "anonymous", Kind: "table", Target: "t1", Read: "all"},
	}})
	require.NoError(t, err)

	assert.Equal(t, []string{"orders_1765000000_ab12:read"}, auth.removed["authenticated"], "all is detached when own is chosen")
	assert.Equal(t, []string{"base:read", "orders_1765000000_ab12:read.own", "orders_1765000000_ab12:write.own"}, sorted(auth.added["authenticated"]))
	assert.Equal(t, []string{"base:read", "orders_1765000000_ab12:read"}, sorted(auth.added["anonymous"]), "reading a table also lists the tables")
	assert.Equal(t, dto.RuleCell{Read: "own", Write: "own"}, got.Cells["authenticated"]["t1"])
	assert.Equal(t, dto.RuleCell{Read: "all", Write: "none"}, got.Cells["anonymous"]["t1"])
	require.NoError(t, m.ExpectationsWereMet())
}

func refusal(t *testing.T, err error) *app_errors.APIError {
	t.Helper()
	var apiErr *app_errors.APIError
	require.True(t, errors.As(err, &apiErr), "an APIError, got %v", err)
	return apiErr
}

func TestUpdateRulesRefusesOwnRowsForAnonymous(t *testing.T) {
	auth := newGridAuth(map[string][]string{"anonymous": {}, "authenticated": {}})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, ordersSynced)
	expectTables(m, orders)

	_, err := dev.UpdateRules(context.Background(), schema, baseID, dto.UpdateAppRulesRequest{Changes: []dto.RuleChange{
		{Role: "anonymous", Kind: "table", Target: "t1", Read: "own"},
	}})
	e := refusal(t, err)
	assert.Equal(t, http.StatusBadRequest, e.StatusCode)
	assert.Equal(t, "own_rows_for_anonymous", e.Code)
	assert.Empty(t, auth.added, "nothing is sent to the login service")
}

func TestUpdateRulesRefusesTablesWaitingToSync(t *testing.T) {
	auth := newGridAuth(map[string][]string{"anonymous": {}, "authenticated": {}})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, "[]") // Orders not synced yet
	expectTables(m, orders)

	_, err := dev.UpdateRules(context.Background(), schema, baseID, dto.UpdateAppRulesRequest{Changes: []dto.RuleChange{
		{Role: "authenticated", Kind: "table", Target: "t1", Read: "all"},
	}})
	e := refusal(t, err)
	assert.Equal(t, http.StatusConflict, e.StatusCode)
	assert.Equal(t, "grants_pending", e.Code)
	assert.Empty(t, auth.added)
}

func TestUpdateRulesRefusesUnknownRole(t *testing.T) {
	auth := newGridAuth(map[string][]string{"anonymous": {}, "authenticated": {}})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, ordersSynced)
	expectTables(m, orders)

	_, err := dev.UpdateRules(context.Background(), schema, baseID, dto.UpdateAppRulesRequest{Changes: []dto.RuleChange{
		{Role: "ghost", Kind: "table", Target: "t1", Read: "all"},
	}})
	assert.Equal(t, "role_not_found", refusal(t, err).Code)
}

func TestRulesNeedTheApiOn(t *testing.T) {
	auth := newGridAuth(map[string][]string{})
	m, dev := developer(t, auth)
	expectBase(m)
	expectRealm(m, "on")
	expectApp(m, "off", "in_step", "[]")

	_, err := dev.GetRules(context.Background(), schema, baseID)
	assert.ErrorIs(t, err, app_errors.AppAuthNotOn)
}

// ---- App users ----

// userAuth answers the user list with users of every status, filtered on enabled like sereni-auth
type userAuth struct {
	appauth.AuthClient
	query sereniauth.UserQuery
}

func (u *userAuth) Configured() bool { return true }
func (u *userAuth) ListUsers(_ context.Context, _ string, q sereniauth.UserQuery) (sereniauth.UserPage, error) {
	u.query = q
	all := []sereniauth.User{
		{ID: "a", Email: "a@x.io", Enabled: true, EmailVerified: true},
		{ID: "u", Email: "u@x.io", Enabled: true},
		{ID: "p", Email: "p@x.io", PendingActivation: true},
		{ID: "b", Email: "b@x.io", EmailVerified: true},
	}
	page := sereniauth.UserPage{Page: 1, PageSize: 20}
	for _, x := range all {
		if q.Enabled == nil || *q.Enabled == x.Enabled {
			page.Items = append(page.Items, x)
		}
	}
	return page, nil
}

// expectNoApps: the workspace has no app that is on, so users carry no roles
func expectNoApps(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`FROM "public".base_auth_app a JOIN "public".bases b`)).WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"b", "t", "c"}))
}

func TestListUsersNarrowsToTheExactStatus(t *testing.T) {
	for status, want := range map[string][]string{"active": {"a", "u"}, "pending": {"p"}, "blocked": {"b"}} {
		t.Run(status, func(t *testing.T) {
			auth := &userAuth{}
			m, dev := developer(t, auth)
			expectRealm(m, "on")
			expectNoApps(m)

			got, err := dev.ListUsers(context.Background(), schema, wsID, "", "", status, 1, 20)
			require.NoError(t, err)
			require.NotNil(t, auth.query.Enabled, "sereni-auth filters on enabled first")
			var ids []string
			for _, u := range got.Items {
				ids = append(ids, u.ID)
				assert.Equal(t, status, u.Status)
				assert.Equal(t, u.ID == "a" || u.ID == "b", u.EmailVerified, "shown apart from the status")
			}
			assert.Equal(t, want, ids)
		})
	}
	t.Run("all", func(t *testing.T) {
		auth := &userAuth{}
		m, dev := developer(t, auth)
		expectRealm(m, "on")
		expectNoApps(m)
		got, err := dev.ListUsers(context.Background(), schema, wsID, "", "", "", 1, 20)
		require.NoError(t, err)
		assert.Nil(t, auth.query.Enabled)
		assert.Len(t, got.Items, 4)
	})
}
