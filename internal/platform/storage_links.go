// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com
package platform

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/gin-gonic/gin"
)

// Links to stored files that need no API key, so a page can use them in <img src>:
//   - every file of a public folder, at /{bs}/files/{folder}/{path}, for as long as the folder is public
//   - any other file, at the same address with an expiry and a signature. Whoever may read the file can ask for
//     one (?link=true), and it works for up to an hour.
//
// A signature covers the stored object, so the link stops working when the file is replaced or deleted: a file
// someone else uploads to the same path later is never shown through an old link.

// publicFileSeconds is how long browsers keep a public file. A folder made private is still shown that long
// where it was loaded before.
const publicFileSeconds = 300

// filesPerCall is how many files one visitor may load for each request their limit allows: a page of records
// shows many images
const filesPerCall = 10

func (a *API) registerFileLinks(bs *gin.RouterGroup) {
	bs.GET("/files/:folder/*path", a.limitFiles(), a.openFile)
}

// limitFiles counts files apart from the API calls, so the images of a page don't use up a visitor's requests
func (a *API) limitFiles() gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := a.limits.Visitor * filesPerCall
		q := a.limits.counter.Take("files "+visitorKey(c), limit)
		if q.OK {
			if all := a.limits.counter.Take("base files "+currentBase(c).ID, a.limits.base); !all.OK {
				q = all
			}
		}
		if !q.OK {
			respondLimited(c, q.RetryAfter, "Too many files were loaded. Try again after the time in Retry-After.")
			return
		}
		c.Next()
	}
}

var errBadFileLink = NewError(CodeForbidden, "This file link is not valid or has expired. Ask the API for a new one.")

// GET /files/{folder}/{path}: the file of a public folder, or of any folder with a signed link
func (a *API) openFile(c *gin.Context) {
	c.Header("Cache-Control", "no-store") // replaced below when the file is sent
	if a.files == nil || a.links == nil {
		respondError(c, errStorageDown)
		return
	}
	base := currentBase(c)
	sc, err := a.storageSettings(c.Request.Context(), base.ID, c.Param("folder"), storageRead)
	if err == nil {
		sc.path, err = filePath(c.Param("path"), true)
	}
	if err != nil {
		respondError(c, err)
		return
	}
	file, err := a.findFile(c.Request.Context(), base.ID, sc)
	if err != nil {
		// Without a valid link, a visitor doesn't learn which files a private folder has
		if !sc.public && asNotFound(err) {
			err = errBadFileLink
		}
		respondError(c, err)
		return
	}
	cache := fmt.Sprintf("public, max-age=%d", publicFileSeconds)
	if !sc.public {
		left, ok := a.links.VerifyFile(base.ID, sc.folder, sc.path, file.key, c.Query("exp"), c.Query("sig"))
		if !ok {
			respondError(c, errBadFileLink)
			return
		}
		cache = fmt.Sprintf("private, max-age=%d", int(left/time.Second))
	}
	// The stored object never changes, so its key says whether the browser's copy is still the file
	etag := `"` + file.key[strings.LastIndex(file.key, "/")+1:] + `"`
	if c.GetHeader("If-None-Match") == etag {
		c.Header("Cache-Control", cache)
		c.Header("ETag", etag)
		c.Status(http.StatusNotModified)
		return
	}
	a.sendFile(c, sc, file, func() string {
		c.Header("Cache-Control", cache)
		c.Header("ETag", etag)
		if filelink.Inline(file.contentType) {
			return "inline"
		}
		return "attachment"
	})
}

// addLink puts the file's address in f: the lasting one of a public folder, or with signed one that expires
func (a *API) addLink(c *gin.Context, sc storageContext, f *storedFile, key string, signed bool) {
	if a.links == nil || !sc.public && !signed {
		return
	}
	base := currentBase(c)
	origin := a.links.PublicURL()
	if origin == "" {
		origin = requestOrigin(c)
	}
	parts := strings.Split(f.Path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	f.URL = origin + "/api/v1/" + base.PublicID + "/files/" + sc.folder + "/" + strings.Join(parts, "/")
	if !sc.public {
		expires, sig := a.links.SignFile(base.ID, sc.folder, f.Path, key)
		f.URL += fmt.Sprintf("?exp=%d&sig=%s", expires.Unix(), sig)
		f.URLExpiresAt = expires.UTC().Format(time.RFC3339)
	}
}

// wantsLink reads ?link=true
func (a *API) wantsLink(c *gin.Context) (bool, error) {
	switch c.Query("link") {
	case "", "false":
		return false, nil
	case "true":
		if a.links == nil {
			return false, errStorageDown
		}
		return true, nil
	}
	return false, badRequest("link must be true or false.")
}
