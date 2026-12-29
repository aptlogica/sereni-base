//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Base management, queries, the docs, and what a base with its API off answers

func TestBaseManagement(t *testing.T) {
	a := newApp(t, "Schema")
	secret := fullSecret(a)
	do := func(method, path string, body any) answer { t.Helper(); return secret.on(t, a, method, path, body) }
	table := newTable(t, a, "Stock", column("Name", "text"), column("Qty", "number"))
	at := "/tables/" + table
	do("POST", "/tables", object{"name": "Stock"}).want(t, 409)
	do("PATCH", at, object{"name": "Goods"}).want(t, 200)
	do("GET", "/tables/Goods", nil).want(t, 200)
	do("GET", "/tables/missing", nil).want(t, 404)

	col := idOf(t, do("POST", at+"/columns", column("SKU", "text")).must(t, 201))
	do("PATCH", at+"/columns/"+col, object{"title": "Code"}).want(t, 200)
	do("PATCH", at+"/columns/"+col+"?dry_run=true", object{"uidt": "number"}).want(t, 200)
	do("POST", at+"/columns/reorder", object{"column": "Code", "before": "Name"}).want(t, 200)
	do("GET", at+"/columns", nil).want(t, 200)

	do("POST", records(table), object{"records": list{
		object{"fields": object{"Name": "a", "Code": "A1", "Qty": 1}}, object{"fields": object{"Name": "b", "Code": "A1", "Qty": 2}}}}).must(t, 201)
	unique := object{"title": "One code", "type": "unique", "columns": list{"Code"}}
	var check struct {
		Valid      bool
		Violations int
	}
	do("POST", at+"/constraints/check", unique).must(t, 200).into(t, &check)
	if check.Valid {
		t.Error("two records with one code would pass as unique")
	}
	do("POST", at+"/constraints", unique).want(t, 422)
	atLeast := func(n int) object {
		return object{"title": "Enough", "type": "check", "check": object{"where": object{"all": list{object{"column": "Qty", "op": "gte", "value": n}}}}}
	}
	con := idOf(t, do("POST", at+"/constraints", atLeast(0)).must(t, 201))
	do("GET", at+"/constraints", nil).want(t, 200)
	do("POST", records(table), object{"fields": object{"Name": "c", "Qty": -1}}).want(t, 422)
	do("PUT", at+"/constraints/"+con, atLeast(-5)).want(t, 200)
	do("POST", records(table), object{"fields": object{"Name": "c", "Qty": -1}}).want(t, 201)
	do("DELETE", at+"/constraints/"+con, nil).want(t, 200)

	do("DELETE", at+"/columns/"+col, nil).want(t, 409, "conflict") // it holds data
	do("DELETE", at+"/columns/"+col+"?force=true", nil).want(t, 200)
	do("GET", at+"/primary-key", nil).want(t, 200)
	do("PUT", at+"/primary-key", object{"columns": list{"Name"}}).want(t, 200)
	do("GET", records(table)+"/a", nil).want(t, 200)

	// Off: nothing can be changed, records work as before
	owner(t, "PATCH", "/base/"+a.id+"/api/settings", object{"base_management": object{"enabled": false}}).must(t, 200)
	do("POST", "/tables", object{"name": "No"}).want(t, 403, "feature_disabled")
	do("GET", at+"/constraints", nil).want(t, 403, "feature_disabled")
	do("GET", at, nil).want(t, 200)
	do("GET", records(table), nil).want(t, 200)
	owner(t, "PATCH", "/base/"+a.id+"/api/settings", object{"base_management": object{"enabled": true}}).must(t, 200)
	do("DELETE", at, nil).want(t, 200)
	do("GET", at, nil).want(t, 404)
}

// Own rows hold on every page, in totals, and with every way to find records
func TestQueriesKeepOwnRows(t *testing.T) {
	table := newTable(t, w.app, "queries", column("Name", "text"), column("Qty", "number"))
	giveRules(t, w.app, rule{"tester", table, own, own})
	for _, name := range []string{"red one", "red two", "blue one", "blue two", "green one"} {
		add(t, w.app, table, name, w.a.id)
		add(t, w.app, table, name+" of ben", w.b.id)
	}
	seen, cursor := "", ""
	for {
		page := w.a.api(t, "GET", records(table)+"?limit=2&sort=-Name&count=true&cursor="+url.QueryEscape(cursor), nil).must(t, 200)
		if *page.Meta.Total != 5 {
			t.Errorf("%s: total %d, want 5", page, *page.Meta.Total)
		}
		var recs []record
		page.into(t, &recs)
		for _, r := range recs {
			seen += r.Fields["Name"].(string) + ","
		}
		if cursor = page.Meta.NextCursor; cursor == "" {
			break
		}
	}
	if want := "red two,red one,green one,blue two,blue one,"; seen != want {
		t.Errorf("the pages hold %q, want %q", seen, want)
	}
	for query, want := range map[string]string{
		"search=red":                        "red one red two",
		"filter[Name][contains]=ben":        "",
		"filter[Name]=red+one+of+ben":       "",
		"filter[Name][in]=red+one,blue+one": "blue one red one",
		"where=" + url.QueryEscape(`{"match":"none","conditions":[{"field":"Name","op":"contains","value":"e"}]}`): "",
	} {
		if got := names(t, w.a.api(t, "GET", records(table)+"?"+query, nil).must(t, 200)); got != want {
			t.Errorf("%s gives %q, want %q", query, got, want)
		}
	}
	w.a.api(t, "GET", records(table)+"?filter[Missing]=1", nil).want(t, 400)
}

// A save on top of somebody else's change is refused when the app asks for that
func TestChangedSinceRead(t *testing.T) {
	table := newTable(t, w.app, "versions", column("Name", "text"), column("Qty", "number"))
	giveRules(t, w.app, rule{"tester", table, all, all})
	id := add(t, w.app, table, "v1", "")
	old, _ := saved(t, w.app, table, id)
	w.b.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "v2"}}).must(t, 200)
	w.a.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "v3"}, "if_updated_at": old.UpdatedAt}).want(t, 409, "record_changed")
	now, _ := saved(t, w.app, table, id)
	if now.Fields["Name"] != "v2" || now.UpdatedBy == nil || now.UpdatedBy.ID != w.b.id {
		t.Errorf("the record is %+v", now)
	}
	w.a.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "v3"}, "if_updated_at": now.UpdatedAt}).want(t, 200)
}

// Two users who send the same idempotency key don't get each other's answer
func TestIdempotencyKeys(t *testing.T) {
	table := newTable(t, w.app, "retries", column("Name", "text"))
	giveRules(t, w.app, rule{"tester", table, own, own})
	body := object{"fields": object{"Name": "once"}}
	send := func(who user, body object) answer {
		return who.with("Idempotency-Key", "retry-"+run).api(t, "POST", records(table), body)
	}
	first := idOf(t, send(w.a, body).must(t, 201))
	replay := send(w.a, body).want(t, 201)
	if idOf(t, replay) != first || replay.header.Get("Idempotent-Replayed") != "true" {
		t.Errorf("%s: the retry made another record", replay)
	}
	send(w.a, object{"fields": object{"Name": "other"}}).want(t, 409, "conflict")
	if idOf(t, send(w.b, body).must(t, 201)) == first {
		t.Error("ben got the record of ana")
	}
}

func TestDocs(t *testing.T) {
	a := w.other
	pages := []string{"/openapi.json", "/postman.json", "/docs", "/redoc"}
	nobody := caller{name: "no key"}
	private := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/base/"+a.id+"/api/settings", object{"docs": object{"private": on}}).must(t, 200)
	}
	defer private(true)
	for _, page := range pages {
		private(true)
		nobody.on(t, a, "GET", page, nil).want(t, 401)
		private(false)
		nobody.on(t, a, "GET", page, nil).want(t, 200)
	}
	private(true)
	var links map[string]string
	owner(t, "GET", "/base/"+a.id+"/api/docs-link", nil).must(t, 200).into(t, &links)
	for _, name := range []string{"docs", "redoc", "openapi", "postman"} {
		address := links[name]
		if strings.HasPrefix(address, "/") {
			address = server + address
		}
		send(t, "anyone with the link", "GET", address, nil, nil).want(t, 200)
	}
}

func TestUnknownBase(t *testing.T) {
	who := caller{name: "secret key", key: w.app.secret}
	who.on(t, &app{publicID: "bs_0000000000"}, "GET", "/tables", nil).want(t, http.StatusNotFound)
}
