// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"html/template"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Swagger UI's files are the ones swaggo/files embeds, which the router already serves at /swagger/.
// Developers enter the API key and an app user's access token under Authorize.
var swaggerUIPage = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<link rel="stylesheet" href="/swagger/swagger-ui.css">
</head>
<body>
<div id="swagger-ui"></div>
<script src="/swagger/swagger-ui-bundle.js"></script>
<script>
SwaggerUIBundle({url: {{.SpecURL}}, dom_id: "#swagger-ui", deepLinking: true, tryItOutEnabled: true,
  presets: [SwaggerUIBundle.presets.apis]});
</script>
</body>
</html>
`))

// redocScript is ReDoc 2.1.5 from npm, served by us so that the page works without internet
//
//go:embed redoc/redoc.standalone-2.1.5.js.gz
var redocScript []byte

const redocScriptPath = "/redoc/redoc-2.1.5.js"

var redocPage = template.Must(template.New("redoc").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>body { margin: 0; padding: 0; }</style>
</head>
<body>
<redoc spec-url="{{.SpecURL}}"></redoc>
<script src="redoc/redoc-2.1.5.js"></script>
</body>
</html>
`))

// GET /docs: Swagger UI for the base's spec
func (a *API) swaggerUI(c *gin.Context) { docsPage(c, swaggerUIPage, "API docs") }

// GET /redoc: ReDoc for the base's spec
func (a *API) redoc(c *gin.Context) { docsPage(c, redocPage, "API reference") }

// GET /redoc/redoc-2.1.5.js
func redocFile(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=31536000, immutable") // the version is in the name
	c.Header("Vary", "Accept-Encoding")
	const contentType = "application/javascript; charset=utf-8"
	if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
		c.Header("Content-Encoding", "gzip")
		c.Data(http.StatusOK, contentType, redocScript)
		return
	}
	zr, err := gzip.NewReader(bytes.NewReader(redocScript))
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Content-Type", contentType)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, zr) // our own embedded file
}

// docsPage renders a page that loads ./openapi.json
func docsPage(c *gin.Context, page *template.Template, title string) {
	base := currentBase(c)
	specURL := "openapi.json"
	if exp, sig := c.Query("exp"), c.Query("sig"); exp != "" && sig != "" {
		specURL += "?" + docsQuery(exp, sig) // the page's link opens the spec too
	}
	var html bytes.Buffer
	if err := page.Execute(&html, map[string]string{"Title": base.PublicID + " " + title, "SpecURL": specURL}); err != nil {
		respondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", html.Bytes())
}
