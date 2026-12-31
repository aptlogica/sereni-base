//go:build e2e

package e2e

import "testing"

// A role with "Base management" changes tables and fields from the app: public key and own token. It opens no records.
func TestRoleManagesBase(t *testing.T) {
	a := newApp(t, "Managed")
	table := newTable(t, a, "Private", column("Name", "text"))
	at := "/tables/" + table
	for _, role := range []string{"builder", "reader"} {
		owner(t, "POST", "/base/"+a.id+"/app-roles", object{"name": role}).must(t, 200)
		defer owner(t, "DELETE", "/base/"+a.id+"/app-roles/"+role, nil)
	}
	giveRules(t, a, rule{"reader", table, all, all})
	builder, reader := newUser(t, a, "bea", "builder"), newUser(t, a, "rob", "reader")
	allow := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/base/"+a.id+"/app-roles/builder", object{"manage_base": on}).must(t, 200)
	}
	feature := func(on bool) {
		t.Helper()
		owner(t, "PATCH", "/base/"+a.id+"/api/settings", object{"base_management": object{"enabled": on}}).must(t, 200)
	}
	may := func(want bool) {
		t.Helper()
		var got struct {
			ManageBase bool `json:"manage_base"`
		}
		builder.on(t, a, "GET", "/auth/permissions", nil).must(t, 200).into(t, &got)
		if got.ManageBase != want {
			t.Errorf("manage_base is %v, want %v", got.ManageBase, want)
		}
	}
	feature(true)
	builder.on(t, a, "POST", "/tables", object{"name": "Early"}).want(t, 403, "forbidden")
	may(false)
	allow(true)
	may(true)

	made := idOf(t, builder.on(t, a, "POST", "/tables", object{"name": "Made", "columns": list{column("Name", "text")}}).must(t, 201))
	mine := "/tables/" + made
	builder.on(t, a, "GET", "/tables", nil).want(t, 200)
	builder.on(t, a, "GET", at, nil).want(t, 200)
	builder.on(t, a, "GET", at+"/columns", nil).want(t, 200)
	builder.on(t, a, "PATCH", mine, object{"name": "Made too"}).want(t, 200)
	col := idOf(t, builder.on(t, a, "POST", mine+"/columns", column("Code", "text")).must(t, 201))
	builder.on(t, a, "PATCH", mine+"/columns/"+col, object{"title": "SKU"}).want(t, 200)
	builder.on(t, a, "POST", mine+"/columns/reorder", object{"column": "SKU", "before": "Name"}).want(t, 200)
	unique := object{"title": "One", "type": "unique", "columns": list{"SKU"}}
	builder.on(t, a, "POST", mine+"/constraints/check", unique).want(t, 200)
	con := idOf(t, builder.on(t, a, "POST", mine+"/constraints", unique).must(t, 201))
	builder.on(t, a, "GET", mine+"/constraints", nil).want(t, 200)
	builder.on(t, a, "PUT", mine+"/constraints/"+con, object{"title": "One SKU", "type": "unique", "columns": list{"SKU"}}).want(t, 200)
	builder.on(t, a, "DELETE", mine+"/constraints/"+con, nil).want(t, 200)
	builder.on(t, a, "GET", mine+"/primary-key", nil).want(t, 200)
	builder.on(t, a, "DELETE", mine+"/columns/"+col, nil).want(t, 200)

	// No records without a rule, not even of the table they made, and no app users
	builder.on(t, a, "GET", records(table), nil).want(t, 403, "forbidden")
	builder.on(t, a, "POST", records(made), object{"fields": object{"Name": "x"}}).want(t, 403, "forbidden")
	builder.on(t, a, "GET", "/users", nil).want(t, 403)
	// Every record right is not the right to change tables
	reader.on(t, a, "POST", "/tables", object{"name": "No"}).want(t, 403, "forbidden")
	reader.on(t, a, "DELETE", at, nil).want(t, 403, "forbidden")
	visitor(a).on(t, a, "POST", "/tables", object{"name": "No"}).want(t, 403, "forbidden")

	builder.on(t, a, "DELETE", mine, nil).want(t, 200)
	feature(false)
	builder.on(t, a, "POST", "/tables", object{"name": "Off"}).want(t, 403, "feature_disabled")
	may(false)
	feature(true)
	allow(false)
	builder.on(t, a, "POST", "/tables", object{"name": "Late"}).want(t, 403, "forbidden")
}
