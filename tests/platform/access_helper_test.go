package platform_test

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
)

const (
	secretKey = "sk_live_test"
	publicKey = "pk_live_test"
	usersKey  = "sk_live_users" // may manage app users
)

// fakeAccess knows two keys: a secret one that may do everything and a public one limited by allow
type fakeAccess struct {
	// The sign-in calls a test doesn't set; calling one panics
	platform.AppLogin
	// The app user calls, for tests that set them
	platform.AppUsers
	allow map[string]bool // "token METHOD /route"
	// own answers Authorize with own rows of a user, for tests of own-row access
	own   map[string]string // "token METHOD /route" -> user ID
	asked []string
	// files answers AuthorizeFile, for tests of the Storage API
	files map[string]platform.FileAccess // "token METHOD /route"
	// people answers the lookups of people in records: by reference, or by ID as given
	people  map[string]platform.Person
	origins []string // the allowed websites; none: every one
	// users is the signed-in user of an allowed call
	users  map[string]string // "token METHOD /route" -> user ID
	signIn func(email, password string) (json.RawMessage, error)
	signUp func(req platform.SignupRequest) (json.RawMessage, error)
}

func (f *fakeAccess) CheckKey(_ context.Context, _, _, key string) (platform.KeyAccess, bool, error) {
	switch key {
	case secretKey:
		return platform.KeyAccess{ID: "key-secret", Secret: true, SchemaWrite: true}, true, nil
	case publicKey:
		return platform.KeyAccess{ID: "key-public"}, true, nil
	case usersKey:
		return platform.KeyAccess{Secret: true, UsersManage: true}, true, nil
	case "sk_live_noschema":
		return platform.KeyAccess{Secret: true}, true, nil
	}
	return platform.KeyAccess{}, false, nil
}

func (f *fakeAccess) OriginAllowed(_ context.Context, _, _, origin string) (bool, error) {
	return len(f.origins) == 0 || slices.Contains(f.origins, origin), nil
}

func (f *fakeAccess) Authorize(_ context.Context, _, _, token, method, route string) (platform.RecordAccess, error) {
	call := token + " " + method + " " + route
	f.asked = append(f.asked, call)
	if f.allow[call] {
		return platform.RecordAccess{UserID: f.users[call]}, nil
	}
	if user, ok := f.own[call]; ok {
		return platform.RecordAccess{OwnOnly: true, UserID: user}, nil
	}
	return platform.RecordAccess{}, platform.NewError(platform.CodeForbidden, "no rule")
}

func (f *fakeAccess) FindPeople(_ context.Context, _, _ string, refs []string) (map[string]platform.Person, error) {
	out := map[string]platform.Person{}
	for _, ref := range refs {
		if p, ok := f.people[ref]; ok {
			out[ref] = p
		}
	}
	return out, nil
}

func (f *fakeAccess) AssignablePeople(ctx context.Context, schema, base string, ids []string) (map[string]platform.Person, error) {
	return f.FindPeople(ctx, schema, base, ids)
}

func (f *fakeAccess) AuthorizeFile(_ context.Context, _, _, token, method, route string) (platform.FileAccess, error) {
	call := token + " " + method + " " + route
	f.asked = append(f.asked, call)
	if access, ok := f.files[call]; ok {
		return access, nil
	}
	return platform.FileAccess{}, platform.NewError(platform.CodeForbidden, "no rule")
}

func (f *fakeAccess) SignIn(_ context.Context, _ platform.LoginClient, email, password string) (json.RawMessage, error) {
	return f.signIn(email, password)
}

func (f *fakeAccess) Signup(_ context.Context, _ platform.LoginClient, req platform.SignupRequest) (json.RawMessage, error) {
	return f.signUp(req)
}

// withSecretKey sends the secret key with requests that name no key, for tests about something else
func withSecretKey(c *gin.Context) {
	if c.GetHeader("X-Api-Key") == "" {
		c.Request.Header.Set("X-Api-Key", secretKey)
	}
	c.Next()
}
