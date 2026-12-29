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
// The page remembers the API key and the signed-in app user until the tab is closed (sessionStorage), and has a box
// that logs an app user in, so a developer can try the calls as that user.
var swaggerUIPage = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<link rel="stylesheet" href="/swagger/swagger-ui.css">
<style>
#login { box-sizing: border-box; max-width: 1460px; margin: 0 auto; padding: 16px 20px 0; font: 14px sans-serif; color: #3b4151; }
#login form { display: flex; flex-wrap: wrap; gap: 8px; align-items: end; }
#login label { display: grid; gap: 4px; }
#login input { padding: 8px; min-width: 220px; border: 1px solid #8a8f98; border-radius: 4px; font: inherit; }
#login button { padding: 8px 16px; border: 1px solid #3b4151; border-radius: 4px; background: #fff; font: inherit; cursor: pointer; }
#login p { margin: 8px 0 0; }
</style>
</head>
<body>
<section id="login" aria-label="Try the API">
<form id="login-form">
<label>API key <input id="login-key" type="password" autocomplete="off" placeholder="pk_live_..." required></label>
<label>App user's email (optional) <input id="login-email" type="email" autocomplete="username"></label>
<label>Password <input id="login-password" type="password" autocomplete="current-password"></label>
<button type="submit">Use</button>
<button type="button" id="login-forget">Forget</button>
</form>
<p id="login-status" role="status">With only a public key you call the API as a visitor. Add an app user to call it as that user. Both are forgotten when you close this tab.</p>
</section>
<div id="swagger-ui"></div>
<script src="/swagger/swagger-ui-bundle.js"></script>
<script>
(function () {
  var store = {{.Base}} + ".docs-login";
  var byId = function (id) { return document.getElementById(id); };
  var say = function (text) { byId("login-status").textContent = text; };
  var read = function () { try { return JSON.parse(sessionStorage.getItem(store)) || {}; } catch (e) { return {}; } };
  var save = function (login) { try { sessionStorage.setItem(store, JSON.stringify(login)); } catch (e) {} };
  var use = function (login) {
    ui.authActions.logout(["ApiKey", "UserToken"]);
    if (login.key) ui.preauthorizeApiKey("ApiKey", login.key);
    if (login.token) ui.preauthorizeApiKey("UserToken", login.token);
    if (login.key) say(login.email ? "Calls are made as " + login.email + "." : "Calls are made with this key, without an app user.");
  };
  var ui = SwaggerUIBundle({url: {{.SpecURL}}, dom_id: "#swagger-ui", deepLinking: true, tryItOutEnabled: true,
    presets: [SwaggerUIBundle.presets.apis],
    onComplete: function () { var login = read(); byId("login-key").value = login.key || ""; if (login.key) use(login); }});

  byId("login-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var login = {key: byId("login-key").value.trim()}, email = byId("login-email").value.trim();
    if (!email) { save(login); use(login); return; }
    say("Logging in...");
    fetch("auth/login", {method: "POST", headers: {"Content-Type": "application/json", "X-Api-Key": login.key},
      body: JSON.stringify({email: email, password: byId("login-password").value})})
      .then(function (res) { return res.json(); })
      .then(function (body) {
        if (body.error) { say(body.error.message); return; }
        if (!body.data || !body.data.access_token) { say("The login gave no access token."); return; }
        byId("login-password").value = "";
        login.email = email;
        login.token = body.data.access_token;
        save(login);
        use(login);
      })
      .catch(function () { say("Could not reach the API. Try again."); });
  });
  byId("login-forget").addEventListener("click", function () {
    try { sessionStorage.removeItem(store); } catch (e) {}
    byId("login-form").reset();
    use({});
    say("Forgotten.");
  });
})();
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
	if err := page.Execute(&html, map[string]string{"Title": base.PublicID + " " + title, "SpecURL": specURL, "Base": base.PublicID}); err != nil {
		respondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", html.Bytes())
}
