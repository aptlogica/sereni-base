package platform_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrivateDocs(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	signer, err := filelink.NewSigner("secret", "", "")
	require.NoError(t, err)
	r := gin.New()
	platform.NewAPI(db, "public", &fakeWriter{}, 600).WithAccess(&fakeAccess{}).WithFileLinks(signer).Register(r.Group("/api/v1"))
	m := &mockAPI{r: r, mock: mock, settings: `{"docs":{"private":true}}`}
	m.expectSchema()

	link := platform.DocsLink(signer, mockBS, time.Hour)
	query := link.Docs[strings.Index(link.Docs, "?"):]
	for _, page := range []string{"/docs", "/redoc", "/openapi.json", "/postman.json"} {
		code, body := m.send("GET", page, "")
		assert.Equal(t, http.StatusUnauthorized, code, page)
		assert.NotContains(t, body, "Orders")
		code, _ = m.send("GET", page, "", "X-Api-Key", publicKey)
		assert.Equal(t, http.StatusUnauthorized, code, "every visitor of an app has its public key")
		code, _ = m.send("GET", page+query, "")
		assert.Equal(t, http.StatusOK, code, page)
		code, _ = m.send("GET", page, "", "X-Api-Key", secretKey)
		assert.Equal(t, http.StatusOK, code, page)
	}
	_, body := m.send("GET", "/docs"+query, "")
	assert.Contains(t, body, "sig=", "the page opens the spec with the same link")

	for name, bad := range map[string]platformLink{
		"expired":      {mockBS, -time.Minute},
		"another base": {"bs_zzzzzzzzzz", time.Hour},
	} {
		l := platform.DocsLink(signer, bad.base, bad.life)
		code, _ := m.send("GET", "/openapi.json"+l.Docs[strings.Index(l.Docs, "?"):], "")
		assert.Equal(t, http.StatusUnauthorized, code, name)
	}
}

type platformLink struct {
	base string
	life time.Duration
}

func TestAllowedWebsites(t *testing.T) {
	access := &fakeAccess{origins: []string{"https://app.example.com"}, allow: map[string]bool{}}
	m := accessAPI(t, access)
	ask := func(key, origin string) (int, string) {
		return m.send("GET", "/auth/permissions", "", "X-Api-Key", key, "Origin", origin)
	}
	access.AppLogin = &accountAccess{fakeAccess: access}
	for origin, want := range map[string]int{"https://app.example.com": 200, "": 200, "http://example.com": 200, "https://other.example.com": 403, "null": 403} {
		code, body := ask(publicKey, origin)
		assert.Equal(t, want, code, "%q %s", origin, body)
	}
	code, _ := ask(secretKey, "https://other.example.com")
	assert.Equal(t, http.StatusBadRequest, code, "secret keys are for servers; the answer is about the call")
	access.origins = nil
	code, _ = ask(publicKey, "https://other.example.com")
	assert.Equal(t, http.StatusOK, code, "no list: every website")
}
