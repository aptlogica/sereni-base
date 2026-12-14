package appauth_test

import (
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGrantResource(t *testing.T) {
	r, ok := appauth.GrantResource("orders_1765000000_ab12")
	assert.True(t, ok)
	assert.Equal(t, "orders_1765000000_ab12", r)

	for _, bad := range []string{"_legacy_1", "Orders", "", strings.Repeat("a", 91)} {
		_, ok := appauth.GrantResource(bad)
		assert.False(t, ok, bad)
	}
	_, ok = appauth.GrantResource(strings.Repeat("a", 90))
	assert.True(t, ok, "90 + len(:write.own) = 100")
}

func TestTableGrants(t *testing.T) {
	grants := appauth.TableGrants("orders_1", "Orders")
	require.Len(t, grants, 4)
	names := []string{}
	for _, g := range grants {
		names = append(names, g.Name)
		require.NotNil(t, g.Meta)
		for _, r := range g.Meta.Routes {
			assert.True(t, strings.HasPrefix(r.Route, "/tables/orders_1"), r.Route)
			assert.LessOrEqual(t, len(r.Route), 256)
		}
	}
	assert.Equal(t, appauth.TableGrantNames("orders_1"), names)
	assert.Equal(t, []string{"orders_1:read", "orders_1:read.own", "orders_1:write", "orders_1:write.own"}, names)
	// read and write open different routes; .own opens the same routes as its full grant
	assert.Equal(t, grants[0].Meta.Routes, grants[1].Meta.Routes)
	assert.Equal(t, grants[2].Meta.Routes, grants[3].Meta.Routes)
	assert.NotEqual(t, grants[0].Meta.Routes, grants[2].Meta.Routes)
}

func TestBaseGrant(t *testing.T) {
	g := appauth.BaseGrant()
	assert.Equal(t, "base:read", g.Name)
	require.Len(t, g.Meta.Routes, 1)
	assert.Equal(t, "/tables", g.Meta.Routes[0].Route)
}
