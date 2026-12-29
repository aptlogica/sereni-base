//go:build e2e

// Package e2e calls every endpoint of the base API as every kind of caller, against a real installation, and
// compares each answer with one written by hand. It uses HTTP only, as a customer's app would.
//
//	make test-e2e
//
// It makes a workspace of its own and deletes only that one. E2E_KEEP=1 keeps it, to look at after a failure.
package e2e

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type object = map[string]any
type list = []any

func setting(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

var (
	server     = strings.TrimRight(setting("E2E_URL", "http://localhost:18080"), "/")
	mailbox    = strings.TrimRight(setting("E2E_MAIL_URL", "http://localhost:18025"), "/")
	ownerToken string
	run        = fmt.Sprintf("%x", time.Now().UnixMilli())
	w          *world
)

// The suite's own stack. Another address has to be named in E2E_ALLOW as well, so it is never run by mistake
// against an installation that is in use.
var ownStack = []string{"localhost:18080", "127.0.0.1:18080"}

const (
	password = "Pass-word-12345"
	callback = "http://localhost:5173/callback"
	second   = "http://localhost:5173/other"
)

// app is a base with its API on
type app struct {
	id, publicID string
	public       string // its public key
	secret       string // may do everything
}

type user struct {
	id, email string
	caller
}

type world struct {
	workspace string
	app       *app // the base most tests use
	other     *app // a second base of the workspace
	tables    map[string]string
	a, b      user // both have the role tester
	noRole    user
	twoRoles  user // tester and wide
}

func email(name string) string { return name + "-" + run + "@e2e.test" }

func visitor(a *app) caller    { return caller{name: "visitor", key: a.public} }
func fullSecret(a *app) caller { return caller{name: "secret key", key: a.secret} }

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }

// failer lets the set-up use the same checks as the tests: a failure ends it
type failer struct{ testing.TB }

func (failer) Helper()                      {}
func (failer) Fatal(args ...any)            { panic(fmt.Sprint(args...)) }
func (failer) Fatalf(f string, args ...any) { panic(fmt.Sprintf(f, args...)) }
func (failer) Errorf(f string, args ...any) { panic(fmt.Sprintf(f, args...)) }

func runSuite(m *testing.M) (code int) {
	address, err := url.Parse(server)
	if err != nil {
		fmt.Println("E2E_URL:", err)
		return 1
	}
	allowed := false
	for _, host := range append(ownStack, os.Getenv("E2E_ALLOW")) {
		allowed = allowed || host == address.Host
	}
	if !allowed {
		fmt.Printf("The suite makes and deletes data, so it runs only against its own stack. To run it against %s, set E2E_ALLOW=%s too.\n", address.Host, address.Host)
		return 1
	}
	defer func() {
		if problem := recover(); problem != nil {
			fmt.Println("Set-up failed:", problem)
			code = 1
		}
		if err := removeWorkspace(); err != nil {
			fmt.Println("Clean-up failed:", err)
			code = 1
		}
	}()
	setUp(failer{})
	return m.Run()
}

func setUp(t testing.TB) {
	signIn(t)
	w = &world{tables: map[string]string{}}

	w.workspace = idOf(t, owner(t, "POST", "/workspace/create", object{"title": "E2E " + run}))
	owner(t, "POST", "/workspace/"+w.workspace+"/app-auth", nil).must(t, 200)
	owner(t, "PATCH", "/workspace/"+w.workspace+"/app-auth/settings",
		object{"signup_enabled": true, "app_access": "every_app"}).must(t, 200)
	w.app = newApp(t, "Main")
	w.other = newApp(t, "Other")
	for _, role := range []string{"tester", "wide"} {
		owner(t, "POST", "/base/"+w.app.id+"/app-roles", object{"name": role}).must(t, 200)
	}
	w.a = newUser(t, w.app, "asha", "tester")
	w.b = newUser(t, w.app, "ben", "tester")
	w.noRole = newUser(t, w.app, "nora")
	w.twoRoles = newUser(t, w.app, "tara", "tester", "wide")
}

func signIn(t testing.TB) {
	a := send(t, "owner", "POST", server+"/api/v1/auth/login", nil, object{
		"email":    setting("E2E_OWNER_EMAIL", "owner@e2e.test"),
		"password": setting("E2E_OWNER_PASSWORD", "E2e-Owner-Passw0rd"),
	}).must(t, 200)
	var out struct {
		AccessToken string `json:"access_token"`
		Token       struct {
			AccessToken string `json:"access_token"`
		} `json:"token"`
	}
	a.into(t, &out)
	if ownerToken = out.AccessToken; ownerToken == "" {
		ownerToken = out.Token.AccessToken
	}
	if ownerToken == "" {
		t.Fatal("the owner's login gave no token")
	}
}

func idOf(t testing.TB, a answer) string {
	t.Helper()
	if a.status != http.StatusOK && a.status != http.StatusCreated {
		t.Fatal(a)
	}
	var out struct {
		ID string `json:"id"`
	}
	a.into(t, &out)
	if out.ID == "" {
		t.Fatalf("%s: no id in the answer", a)
	}
	return out.ID
}

// newApp makes a base with its API, app login and keys
func newApp(t testing.TB, title string) *app {
	t.Helper()
	var form bytes.Buffer
	fields := multipart.NewWriter(&form)
	_ = fields.WriteField("title", title+" "+run)
	_ = fields.WriteField("workspace_id", w.workspace)
	_ = fields.Close()
	made := send(t, "owner", "POST", server+"/api/v1/base/create",
		map[string]string{"Authorization": "Bearer " + ownerToken, "Content-Type": fields.FormDataContentType()}, form.Bytes())
	a := &app{id: idOf(t, made)}

	owner(t, "POST", "/base/"+a.id+"/api/enable", nil).must(t, 200)
	owner(t, "POST", "/base/"+a.id+"/app-auth", nil).must(t, 200)
	owner(t, "PATCH", "/base/"+a.id+"/api/settings", object{
		"base_management": object{"enabled": true}, "user_management": object{"enabled": true}}).must(t, 200)
	owner(t, "PATCH", "/base/"+a.id+"/app-auth/settings", object{"redirect_urls": list{callback, second}}).must(t, 200)
	var api struct {
		PublicID string `json:"public_id"`
	}
	owner(t, "GET", "/base/"+a.id+"/api", nil).must(t, 200).into(t, &api)
	a.publicID = api.PublicID
	a.public = newKey(t, a, object{"kind": "public"})
	a.secret = newKey(t, a, object{"kind": "secret", "schema_write": true, "users_manage": true})
	return a
}

func newKey(t testing.TB, a *app, settings object) string {
	t.Helper()
	key, _ := newKeyWithID(t, a, settings)
	return key
}

func newKeyWithID(t testing.TB, a *app, settings object) (key, id string) {
	t.Helper()
	settings["name"] = fmt.Sprintf("key %d", time.Now().UnixNano())
	var out struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
		Secret string `json:"secret"`
	}
	made := owner(t, "POST", "/base/"+a.id+"/api-keys", settings)
	if made.status/100 != 2 {
		t.Fatal(made)
	}
	made.into(t, &out)
	return out.Secret, out.Key.ID
}

// newUser makes an app user with a password and signs them in
func newUser(t testing.TB, a *app, name string, roles ...string) user {
	t.Helper()
	u := makeUser(t, a, name, roles...)
	u.token, _ = login(t, a, u.email, password)
	return u
}

func makeUser(t testing.TB, a *app, name string, roles ...string) user {
	t.Helper()
	u := user{email: email(name), caller: caller{name: name, key: a.public}}
	if roles == nil {
		roles = []string{}
	}
	made := owner(t, "POST", "/workspace/"+w.workspace+"/app-users", object{
		"email": u.email, "password": password, "first_name": name, "last_name": "Test", "base_id": a.id, "roles": roles})
	u.id = idOf(t, made)
	return u
}

// newTable makes a table through the base management API and returns its ID
func newTable(t testing.TB, a *app, name string, columns ...object) string {
	t.Helper()
	return idOf(t, fullSecret(a).on(t, a, "POST", "/tables", object{"name": name, "columns": columns}))
}

func column(title, uidt string) object { return object{"title": title, "uidt": uidt} }

type rule struct{ role, table, read, write string }

func (r rule) change(kind string) object {
	target := r.table
	if kind == "table" {
		target = plainID(target)
	}
	return object{"role": r.role, "kind": kind, "target": target, "read": r.read, "write": r.write}
}

// plainID is the ID as SereniBase's own API writes it: tbl_3f2a… there is the UUID 3f2a…
func plainID(id string) string {
	_, h, ok := strings.Cut(id, "_")
	if !ok || len(h) != 32 {
		return id
	}
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// giveRules saves Roles & rules of tables, named by ID
func giveRules(t testing.TB, a *app, rules ...rule) {
	t.Helper()
	saveRules(t, a, "table", rules...).must(t, 200)
}

func saveRules(t testing.TB, a *app, kind string, rules ...rule) answer {
	t.Helper()
	changes := list{}
	for _, r := range rules {
		changes = append(changes, r.change(kind))
	}
	save := func() answer { return owner(t, "PUT", "/base/"+a.id+"/app-rules", object{"changes": changes}) }
	saved := save()
	if saved.code() == "grants_pending" || saved.status == http.StatusConflict {
		owner(t, "POST", "/base/"+a.id+"/app-auth/sync", nil).must(t, 200)
		saved = save()
	}
	return saved
}

func removeWorkspace() error {
	if w == nil || w.workspace == "" {
		return nil
	}
	if os.Getenv("E2E_KEEP") == "1" {
		fmt.Printf("Kept the workspace %q (%s).\n", "E2E "+run, w.workspace)
		return nil
	}
	req, _ := http.NewRequest("DELETE", server+"/api/v1/workspace/"+w.workspace, nil)
	req.Header.Set("Authorization", "Bearer "+ownerToken)
	res, err := web.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("delete workspace %s: %s", w.workspace, res.Status)
	}
	return nil
}
