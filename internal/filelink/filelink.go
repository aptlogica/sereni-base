// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package filelink makes the links browsers load stored files with. The storage bucket is private; a file is
// served by GET /api/v1/files/{asset id} to whoever has a link with a valid signature, because an <img> tag
// can't send a login token. The database stores the path only (Path). The signature, which expires, is added
// each time a link is returned to a client.
package filelink

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// PathPrefix starts the path of every stored file
	PathPrefix = "/api/v1/files/"
	thumbPart  = "/thumb"

	// Links expire at the end of a window, one window later than the current one: they last 1 to 2 hours, and
	// stay the same within a window, so browsers can cache the files.
	window = time.Hour
)

const uuidPattern = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

// linkPattern finds file links in JSON or plain text: a path or a whole URL, signed or not. JSON encoders may
// write & as &. Group 1 is the path.
var linkPattern = regexp.MustCompile(
	`(?:https?://[^"'\\\s<>?#]*)?(` + PathPrefix + uuidPattern + `(?:` + thumbPart + `\b)?)(?:\?exp=[0-9]+(?:&amp;|&|\\u0026)sig=[0-9a-f]+)?`)

var pathPattern = regexp.MustCompile(`^` + PathPrefix + `(` + uuidPattern + `)(` + thumbPart + `)?$`)

// Path is the stored form of the link to an asset's file
func Path(assetID string) string { return PathPrefix + assetID }

// ThumbPath is the stored form of the link to an asset's thumbnail
func ThumbPath(assetID string) string { return PathPrefix + assetID + thumbPart }

// ThumbKey is where the storage holds the thumbnail of the file at key
func ThumbKey(key string) string {
	dir, name := path.Split(key)
	return dir + "thumb_" + name
}

// IsPath tells whether s is the stored form of a link
func IsPath(s string) bool { return pathPattern.MatchString(s) }

// Mentions is a quick check whether text may hold file links
func Mentions(text []byte) bool { return strings.Contains(string(text), PathPrefix) }

// Strip turns every file link in text back into its stored form
func Strip(text string) string { return linkPattern.ReplaceAllString(text, "$1") }

// Signer signs links and checks their signatures
type Signer struct {
	secret    []byte
	publicURL string
	fallback  string
	now       func() time.Time
}

// NewSigner returns a Signer. publicURL is the address of this server for browsers; empty uses the address a
// request came to, or fallback where there is no request. Without a secret a random one is used: links then
// stop working when the server restarts, and don't work across servers.
func NewSigner(secret, publicURL, fallback string) (*Signer, error) {
	key := []byte(strings.TrimSpace(secret))
	if len(key) == 0 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("make a secret for file links: %w", err)
		}
	}
	trim := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	return &Signer{secret: key, publicURL: trim(publicURL), fallback: trim(fallback), now: time.Now}, nil
}

// PublicURL is the configured address of this server, or ""
func (s *Signer) PublicURL() string { return s.publicURL }

// URL returns the signed link for a stored path, at the configured address
func (s *Signer) URL(link string) string {
	base := s.publicURL
	if base == "" {
		base = s.fallback
	}
	return s.urlAt(base, link)
}

func (s *Signer) urlAt(base, link string) string {
	seconds := int64(window / time.Second)
	exp := (s.now().Unix()/seconds + 2) * seconds
	return fmt.Sprintf("%s%s?exp=%d&sig=%s", base, link, exp, s.sign(link, exp))
}

// SignAll signs every file link in text. base is used when no public address is configured.
func (s *Signer) SignAll(text, base string) string {
	if s.publicURL != "" {
		base = s.publicURL
	}
	return linkPattern.ReplaceAllStringFunc(text, func(link string) string {
		return s.urlAt(base, linkPattern.ReplaceAllString(link, "$1"))
	})
}

// Verify tells whether sig is the signature of link (a stored path) and exp, and exp has not passed
func (s *Signer) Verify(link, exp, sig string) bool {
	at, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || s.now().Unix() >= at {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.sign(link, at)))
}

// inlineTypes are the types a browser may show itself; any other file is downloaded, or it could run as a page
// of this server
var inlineTypes = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true, "application/pdf": true,
}

// Inline tells whether a browser may show a file of this type itself
func Inline(contentType string) bool { return inlineTypes[contentType] }

const (
	// fileLinkLife is how long a link to an app's stored file works at most
	fileLinkLife = time.Hour
	// fileLinkStep: links made within one step are the same, so browsers can cache the file
	fileLinkStep = 5 * time.Minute
)

// SignFile signs a link to a file of a base's storage folder. objectKey is the stored object, so the link is for
// this file only and not for one that replaces it. The link works for 55 to 60 minutes.
func (s *Signer) SignFile(baseID, folder, path, objectKey string) (expires time.Time, sig string) {
	expires = s.now().Truncate(fileLinkStep).Add(fileLinkLife)
	return expires, s.signFile(baseID, folder, path, objectKey, expires.Unix())
}

// VerifyFile checks what SignFile made, and returns how long the link still works
func (s *Signer) VerifyFile(baseID, folder, path, objectKey, exp, sig string) (left time.Duration, ok bool) {
	at, err := strconv.ParseInt(exp, 10, 64)
	if err != nil {
		return 0, false
	}
	left = time.Unix(at, 0).Sub(s.now())
	return left, left > 0 && hmac.Equal([]byte(sig), []byte(s.signFile(baseID, folder, path, objectKey, at)))
}

func (s *Signer) signFile(baseID, folder, path, objectKey string, exp int64) string {
	mac := hmac.New(sha256.New, s.secret)
	// No part can have a line break, so two different files never give the same text
	fmt.Fprintf(mac, "storage-link\n%s\n%s\n%s\n%s\n%d", baseID, folder, path, objectKey, exp)
	return hex.EncodeToString(mac.Sum(nil))
}

// SignDocs signs the docs pages of a base, by its public ID, for this long
func (s *Signer) SignDocs(publicID string, life time.Duration) (expires time.Time, sig string) {
	expires = s.now().Add(life).Truncate(time.Second)
	return expires, s.signDocs(publicID, expires.Unix())
}

// VerifyDocs checks what SignDocs made
func (s *Signer) VerifyDocs(publicID, exp, sig string) bool {
	at, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && s.now().Unix() < at && hmac.Equal([]byte(sig), []byte(s.signDocs(publicID, at)))
}

func (s *Signer) signDocs(publicID string, exp int64) string {
	mac := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(mac, "docs-link\n%s\n%d", publicID, exp)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Signer) sign(link string, exp int64) string {
	mac := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(mac, "file-link\n%s\n%d", link, exp)
	return hex.EncodeToString(mac.Sum(nil))
}
