//go:build e2e

package e2e

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// The record rules: one table for each of the 9 combinations of read and write, called as two users with the same
// role. Every table holds a record of A, one of B and one nobody owns.

const (
	none = "none"
	own  = "own"
	all  = "all"
)

// expected answers, written by hand. ownRow, otherRow: the status for a record of the caller, and for one of
// somebody else or of nobody.
type readRule struct {
	table            int // GET /tables/{t} and /columns
	list             int
	sees             string // which records a list has
	ownRow, otherRow int
}

type writeRule struct {
	create           int
	ownRow, otherRow int
}

var reads = map[string]readRule{
	none: {table: 403, list: 403, sees: "", ownRow: 403, otherRow: 403},
	own:  {table: 200, list: 200, sees: "mine", ownRow: 200, otherRow: 404},
	all:  {table: 200, list: 200, sees: "ana ben nobody", ownRow: 200, otherRow: 200},
}

var writes = map[string]writeRule{
	none: {create: 403, ownRow: 403, otherRow: 403},
	own:  {create: 201, ownRow: 200, otherRow: 404},
	all:  {create: 201, ownRow: 200, otherRow: 200},
}

type record struct {
	ID        string `json:"id"`
	Fields    object `json:"fields"`
	UpdatedAt string `json:"updated_at"`
	Owner     string `json:"owner"`
	CreatedBy *struct {
		ID, Type string
	} `json:"created_by"`
	UpdatedBy *struct {
		ID, Type string
	} `json:"updated_by"`
}

func records(table string) string { return "/tables/" + table + "/records" }

// add makes a record with the secret key, for an owner or for nobody
func add(t testing.TB, a *app, table, name, ownerID string) string {
	t.Helper()
	body := object{"fields": object{"Name": name, "Qty": 1}}
	if ownerID != "" {
		body["owner"] = ownerID
	}
	return idOf(t, fullSecret(a).on(t, a, "POST", records(table), body))
}

// saved reads a record with the secret key; found is false when it is gone
func saved(t testing.TB, a *app, table, id string) (rec record, found bool) {
	t.Helper()
	got := fullSecret(a).on(t, a, "GET", records(table)+"/"+id, nil)
	if got.status == 404 {
		return record{}, false
	}
	got.must(t, 200).into(t, &rec)
	return rec, true
}

func names(t testing.TB, a answer) string {
	t.Helper()
	var recs []record
	a.into(t, &recs)
	out := []string{}
	for _, r := range recs {
		out = append(out, fmt.Sprint(r.Fields["Name"]))
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestRecordRules(t *testing.T) {
	var rules []rule
	tables := map[string]string{}
	scopes := []string{none, own, all}
	for _, read := range scopes {
		for _, write := range scopes {
			name := "t_" + read + "_" + write
			tables[name] = newTable(t, w.app, name, column("Name", "text"), column("Qty", "number"))
			rules = append(rules, rule{"tester", tables[name], read, write})
		}
	}
	giveRules(t, w.app, rules...)
	for _, read := range scopes {
		for _, write := range scopes {
			name := "t_" + read + "_" + write
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				checkRules(t, tables[name], reads[read], writes[write])
			})
		}
	}
}

func checkRules(t *testing.T, table string, read readRule, write writeRule) {
	mine := map[string]string{"ana": w.a.id, "ben": w.b.id, "nobody": ""}
	rows := map[string]string{}
	for name, id := range mine {
		rows[name] = add(t, w.app, table, name, id)
	}
	for _, c := range []struct {
		user user
		name string
	}{{w.a, "ana"}, {w.b, "ben"}} {
		sees := strings.ReplaceAll(read.sees, "mine", c.name)
		count := len(strings.Fields(sees))
		who := c.user.caller

		who.api(t, "GET", "/tables/"+table, nil).want(t, read.table)
		who.api(t, "GET", "/tables/"+table+"/columns", nil).want(t, read.table)
		for _, call := range []struct{ method, path string }{
			{"GET", "?count=true"}, {"POST", "/query"}, {"QUERY", "/query"}} {
			var body any
			if call.method != "GET" {
				body = object{"count": true}
			}
			got := who.api(t, call.method, records(table)+call.path, body).want(t, read.list)
			if read.list != 200 || got.status != 200 {
				continue
			}
			if n := names(t, got); n != sees {
				t.Errorf("%s: has %q, want %q", got, n, sees)
			}
			if got.Meta.Total == nil {
				t.Errorf("%s: no total", got)
			} else if *got.Meta.Total != count {
				t.Errorf("%s: total %d, want %d", got, *got.Meta.Total, count)
			}
		}
		for _, method := range []string{"POST", "QUERY"} {
			got := who.api(t, method, records(table)+"/aggregate", object{"metrics": list{object{"op": "count"}, object{"op": "sum", "field": "Qty"}}}).want(t, read.list)
			if read.list == 200 && got.status == 200 {
				var groups []struct{ Values map[string]float64 }
				got.into(t, &groups)
				if len(groups) != 1 || groups[0].Values["count"] != float64(count) {
					t.Errorf("%s: %s, want %d records", got, got.Data, count)
				}
			}
		}
		for row, id := range rows {
			want := read.otherRow
			if row == c.name {
				want = read.ownRow
			}
			who.api(t, "GET", records(table)+"/"+id, nil).want(t, want)
		}
		checkWrites(t, who, c.user.id, table, mine, c.name, write)
	}
}

// checkWrites tries every write, each on records of its own, and reads the result back with the secret key
func checkWrites(t *testing.T, who caller, userID, table string, owners map[string]string, me string, write writeRule) {
	made := who.api(t, "POST", records(table), object{"fields": object{"Name": "made", "Qty": 1}}).want(t, write.create)
	many := who.api(t, "POST", records(table), object{"records": list{
		object{"fields": object{"Name": "made"}}, object{"fields": object{"Name": "made"}}}}).want(t, write.create)
	if write.create == 201 && made.status == 201 && many.status == 201 {
		var one record
		var two []record
		made.into(t, &one)
		many.into(t, &two)
		for _, r := range append(two, one) {
			got, found := saved(t, w.app, table, r.ID)
			if !found || got.Owner != userID || got.CreatedBy == nil || got.CreatedBy.ID != userID || got.CreatedBy.Type != "app_user" {
				t.Errorf("%s: record %s has owner %q and created_by %+v, want user %s", made, r.ID, got.Owner, got.CreatedBy, userID)
			}
			fullSecret(w.app).api(t, "DELETE", records(table)+"/"+r.ID, nil).want(t, 200)
		}
	}
	left := fullSecret(w.app).api(t, "GET", records(table)+"?filter[Name]=made&count=true", nil).must(t, 200)
	if *left.Meta.Total != 0 {
		t.Errorf("%s: a refused create was saved", made)
	}

	for row, ownerID := range owners {
		want := write.otherRow
		if row == me {
			want = write.ownRow
		}
		// unchanged says that a refused call changed nothing, and an allowed one did what it says
		check := func(a answer, id string, changed func(record, bool) bool) {
			t.Helper()
			a.want(t, want)
			rec, found := saved(t, w.app, table, id)
			if done := changed(rec, found); done != (want == 200) {
				t.Errorf("%s on a record of %s: done is %v, want %v", a, row, done, want == 200)
			}
		}
		renamed := func(rec record, found bool) bool { return found && rec.Fields["Name"] == "changed" }
		gone := func(_ record, found bool) bool { return !found }

		id := add(t, w.app, table, "tmp", ownerID)
		check(who.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "changed"}}), id, renamed)
		check(who.api(t, "DELETE", records(table)+"/"+id, nil), id, gone)

		// Bulk: a record of the caller next to this one. One refused record means nothing changes
		mine, id := add(t, w.app, table, "tmp", userID), add(t, w.app, table, "tmp", ownerID)
		bulk := who.api(t, "PATCH", records(table), object{"records": list{
			object{"id": mine, "fields": object{"Name": "changed"}}, object{"id": id, "fields": object{"Name": "changed"}}}})
		check(bulk, id, renamed)
		check(bulk, mine, renamed)
		bulk = who.api(t, "POST", records(table)+"/delete", object{"ids": list{mine, id}})
		check(bulk, id, gone)
		check(bulk, mine, gone)
		for _, left := range []string{mine, id} {
			fullSecret(w.app).api(t, "DELETE", records(table)+"/"+left, nil)
		}
	}
	// What is left over from refused single deletes
	var recs []record
	fullSecret(w.app).api(t, "GET", records(table), nil).must(t, 200).into(t, &recs)
	for _, r := range recs {
		if n := r.Fields["Name"]; n == "tmp" || n == "changed" {
			fullSecret(w.app).api(t, "DELETE", records(table)+"/"+r.ID, nil).want(t, 200)
		}
	}
}

// Anonymous can have none or all; own rows need a user
func TestAnonymousRules(t *testing.T) {
	for _, read := range []string{none, all} {
		for _, write := range []string{none, all} {
			name := "a_" + read + "_" + write
			table := newTable(t, w.app, name, column("Name", "text"), column("Qty", "number"))
			giveRules(t, w.app, rule{"anonymous", table, read, write})
			t.Run(name, func(t *testing.T) {
				who, r, wr := visitor(w.app), reads[read], writes[write]
				id := add(t, w.app, table, "row", w.a.id)
				who.api(t, "GET", "/tables/"+table, nil).want(t, r.table)
				who.api(t, "GET", "/tables/"+table+"/columns", nil).want(t, r.table)
				who.api(t, "GET", records(table), nil).want(t, r.list)
				who.api(t, "POST", records(table)+"/query", object{}).want(t, r.list)
				who.api(t, "QUERY", records(table)+"/query", object{}).want(t, r.list)
				who.api(t, "POST", records(table)+"/aggregate", object{"metrics": list{object{"op": "count"}}}).want(t, r.list)
				who.api(t, "GET", records(table)+"/"+id, nil).want(t, r.otherRow)

				made := who.api(t, "POST", records(table), object{"fields": object{"Name": "made"}}).want(t, wr.create)
				if made.status == 201 {
					if rec, _ := saved(t, w.app, table, idOf(t, made)); rec.Owner != "" {
						t.Errorf("a visitor's record has the owner %q", rec.Owner)
					}
				}
				who.api(t, "PATCH", records(table), object{"records": list{object{"id": id, "fields": object{"Name": "changed"}}}}).want(t, wr.otherRow)
				who.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "changed"}}).want(t, wr.otherRow)
				if rec, _ := saved(t, w.app, table, id); (rec.Fields["Name"] == "changed") != (write == all) {
					t.Errorf("after the changes the name is %v", rec.Fields["Name"])
				}
				who.api(t, "DELETE", records(table)+"/"+id, nil).want(t, wr.otherRow)
				if _, found := saved(t, w.app, table, id); found != (write == none) {
					t.Errorf("after the delete, found is %v", found)
				}
				last := add(t, w.app, table, "row", "")
				who.api(t, "POST", records(table)+"/delete", object{"ids": list{last}}).want(t, wr.otherRow)
			})
			if read == none {
				saveRules(t, w.app, "table", rule{"anonymous", table, own, none}).want(t, 400, "own_rows_for_anonymous")
			}
		}
	}
}

func TestKeys(t *testing.T) {
	table := newTable(t, w.app, "keys", column("Name", "text"), column("Qty", "number"))
	id := add(t, w.app, table, "row", w.a.id)
	revoked, revokedID := newKeyWithID(t, w.app, object{"kind": "secret"})
	caller{name: "key to revoke", key: revoked}.api(t, "GET", records(table), nil).want(t, 200)
	owner(t, "POST", "/base/"+w.app.id+"/api-keys/"+revokedID+"/revoke", nil).must(t, 200)

	for name, key := range map[string]string{
		"no key": "", "wrong key": "sk_live_wrong", "revoked key": revoked, "key of another base": w.other.secret,
	} {
		who := caller{name: name, key: key}
		who.api(t, "GET", records(table), nil).want(t, 401, "unauthorized")
		who.api(t, "GET", "/users", nil).want(t, 401)
		who.api(t, "POST", "/tables", object{"name": "x"}).want(t, 401)
	}
	// Tokens that aren't valid here. The token of another workspace isn't tried: the suite has only one
	caller{name: "invalid token", key: w.app.public, token: "nonsense"}.api(t, "GET", records(table), nil).want(t, 401)

	plain := caller{name: "secret key without permissions", key: newKey(t, w.app, object{"kind": "secret"})}
	plain.api(t, "GET", records(table)+"/"+id, nil).want(t, 200)
	plain.api(t, "PATCH", records(table)+"/"+id, object{"fields": object{"Name": "changed"}}).want(t, 200)
	plain.api(t, "POST", "/tables", object{"name": "refused"}).want(t, 403, "forbidden")
	plain.api(t, "DELETE", "/tables/"+table, nil).want(t, 403, "forbidden")
	plain.api(t, "GET", "/users", nil).want(t, 403, "forbidden")
	visitor(w.app).api(t, "POST", "/tables", object{"name": "refused"}).want(t, 403, "forbidden")
	w.a.api(t, "GET", "/users", nil).want(t, 403, "forbidden")

	// A public key can't choose an owner; a secret key can, and takes it away
	giveRules(t, w.app, rule{"tester", table, all, all})
	if got := w.a.api(t, "POST", records(table), object{"fields": object{"Name": "x"}, "owner": w.b.id}); got.status/100 != 4 {
		t.Errorf("%s: a user chose another owner", got)
	}
	fullSecret(w.app).api(t, "PATCH", records(table)+"/"+id, object{"owner": nil}).want(t, 200)
	if rec, _ := saved(t, w.app, table, id); rec.Owner != "" {
		t.Errorf("the owner is still %q", rec.Owner)
	}
}
