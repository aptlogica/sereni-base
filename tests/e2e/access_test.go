//go:build e2e

package e2e

import "testing"

// Who may use the app and through which role

func TestCombinedRoles(t *testing.T) {
	table := newTable(t, w.app, "combined", column("Name", "text"), column("Qty", "number"))
	of := add(t, w.app, table, "of ben", w.b.id)
	giveRules(t, w.app, rule{"tester", table, own, own}, rule{"wide", table, all, none})
	// The wider rule wins, for reading and writing on their own
	w.a.api(t, "GET", records(table)+"/"+of, nil).want(t, 404)
	w.twoRoles.api(t, "GET", records(table)+"/"+of, nil).want(t, 200)
	w.twoRoles.api(t, "PATCH", records(table)+"/"+of, object{"fields": object{"Name": "x"}}).want(t, 404)
	mine := idOf(t, w.twoRoles.api(t, "POST", records(table), object{"fields": object{"Name": "mine"}}).must(t, 201))
	w.twoRoles.api(t, "DELETE", records(table)+"/"+mine, nil).want(t, 200)

	// A user without a role has the rules of every signed-in user, and only those
	w.noRole.api(t, "GET", records(table), nil).want(t, 403)
	giveRules(t, w.app, rule{"authenticated", table, all, none})
	w.noRole.api(t, "GET", records(table), nil).want(t, 200)
	w.noRole.api(t, "POST", records(table), object{"fields": object{"Name": "x"}}).want(t, 403)
	visitor(w.app).api(t, "GET", records(table), nil).want(t, 403)

	// A removed rule holds from the next request on
	giveRules(t, w.app, rule{"authenticated", table, none, none})
	w.noRole.api(t, "GET", records(table), nil).want(t, 403)

	// What the user may do, as the API tells the app
	var may struct {
		UserID string   `json:"user_id"`
		Roles  []string `json:"roles"`
		Tables []struct{ ID, Read, Write string }
	}
	w.twoRoles.api(t, "GET", "/auth/permissions", nil).must(t, 200).into(t, &may)
	found := false
	for _, p := range may.Tables {
		if p.ID == table {
			found = p.Read == all && p.Write == own
		}
	}
	if !found || may.UserID != w.twoRoles.id {
		t.Errorf("permissions: %+v", may)
	}
	visitor(w.app).api(t, "GET", "/auth/permissions", nil).want(t, 200)
}

// Whether a signed-in user may also do what a visitor may is a setting of the base
func TestAnonymousForSignedIn(t *testing.T) {
	table := newTable(t, w.app, "for visitors", column("Name", "text"))
	giveRules(t, w.app, rule{"anonymous", table, all, none})
	set := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/base/"+w.app.id+"/app-auth/settings", object{"anonymous_for_signed_in": on}).must(t, 200)
	}
	defer set(true)
	set(true)
	w.noRole.api(t, "GET", records(table), nil).want(t, 200)
	set(false)
	w.noRole.api(t, "GET", records(table), nil).want(t, 403)
	visitor(w.app).api(t, "GET", records(table), nil).want(t, 200)
}

func TestListOfTables(t *testing.T) {
	a := newApp(t, "Empty")
	visitor(a).on(t, a, "GET", "/tables", nil).want(t, 403)
	table := newTable(t, a, "One", column("Name", "text"))
	giveRules(t, a, rule{"anonymous", table, all, none})
	visitor(a).on(t, a, "GET", "/tables", nil).want(t, 200)
}

// App access says who may use an app of the workspace. Adding a user to an app gives access to that app, so the user
// here was added to the other one.
func TestAppAccess(t *testing.T) {
	set := func(value string) {
		t.Helper()
		owner(t, "PATCH", "/workspace/"+w.workspace+"/app-auth/settings", object{"app_access": value}).must(t, 200)
	}
	table := newTable(t, w.app, "access", column("Name", "text"))
	giveRules(t, w.app, rule{"authenticated", table, all, none})
	elsewhere := newTable(t, w.other, "access", column("Name", "text"))
	giveRules(t, w.other, rule{"authenticated", elsewhere, all, none})
	defer set("every_app")

	guest := makeUser(t, w.other, "gita")
	guest.token, _ = login(t, w.other, guest.email, password)
	here := guest.caller
	here.key = w.app.public
	here.token, _ = login(t, w.app, guest.email, password)
	here.api(t, "GET", records(table), nil).want(t, 200)
	for _, value := range []string{"with_role", "chosen"} {
		set(value)
		w.a.api(t, "GET", records(table), nil).want(t, 200)
		here.api(t, "GET", records(table), nil).want(t, 403, "app_access_required")
		tryLogin(t, w.app, guest.email, password).want(t, 403, "app_access_required")
		guest.on(t, w.other, "GET", records(elsewhere), nil).want(t, 200)
	}
	set("every_app")
	here.api(t, "GET", records(table), nil).want(t, 200)
	// A token belongs to the app it was made for
	here.token = guest.token
	here.api(t, "GET", records(table), nil).want(t, 401)
}

// Through a link field only tables whose records the caller may all read
func TestLinkedTables(t *testing.T) {
	customers := newTable(t, w.app, "customers", column("Name", "text"), column("Qty", "number"))
	orders := newTable(t, w.app, "orders", column("Name", "text"),
		object{"title": "Customer", "uidt": "links", "meta": object{"relation": object{"with": customers, "type": "has-many"}}})
	customer := add(t, w.app, customers, "Acme", "")
	order := idOf(t, fullSecret(w.app).api(t, "POST", records(orders), object{"fields": object{"Name": "first", "Customer": list{customer}}}).must(t, 201))
	for read, want := range map[string]int{none: 403, own: 403, all: 200} {
		giveRules(t, w.app, rule{"tester", orders, all, all}, rule{"tester", customers, read, none})
		w.a.api(t, "GET", records(orders)+"/"+order, nil).want(t, 200)
		w.a.api(t, "GET", records(orders)+"?expand=Customer", nil).want(t, want)
		w.a.api(t, "GET", records(orders)+"/"+order+"?expand=Customer", nil).want(t, want)
		w.a.api(t, "GET", records(orders)+"?filter[Customer.Name]=Acme", nil).want(t, want)
		w.a.api(t, "POST", records(orders)+"/query", object{"where": object{"field": "Customer.Name", "value": "Acme"}}).want(t, want)
		// Linking needs the right to read what is linked
		got := w.a.api(t, "POST", records(orders), object{"fields": object{"Name": "linked", "Customer": list{customer}}})
		if refused := got.status/100 == 4; refused != (read != all) || (!refused && got.status != 201) {
			t.Errorf("%s with read %s of the linked table", got, read)
		}
		if got.status/100 == 4 {
			left := fullSecret(w.app).api(t, "GET", records(orders)+"?filter[Name]=linked&count=true", nil).must(t, 200)
			if *left.Meta.Total != 0 {
				t.Errorf("%s: the record was saved without its link", got)
			}
		} else {
			fullSecret(w.app).api(t, "DELETE", records(orders)+"/"+idOf(t, got), nil).want(t, 200)
		}
	}
}

// Another website can't use a public key once the owner has named the allowed ones
func TestAllowedOrigins(t *testing.T) {
	a := w.other
	table := newTable(t, a, "origins", column("Name", "text"))
	giveRules(t, a, rule{"anonymous", table, all, none})
	from := func(origin string) answer {
		return visitor(a).with("Origin", origin).on(t, a, "GET", records(table), nil)
	}
	from("https://anywhere.example").want(t, 200)
	owner(t, "PATCH", "/base/"+a.id+"/app-auth/settings", object{"allowed_origins": list{"https://shop.example"}}).must(t, 200)
	defer owner(t, "PATCH", "/base/"+a.id+"/app-auth/settings", object{"allowed_origins": list{}})
	from("https://shop.example").want(t, 200)
	from("https://anywhere.example").want(t, 403, "forbidden")
	fullSecret(a).with("Origin", "https://anywhere.example").on(t, a, "GET", records(table), nil).want(t, 200)
}
