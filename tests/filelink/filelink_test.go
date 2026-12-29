// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package filelink_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	id      = "0a1b2c3d-1111-4222-8333-444455556666"
	otherID = "0a1b2c3d-1111-4222-8333-444455557777"
	host    = "https://api.example.com"
)

func signer(t *testing.T) *filelink.Signer {
	t.Helper()
	s, err := filelink.NewSigner("a-secret", host+"/", "")
	require.NoError(t, err)
	return s
}

// parts splits a signed link into its path, exp and sig
func parts(t *testing.T, link string) (string, string, string) {
	t.Helper()
	u, err := url.Parse(link)
	require.NoError(t, err)
	return u.Path, u.Query().Get("exp"), u.Query().Get("sig")
}

func TestSignedLinkWorksForItsOwnFileOnly(t *testing.T) {
	s := signer(t)
	link := s.URL(filelink.Path(id))
	require.True(t, strings.HasPrefix(link, host+filelink.PathPrefix+id+"?exp="), link)
	path, exp, sig := parts(t, link)

	assert.True(t, s.Verify(path, exp, sig))
	assert.False(t, s.Verify(filelink.Path(otherID), exp, sig), "another file")
	assert.False(t, s.Verify(filelink.ThumbPath(id), exp, sig), "the thumbnail has a link of its own")
	assert.False(t, s.Verify(path, "99999999999", sig), "a later expiry")
	assert.False(t, s.Verify(path, "1000", sig), "expired")
	assert.False(t, s.Verify(path, exp, ""))
	assert.False(t, s.Verify(path, "", sig))

	other, err := filelink.NewSigner("another-secret", host, "")
	require.NoError(t, err)
	assert.False(t, other.Verify(path, exp, sig), "signed with another secret")
}

func TestWithoutASecretEachSignerHasItsOwn(t *testing.T) {
	a, err := filelink.NewSigner(" ", host, "")
	require.NoError(t, err)
	b, err := filelink.NewSigner("", host, "")
	require.NoError(t, err)
	path, exp, sig := parts(t, a.URL(filelink.Path(id)))
	assert.True(t, a.Verify(path, exp, sig))
	assert.False(t, b.Verify(path, exp, sig))
}

func TestStripUndoesSignAll(t *testing.T) {
	s := signer(t)
	for _, stored := range []string{
		`{"url":"/api/v1/files/` + id + `","thumbnail_url":"/api/v1/files/` + id + `/thumb"}`,
		`{"html":"<img src=\"/api/v1/files/` + id + `\"> and text"}`,
		`{"url":"https://elsewhere.example.com/a.png","note":"/api/v1/files/not-an-id"}`,
	} {
		signed := s.SignAll(stored, "http://ignored")
		assert.Equal(t, stored, filelink.Strip(signed))
		assert.Equal(t, signed, s.SignAll(signed, ""), "signing twice is the same as once")
		// The way encoding/json writes an ampersand
		assert.Equal(t, stored, filelink.Strip(strings.ReplaceAll(signed, "&", `&`)))
	}
}

func TestAddressOfTheRequestIsUsedWithoutAPublicAddress(t *testing.T) {
	s, err := filelink.NewSigner("x", "", "http://fallback:8080")
	require.NoError(t, err)
	assert.Contains(t, s.SignAll(filelink.Path(id), "http://asked:1"), "http://asked:1/api/v1/files/")
	assert.Contains(t, s.URL(filelink.Path(id)), "http://fallback:8080/api/v1/files/")
}

func TestPaths(t *testing.T) {
	assert.True(t, filelink.IsPath(filelink.Path(id)))
	assert.True(t, filelink.IsPath(filelink.ThumbPath(id)))
	assert.False(t, filelink.IsPath(host+filelink.Path(id)))
	assert.False(t, filelink.IsPath("/api/v1/files/../users"))
	assert.Equal(t, "public/x/thumb_a.png", filelink.ThumbKey("public/x/a.png"))
}
