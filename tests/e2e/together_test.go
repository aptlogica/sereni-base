//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"
)

// Several users at the same time. Timing problems don't show on every run, so each test is repeated.

const repeats = 5

// together makes the calls at the same moment
func together(n int, call func(i int) answer) []answer {
	out := make([]answer, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out[i] = call(i)
		}()
	}
	close(start)
	wg.Wait()
	return out
}

func statuses(answers []answer) []int {
	out := []int{}
	for _, a := range answers {
		out = append(out, a.status)
	}
	slices.Sort(out)
	return out
}

func number(rec record, field string) float64 {
	n, _ := rec.Fields[field].(float64)
	return n
}

func TestSeveralUsersAtOnce(t *testing.T) {
	secret := fullSecret(w.app)
	targets := newTable(t, w.app, "targets", column("Name", "text"))
	table := newTable(t, w.app, "together", column("Name", "text"), column("Qty", "number"),
		object{"title": "Code", "uidt": "text", "constraints": object{"unique": true}},
		object{"title": "Target", "uidt": "links", "meta": object{"relation": object{"with": targets, "type": "many-to-many"}}})
	giveRules(t, w.app, rule{"tester", table, all, all}, rule{"tester", targets, all, all})
	users := []user{w.a, w.b}
	path := func(id string) string { return records(table) + "/" + id }
	fields := func(f object) object { return object{"fields": f} }
	read := func(t *testing.T, id string) record {
		t.Helper()
		rec, found := saved(t, w.app, table, id)
		if !found {
			t.Fatalf("record %s is gone", id)
		}
		return rec
	}
	repeat := func(name string, test func(t *testing.T, n int)) {
		t.Run(name, func(t *testing.T) {
			for n := range repeats {
				test(t, n)
			}
		})
	}

	repeat("20 creates", func(t *testing.T, n int) {
		ids := map[string]bool{}
		for _, a := range together(20, func(i int) answer {
			return users[i%2].api(t, "POST", records(table), fields(object{"Name": fmt.Sprintf("many %d", n)}))
		}) {
			ids[idOf(t, a.want(t, 201))] = true
		}
		if len(ids) != 20 {
			t.Errorf("%d different records, want 20", len(ids))
		}
	})
	repeat("same unique value", func(t *testing.T, n int) {
		got := together(2, func(i int) answer {
			return users[i].api(t, "POST", records(table), fields(object{"Code": fmt.Sprintf("same %d", n)}))
		})
		if s := statuses(got); s[0] != 201 || s[1]/100 != 4 {
			t.Errorf("%v: %s / %s", s, got[0], got[1])
		}
	})
	repeat("same delete", func(t *testing.T, _ int) {
		id := add(t, w.app, table, "gone", "")
		if s := statuses(together(2, func(i int) answer { return users[i].api(t, "DELETE", path(id), nil) })); s[0] != 200 || s[1] != 404 {
			t.Errorf("%v, want 200 and 404", s)
		}
	})
	repeat("change and delete", func(t *testing.T, _ int) {
		id := add(t, w.app, table, "gone", "")
		got := together(2, func(i int) answer {
			if i == 0 {
				return w.a.api(t, "DELETE", path(id), nil)
			}
			return w.b.api(t, "PATCH", path(id), fields(object{"Qty": 5}))
		})
		got[0].want(t, 200)
		if s := got[1].status; s != 200 && s != 404 {
			t.Errorf("%s", got[1])
		}
		if _, found := saved(t, w.app, table, id); found {
			t.Error("the record is still there")
		}
	})
	repeat("bulk deletes share a record", func(t *testing.T, _ int) {
		one, shared, two := add(t, w.app, table, "1", ""), add(t, w.app, table, "s", ""), add(t, w.app, table, "2", "")
		sets := []list{{one, shared}, {shared, two}}
		got := together(2, func(i int) answer { return users[i].api(t, "POST", records(table)+"/delete", object{"ids": sets[i]}) })
		if s := statuses(got); s[0] != 200 || (s[1] != 404 && s[1] != 409) {
			t.Errorf("%v: %s / %s", s, got[0], got[1])
		}
		for i, id := range []string{one, two} {
			if _, found := saved(t, w.app, table, id); found == (got[i].status == 200) {
				t.Errorf("%s: its own record is still there: %v", got[i], found)
			}
		}
	})
	repeat("bulk changes in opposite order", func(t *testing.T, _ int) {
		one, two := add(t, w.app, table, "1", ""), add(t, w.app, table, "2", "")
		order := [][]string{{one, two}, {two, one}}
		got := together(2, func(i int) answer {
			rows := list{}
			for _, id := range order[i] {
				rows = append(rows, object{"id": id, "fields": object{"Qty": 10 + i}})
			}
			return users[i].api(t, "PATCH", records(table), object{"records": rows})
		})
		for _, a := range got {
			if a.status != 200 && a.status != 409 {
				t.Errorf("%s", a)
			}
		}
		if x, y := number(read(t, one), "Qty"), number(read(t, two), "Qty"); x != y || (x != 10 && x != 11) {
			t.Errorf("the records hold %v and %v: one change was saved half", x, y)
		}
	})
	repeat("different fields", func(t *testing.T, _ int) {
		id := add(t, w.app, table, "before", "")
		for _, a := range together(2, func(i int) answer {
			return users[i].api(t, "PATCH", path(id), fields([]object{{"Name": "after"}, {"Qty": 7}}[i]))
		}) {
			a.want(t, 200)
		}
		if rec := read(t, id); rec.Fields["Name"] != "after" || number(rec, "Qty") != 7 {
			t.Errorf("a change was lost: %v", rec.Fields)
		}
	})
	repeat("links to one record", func(t *testing.T, _ int) {
		target := idOf(t, secret.api(t, "POST", records(targets), fields(object{"Name": "t"})).must(t, 201))
		ids := []string{add(t, w.app, table, "1", ""), add(t, w.app, table, "2", "")}
		for _, a := range together(2, func(i int) answer {
			return users[i].api(t, "PATCH", path(ids[i]), fields(object{"Target": list{target}}))
		}) {
			a.want(t, 200)
		}
		for _, id := range ids {
			if links, _ := read(t, id).Fields["Target"].([]any); len(links) != 1 {
				t.Errorf("record %s has the links %v", id, links)
			}
		}
	})
	repeat("one idempotency key", func(t *testing.T, n int) {
		who := w.a.with("Idempotency-Key", fmt.Sprintf("together-%s-%d", run, n))
		name := fmt.Sprintf("once %d", n)
		got := together(2, func(int) answer { return who.api(t, "POST", records(table), fields(object{"Name": name})) })
		for _, a := range got {
			if a.status != 201 && a.status != http.StatusConflict {
				t.Errorf("%s", a)
			}
		}
		found := secret.api(t, "GET", records(table)+"?count=true&filter[Name]="+url.QueryEscape(name), nil).must(t, 200)
		if *found.Meta.Total != 1 {
			t.Errorf("%d records, want 1", *found.Meta.Total)
		}
	})
	repeat("20 users take one away", func(t *testing.T, _ int) {
		id := idOf(t, secret.api(t, "POST", records(table), fields(object{"Qty": 100})).must(t, 201))
		for _, a := range together(20, func(i int) answer {
			return users[i%2].api(t, "PATCH", path(id), fields(object{"Qty": object{"add": -1}}))
		}) {
			a.want(t, 200)
		}
		if n := number(read(t, id), "Qty"); n != 80 {
			t.Errorf("100 less 20 is %v", n)
		}
	})
	repeat("changes while paging", func(t *testing.T, n int) {
		tag := fmt.Sprintf("page %d", n)
		stay := map[string]int{}
		var goes []string
		for i := range 12 {
			id := add(t, w.app, table, tag, "")
			if i%4 == 0 {
				goes = append(goes, id)
			} else {
				stay[id] = 0
			}
		}
		cursor := ""
		for page := 0; ; page++ {
			got := w.a.api(t, "GET", records(table)+"?limit=3&filter[Name]="+url.QueryEscape(tag)+"&cursor="+url.QueryEscape(cursor), nil).must(t, 200)
			var recs []record
			got.into(t, &recs)
			for _, r := range recs {
				if _, ok := stay[r.ID]; ok {
					stay[r.ID]++
				}
			}
			if page < len(goes) {
				w.b.api(t, "DELETE", path(goes[page]), nil).want(t, 200)
				add(t, w.app, table, tag, "")
			}
			if cursor = got.Meta.NextCursor; cursor == "" {
				break
			}
		}
		for id, times := range stay {
			if times != 1 {
				t.Errorf("record %s was listed %d times", id, times)
			}
		}
	})
}
