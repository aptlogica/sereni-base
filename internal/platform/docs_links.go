// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/gin-gonic/gin"
)

// DocsLinkLife is how long the links of Developer > Documentation work
const DocsLinkLife = time.Hour

// DocsLink makes the links to a base's docs that work for this long, whether the docs are private or not
func DocsLink(signer *filelink.Signer, publicID string, life time.Duration) dto.DocsLinkResponse {
	expires, sig := signer.SignDocs(publicID, life)
	path := func(page string) string {
		return BasePath(publicID) + page + "?" + docsQuery(strconv.FormatInt(expires.Unix(), 10), sig)
	}
	return dto.DocsLinkResponse{Docs: path("/docs"), Redoc: path("/redoc"), OpenAPI: path("/openapi.json"), Postman: path("/postman.json"),
		ExpiresAt: expires.UTC()}
}

func docsQuery(exp, sig string) string {
	return url.Values{"exp": {exp}, "sig": {sig}}.Encode()
}

const docsPrivateMessage = "The API docs of this base are private. Open them in SereniBase under Developer > Documentation, ask the base's owner for a link, or send a secret key in the X-Api-Key header."

const docsPrivatePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Private API docs</title>
<style>body{font:16px/1.5 sans-serif;max-width:36rem;margin:15vh auto;padding:0 1rem;color:#1f2937}h1{font-size:1.4rem}</style></head>
<body><h1>These API docs are private</h1>
<p>Open them in SereniBase under <b>Developer &gt; Documentation</b>. Links work for a limited time, so an old one or a bookmark stops working.</p>
<p>No SereniBase account? Ask the owner of the base for a link.</p></body></html>
`

// requireDocsAccess guards the docs of a base with private docs: a signed link, or a secret key for tools that
// download the OpenAPI or Postman file
func (a *API) requireDocsAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		base := currentBase(c)
		c.Header("Referrer-Policy", "no-referrer") // the address of a page may be a link that opens it
		if !base.Settings.Docs.Private || (a.links != nil && a.links.VerifyDocs(base.PublicID, c.Query("exp"), c.Query("sig"))) {
			c.Next()
			return
		}
		if key, _ := credentials(c); key != "" && a.access != nil {
			access, ok, err := a.access.CheckKey(c.Request.Context(), a.schema, base.ID, key)
			if err != nil {
				respondError(c, err)
				return
			}
			if ok && access.Secret {
				if a.countSecretKey(c, key) {
					c.Next()
				}
				return
			}
		}
		if strings.HasSuffix(c.FullPath(), "docs") || strings.HasSuffix(c.FullPath(), "redoc") {
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusUnauthorized, "text/html; charset=utf-8", []byte(docsPrivatePage))
			c.Abort()
			return
		}
		respondError(c, NewError(CodeUnauthorized, docsPrivateMessage))
	}
}
