//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"
)

// Login, and every email with its link, read from the test mailbox

func checkLink(t testing.TB, to string, after time.Time, subject, page, kind string) (token string) {
	t.Helper()
	link := linkIn(t, to, after, subject)
	if got := link.Scheme + "://" + link.Host + link.Path; got != page || link.Query().Get("type") != kind {
		t.Errorf("the email %q opens %s with type %q, want %s with %q", subject, got, link.Query().Get("type"), page, kind)
	}
	if token = link.Query().Get("token"); token == "" {
		t.Fatalf("the link in %q has no token", subject)
	}
	return token
}

func TestSignUpAndLogin(t *testing.T) {
	app := visitor(w.app)
	post := func(path string, body object) answer {
		t.Helper()
		return patiently(t, func() answer { return app.api(t, "POST", "/auth/"+path, body) })
	}
	signedIn := func(who caller, method, path string, body object) answer {
		t.Helper()
		return patiently(t, func() answer { return who.api(t, method, path, body) })
	}
	address, start := email("sara"), time.Now().Add(-2*time.Second)
	app.api(t, "GET", "/auth/user-profile", nil).want(t, 200)
	signup := object{"email": address, "password": password, "first_name": "Sara", "last_name": "Rao"}
	post("signup", object{"email": email("bad"), "password": password, "redirect_url": "https://elsewhere.example/x"}).want(t, 400, "redirect_not_allowed")
	post("signup", object{"email": email("bad"), "password": "short"}).want(t, 400)
	post("signup", signup).must(t, 201)
	post("signup", signup).want(t, 409, "user_exists")
	if got := post("login", object{"email": address, "password": password}); got.status == 200 {
		t.Errorf("%s: logged in before the email was verified", got)
	}

	first := checkLink(t, address, start, "confirm", callback, "verification")
	again := time.Now()
	post("resend-verification", object{"email": address, "redirect_url": second}).want(t, 200)
	token := checkLink(t, address, again, "confirm", second, "verification")
	post("verify-email", object{"token": "wrong"}).want(t, 400, "invalid_one_time_token")
	post("verify-email", object{"token": token}).want(t, 200)
	post("verify-email", object{"token": token}).want(t, 400, "invalid_one_time_token")
	if got := post("verify-email", object{"token": first}); got.status/100 != 4 {
		t.Errorf("%s: the older link still worked", got)
	}

	post("login", object{"email": address, "password": "Wrong-word-123"}).want(t, 401, "invalid_credentials")
	access, refresh := login(t, w.app, address, password)
	user := app
	user.name, user.token = "sara", access
	var info struct {
		Sub, Email string
	}
	user.api(t, "GET", "/auth/userinfo", nil).must(t, 200).into(t, &info)
	if info.Email != address {
		t.Errorf("userinfo is of %q", info.Email)
	}
	signedIn(user, "PATCH", "/auth/profile", object{"first_name": "Sarah"}).want(t, 200)
	signedIn(user, "PATCH", "/auth/profile", object{"email": "x@e2e.test"}).want(t, 400)
	signedIn(app, "PATCH", "/auth/profile", object{"first_name": "X"}).want(t, 401)

	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	post("refresh", object{"refresh_token": refresh}).must(t, 200).into(t, &tokens)
	user.token = tokens.AccessToken
	user.api(t, "GET", "/auth/userinfo", nil).want(t, 200)

	// A new password while signed in: the other devices are signed out
	_, elsewhere := login(t, w.app, address, password)
	signedIn(user, "POST", "/auth/change-password", object{"current_password": "Wrong-word-123", "new_password": password + "x"}).want(t, 401, "invalid_credentials")
	signedIn(user, "POST", "/auth/change-password", object{"current_password": password, "new_password": password + "x"}).must(t, 200).into(t, &tokens)
	user.token = tokens.AccessToken
	user.api(t, "GET", "/auth/userinfo", nil).want(t, 200)
	post("refresh", object{"refresh_token": elsewhere}).want(t, 401)
	tryLogin(t, w.app, address, password).want(t, 401, "invalid_credentials")

	post("logout", object{"refresh_token": tokens.RefreshToken}).want(t, 200)
	post("refresh", object{"refresh_token": tokens.RefreshToken}).want(t, 401)

	// A forgotten password. The answer doesn't tell whether the address has an account
	reset := time.Now()
	post("forgot-password", object{"email": email("nobody")}).want(t, 200)
	post("forgot-password", object{"email": address, "redirect_url": "https://elsewhere.example/x"}).want(t, 400, "redirect_not_allowed")
	post("forgot-password", object{"email": address, "redirect_url": second}).want(t, 200)
	token = checkLink(t, address, reset, "reset", second, "password-reset")
	post("password", object{"token": token, "new_password": password + "y"}).want(t, 200)
	post("password", object{"token": token, "new_password": password + "z"}).want(t, 400, "invalid_one_time_token")
	login(t, w.app, address, password+"y")
}

func TestSignUpCanBeTurnedOff(t *testing.T) {
	set := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/workspace/"+w.workspace+"/app-auth/settings", object{"signup_enabled": on}).must(t, 200)
	}
	defer set(true)
	set(false)
	patiently(t, func() answer {
		return visitor(w.app).api(t, "POST", "/auth/signup", object{"email": email("late"), "password": password, "first_name": "L", "last_name": "L"})
	}).want(t, 403, "signup_disabled")
}

func TestRedirectAddresses(t *testing.T) {
	a := newApp(t, "Redirects")
	set := func(addresses ...any) answer {
		t.Helper()
		return owner(t, "PATCH", "/base/"+a.id+"/app-auth/settings", object{"redirect_urls": append(list{}, addresses...)})
	}
	set("http://shop.example/callback").want(t, 400)
	set("javascript:alert(1)").want(t, 400)
	// An address is used exactly as it was saved, with or without a slash at the end
	set("https://shop.example/", "https://shop.example/callback/").must(t, 200)
	var saved struct {
		Base struct {
			RedirectURLs []string `json:"redirect_urls"`
		} `json:"base"`
	}
	owner(t, "GET", "/base/"+a.id+"/app-auth/settings", nil).must(t, 200).into(t, &saved)
	member := makeUser(t, a, "rita")
	for _, address := range saved.Base.RedirectURLs {
		at := time.Now()
		patiently(t, func() answer {
			return visitor(a).on(t, a, "POST", "/auth/forgot-password", object{"email": member.email, "redirect_url": address})
		}).want(t, 200)
		link := linkIn(t, member.email, at, "reset").String()
		if !strings.HasPrefix(link, address+"?") {
			t.Errorf("the link is %q..., want it to start with %s?", strings.SplitN(link, "token", 2)[0], address)
		}
	}
	// Without a redirect address there is nowhere for a link to go
	set().must(t, 200)
	patiently(t, func() answer {
		return visitor(a).on(t, a, "POST", "/auth/forgot-password", object{"email": member.email})
	}).want(t, 409, "no_redirect_address")
}

func TestUserManagement(t *testing.T) {
	secret := caller{name: "secret key for users", key: newKey(t, w.app, object{"kind": "secret", "users_manage": true})}
	secret.api(t, "POST", "/tables", object{"name": "refused"}).want(t, 403, "forbidden")
	address, start := email("uma"), time.Now()
	body := object{"email": address, "password": password, "first_name": "Uma", "last_name": "Test", "roles": list{"tester"}}
	id := idOf(t, secret.api(t, "POST", "/users", body).must(t, 201))
	secret.api(t, "POST", "/users", body).want(t, 409, "user_exists")
	secret.api(t, "POST", "/users", object{"email": email("x"), "password": password, "first_name": "X", "last_name": "X", "roles": list{"no-such-role"}}).want(t, 422)

	var one struct {
		Email, Status string
		Roles         []string
	}
	secret.api(t, "GET", "/users/"+id, nil).must(t, 200).into(t, &one)
	if one.Email != address || one.Status != "active" || strings.Join(one.Roles, " ") != "tester" {
		t.Errorf("the user is %+v", one)
	}
	var some []struct{ ID string }
	secret.api(t, "GET", "/users?search="+address, nil).must(t, 200).into(t, &some)
	if len(some) != 1 || some[0].ID != id {
		t.Errorf("the search found %+v", some)
	}
	secret.api(t, "GET", "/users/00000000-0000-4000-8000-000000000000", nil).want(t, 404)

	// Roles hold from the next request on
	table := newTable(t, w.app, "managed", column("Name", "text"))
	giveRules(t, w.app, rule{"wide", table, all, none})
	uma := caller{name: "uma", key: w.app.public}
	uma.token, _ = login(t, w.app, address, password)
	uma.api(t, "GET", records(table), nil).want(t, 403)
	secret.api(t, "PUT", "/users/"+id+"/roles", object{"roles": list{"wide", "tester"}}).want(t, 200)
	uma.api(t, "GET", records(table), nil).want(t, 200)
	secret.api(t, "PUT", "/users/"+id+"/roles", object{"roles": list{"no-such-role"}}).want(t, 422)
	uma.api(t, "GET", records(table), nil).want(t, 200)

	secret.api(t, "POST", "/users/"+id+"/block", nil).want(t, 200)
	tryLogin(t, w.app, address, password).want(t, 403)
	uma.api(t, "GET", records(table), nil).want(t, 401)
	secret.api(t, "POST", "/users/"+id+"/unblock", nil).want(t, 200)
	login(t, w.app, address, password)

	// An invited user chooses the password
	invited := email("ivy")
	secret.api(t, "POST", "/users", object{"email": invited, "invite": true, "first_name": "Ivy", "last_name": "Test"}).must(t, 201)
	token := checkLink(t, invited, start, "invited", callback, "invite")
	patiently(t, func() answer {
		return visitor(w.app).api(t, "POST", "/auth/password", object{"token": token, "new_password": password})
	}).want(t, 200)
	login(t, w.app, invited, password)

	set := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/base/"+w.app.id+"/api/settings", object{"user_management": object{"enabled": on}}).must(t, 200)
	}
	defer set(true)
	set(false)
	secret.api(t, "GET", "/users", nil).want(t, 403, "feature_disabled")
}
