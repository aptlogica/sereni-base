//go:build e2e

package e2e

import "testing"

// A role with "Can manage app users" manages them from the app: public key and own token, up to its own rules
func TestRoleManagesUsers(t *testing.T) {
	notes, pay := newTable(t, w.app, "manager notes", column("Name", "text")), newTable(t, w.app, "manager pay", column("Name", "text"))
	for _, role := range []string{"keeper", "helper", "boss"} {
		owner(t, "POST", "/base/"+w.app.id+"/app-roles", object{"name": role}).must(t, 200)
		defer owner(t, "DELETE", "/base/"+w.app.id+"/app-roles/"+role, nil)
	}
	giveRules(t, w.app, rule{"keeper", notes, all, all}, rule{"helper", notes, own, own}, rule{"boss", pay, all, none})
	keeper, helper := newUser(t, w.app, "kim", "keeper"), newUser(t, w.app, "hana", "helper")
	boss, shared := newUser(t, w.app, "bo", "boss"), newUser(t, w.app, "sam", "helper")
	// The workspace's roles are on every base
	owner(t, "PUT", "/base/"+w.other.id+"/app-users/"+shared.id+"/roles", object{"roles": list{"helper"}}).must(t, 200)

	role := "/base/" + w.app.id + "/app-roles/"
	var may struct {
		ManageUsers bool `json:"manage_users"`
	}
	keeper.api(t, "GET", "/users", nil).want(t, 403, "forbidden")
	keeper.api(t, "GET", "/auth/permissions", nil).must(t, 200).into(t, &may)
	if may.ManageUsers {
		t.Error("nobody manages users before the role may")
	}
	if a := owner(t, "PATCH", role+"authenticated", object{"manage_users": true}); a.status != 400 {
		t.Error("a built-in role may never", a)
	}
	owner(t, "PATCH", role+"keeper", object{"manage_users": true}).must(t, 200)

	keeper.api(t, "GET", "/users", nil).want(t, 200)
	keeper.api(t, "GET", "/users/"+helper.id, nil).want(t, 200)
	keeper.api(t, "GET", "/auth/permissions", nil).must(t, 200).into(t, &may)
	if !may.ManageUsers {
		t.Error("the permissions don't say that the user may manage users")
	}
	helper.api(t, "GET", "/users", nil).want(t, 403, "forbidden")
	visitor(w.app).api(t, "GET", "/users", nil).want(t, 403, "forbidden")

	add := func(more object) object {
		body := object{"email": email("invited"), "first_name": "In", "last_name": "Vited"}
		for k, v := range more {
			body[k] = v
		}
		return body
	}
	keeper.api(t, "POST", "/users", add(object{"password": password, "roles": list{"helper"}})).want(t, 403, "forbidden")
	keeper.api(t, "POST", "/users", add(object{"invite": true, "roles": list{"boss"}})).want(t, 403, "forbidden")
	keeper.api(t, "POST", "/users", add(object{"invite": true, "roles": list{"helper"}})).want(t, 201)

	set := func(u user, roles ...any) answer {
		return keeper.api(t, "PUT", "/users/"+u.id+"/roles", object{"roles": append(list{}, roles...)})
	}
	set(helper, "keeper", "helper").want(t, 200)
	set(helper, "helper").want(t, 200)
	set(helper, "boss").want(t, 403, "forbidden")
	set(boss).want(t, 403, "forbidden")
	set(keeper, "keeper", "helper").want(t, 403, "forbidden")

	keeper.api(t, "POST", "/users/"+keeper.id+"/block", nil).want(t, 403, "forbidden")
	keeper.api(t, "POST", "/users/"+boss.id+"/block", nil).want(t, 403, "forbidden")
	keeper.api(t, "POST", "/users/"+shared.id+"/block", nil).want(t, 403, "forbidden")
	keeper.api(t, "POST", "/users/"+helper.id+"/block", nil).want(t, 200)
	keeper.api(t, "POST", "/users/"+helper.id+"/unblock", nil).want(t, 200)

	owner(t, "PATCH", role+"keeper", object{"manage_users": false}).must(t, 200)
	keeper.api(t, "GET", "/users", nil).want(t, 403, "forbidden")
}
