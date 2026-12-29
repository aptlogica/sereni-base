// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// The people in records (platform.People): who created or changed a record, and the users in user fields. A
// SereniBase user is a row of users, an app user an account of the workspace's realm, an API key a row of
// api_tokens. Their names are kept for a short time, because every page of records asks for them.

const (
	personTTL = 5 * time.Minute
	// maxCachedPeople bounds the memory; past it the expired entries are dropped, then everything
	maxCachedPeople = 20000
	// maxPeopleLookup is the most references one dashboard request may name
	maxPeopleLookup = 500
	peoplePageSize  = 25
)

type cachedPerson struct {
	person  dto.Person
	found   bool
	expires time.Time
}

type peopleCache struct {
	mu      sync.Mutex
	entries map[string]cachedPerson
}

func (c *peopleCache) get(key string, now time.Time) (cachedPerson, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return e, ok && now.Before(e.expires)
}

func (c *peopleCache) put(key string, e cachedPerson, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]cachedPerson{}
	}
	if len(c.entries) >= maxCachedPeople {
		for k, old := range c.entries {
			if now.After(old.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCachedPeople {
			clear(c.entries)
		}
	}
	e.expires = now.Add(personTTL)
	c.entries[key] = e
}

// FindPeople is platform.People: names only, never an email
func (s *service) FindPeople(ctx context.Context, schemaName, baseID string, refs []string) (map[string]platform.Person, error) {
	found, err := s.people(ctx, schemaName, baseID, refs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]platform.Person, len(found))
	for ref, p := range found {
		out[ref] = platform.Person{ID: p.ID, Type: p.Type, Name: p.Name}
	}
	return out, nil
}

// LookupPeople is FindPeople for the dashboard, whose members may see email addresses
func (s *service) LookupPeople(ctx context.Context, schemaName, baseID string, refs []string) ([]dto.Person, error) {
	if len(refs) > maxPeopleLookup {
		refs = refs[:maxPeopleLookup]
	}
	found, err := s.people(ctx, schemaName, baseID, refs)
	if err != nil {
		return nil, err
	}
	out := make([]dto.Person, 0, len(found))
	for ref, p := range found {
		p.Ref = ref
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b dto.Person) int { return strings.Compare(a.Ref, b.Ref) })
	return out, nil
}

// people finds the references that name someone, by reference
func (s *service) people(ctx context.Context, schemaName, baseID string, refs []string) (map[string]dto.Person, error) {
	now := time.Now()
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return nil, err
	}
	// An app user belongs to one workspace, so its name must not answer for another
	key := func(ref string) string { return schemaName + "|" + base.WorkspaceID + "|" + ref }

	out := map[string]dto.Person{}
	var users, keys, appUsers []string // IDs
	for _, ref := range refs {
		if e, ok := s.persons.get(key(ref), now); ok {
			if e.found {
				out[ref] = e.person
			}
			continue
		}
		kind, id := platform.SplitPersonRef(ref)
		if _, err := uuid.Parse(id); err != nil {
			continue // no user or key has such an ID
		}
		switch kind {
		case platform.PersonApp:
			appUsers = append(appUsers, id)
		case platform.PersonKey:
			keys = append(keys, id)
		default:
			users = append(users, id)
		}
	}
	remember := func(ref string, p dto.Person, found bool) {
		s.persons.put(key(ref), cachedPerson{person: p, found: found}, now)
		if found {
			out[ref] = p
		}
	}

	if len(keys) > 0 {
		names, err := st.keyNames(ctx, base.WorkspaceID, keys)
		if err != nil {
			return nil, err
		}
		for _, id := range keys {
			p, ok := names[id]
			remember(platform.APIKeyRef(id), p, ok)
		}
	}
	plain := map[string]bool{} // IDs without a mark that no SereniBase user has: app users from before the mark
	if len(users) > 0 {
		names, err := st.userNames(ctx, users)
		if err != nil {
			return nil, err
		}
		for _, id := range users {
			if p, ok := names[strings.ToLower(id)]; ok {
				remember(id, p, true)
				continue
			}
			plain[id] = true
			if !slices.Contains(appUsers, id) {
				appUsers = append(appUsers, id)
			}
		}
	}
	if len(appUsers) > 0 {
		realm, on, err := st.realm(ctx, base.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if !on || s.auth == nil || !s.auth.Configured() {
			return out, nil
		}
		accounts := s.accounts(ctx, realm.PublicID, appUsers)
		for i, id := range appUsers {
			a := accounts[i]
			if a.err != nil && !isNotFound(a.err) {
				// Not remembered: the login service may answer the next request
				logger.Get().Warn().Err(a.err).Msg("failed to read the name of an app user")
				continue
			}
			p := appPerson(a.user)
			remember(platform.AppUserRef(id), p, a.err == nil)
			if plain[id] {
				remember(id, p, a.err == nil)
			}
		}
	}
	return out, nil
}

// account is one app user read from the login service
type account struct {
	user sereniauth.User
	err  error
}

// accounts reads app users side by side, in the order of ids
func (s *service) accounts(ctx context.Context, realm string, ids []string) []account {
	out := make([]account, len(ids))
	inParallel(len(ids), func(i int) { out[i].user, out[i].err = s.auth.GetUser(ctx, realm, ids[i]) })
	return out
}

// inParallel calls do for 0 to n-1, a few at a time
func inParallel(n int, do func(i int)) {
	slots := make(chan struct{}, roleLookups)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			do(i)
		}()
	}
	wg.Wait()
}

func appPerson(u sereniauth.User) dto.Person {
	shown := toAppUser(u)
	name := strings.TrimSpace(shown.FirstName + " " + shown.LastName)
	if name == "" {
		name = "App user" // the email is not shown to other app users
	}
	return dto.Person{ID: u.ID, Type: platform.PersonApp, Name: name, Email: shown.Email}
}

// AssignablePeople is platform.People: the IDs that can be put in a user field or own a record
func (s *service) AssignablePeople(ctx context.Context, schemaName, baseID string, ids []string) (map[string]platform.Person, error) {
	st := newStore(s.db, schemaName)
	out := map[string]platform.Person{}
	var users, appUsers []string // as given
	for _, given := range ids {
		kind, id := platform.SplitPersonRef(given)
		if _, err := uuid.Parse(id); err != nil || kind == platform.PersonKey {
			continue
		}
		if kind == platform.PersonApp {
			appUsers = append(appUsers, given)
		} else {
			users = append(users, given)
		}
	}
	if len(users) > 0 {
		names, err := st.userNames(ctx, users)
		if err != nil {
			return nil, err
		}
		for _, given := range users {
			if p, ok := names[strings.ToLower(given)]; ok {
				out[given] = platform.Person{ID: p.ID, Type: p.Type, Name: p.Name}
			} else {
				appUsers = append(appUsers, given)
			}
		}
	}
	if len(appUsers) == 0 {
		return out, nil
	}
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		if len(out) > 0 || !strings.HasPrefix(appUsers[0], platform.PersonApp) {
			// Without app login there are no app users: a plain ID is simply unknown
			if isAppLoginOff(err) {
				return out, nil
			}
		}
		return nil, requestError(err)
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return nil, err
	}
	people := make([]platform.Person, len(appUsers))
	errs := make([]error, len(appUsers))
	inParallel(len(appUsers), func(i int) {
		_, id := platform.SplitPersonRef(appUsers[i])
		u, err := s.auth.GetUser(ctx, ref.realm, id)
		if err != nil {
			errs[i] = err
			return
		}
		ok, err := s.mayUse(ctx, c, id)
		if err != nil || !ok {
			errs[i] = err
			return
		}
		p := appPerson(u)
		people[i] = platform.Person{ID: u.ID, Type: p.Type, Name: p.Name}
	})
	for i, given := range appUsers {
		if errs[i] != nil && !isNotFound(errs[i]) {
			return nil, requestError(errs[i])
		}
		if people[i].ID != "" {
			out[given] = people[i]
		}
	}
	return out, nil
}

// UnknownAppUsers returns the app user IDs that can't be put in the base's user fields
func (s *service) UnknownAppUsers(ctx context.Context, schemaName, baseID string, ids []string) ([]string, error) {
	refs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = platform.AppUserRef(id)
	}
	found, err := s.AssignablePeople(ctx, schemaName, baseID, refs)
	if err != nil {
		return nil, err
	}
	var unknown []string
	for i, ref := range refs {
		if _, ok := found[ref]; !ok {
			unknown = append(unknown, ids[i])
		}
	}
	return unknown, nil
}

func isAppLoginOff(err error) bool {
	return err == app_errors.AppAuthNotConfigured || err == app_errors.AppAuthNotOn
}

// mayUse tells whether the user may use the app, as the App access setting says
func (s *service) mayUse(ctx context.Context, c checker, userID string) (bool, error) {
	if len(c.required) == 0 {
		return true, nil // every user of the workspace may
	}
	held, err := s.auth.GetUserRoles(ctx, c.ref.realm, userID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(held.ApplicationRoles[c.ref.clientID], func(r sereniauth.Role) bool {
		return slices.Contains(c.required, r.Name)
	}), nil
}

// SearchPeople pages the app users who can be picked for a base's records. A page can hold fewer users than
// its size while there are more: those without access to the app are left out.
func (s *service) SearchPeople(ctx context.Context, schemaName, baseID, search string, page int) (dto.PeoplePage, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if isAppLoginOff(err) {
		return dto.PeoplePage{Items: []dto.Person{}}, nil
	}
	if err != nil {
		return dto.PeoplePage{}, err
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return dto.PeoplePage{}, err
	}
	enabled := true
	res, err := s.auth.ListUsers(ctx, ref.realm, sereniauth.UserQuery{
		Search: strings.TrimSpace(search), Page: max(page, 1), PageSize: peoplePageSize, Enabled: &enabled})
	if err != nil {
		return dto.PeoplePage{}, authError(err)
	}
	may := make([]bool, len(res.Items))
	errs := make([]error, len(res.Items))
	inParallel(len(res.Items), func(i int) { may[i], errs[i] = s.mayUse(ctx, c, res.Items[i].ID) })
	out := dto.PeoplePage{Items: []dto.Person{}, HasMore: res.HasMore}
	for i, u := range res.Items {
		if errs[i] != nil && !isNotFound(errs[i]) {
			return dto.PeoplePage{}, authError(errs[i])
		}
		if may[i] {
			p := appPerson(u)
			p.Ref = platform.AppUserRef(u.ID)
			out.Items = append(out.Items, p)
		}
	}
	return out, nil
}

// userNames reads SereniBase users by ID; the map's keys are lowercase IDs
func (st *store) userNames(ctx context.Context, ids []string) (map[string]dto.Person, error) {
	lower := make([]string, len(ids))
	for i, id := range ids {
		lower[i] = strings.ToLower(id)
	}
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT id::text, COALESCE(NULLIF(display_name, ''), NULLIF(TRIM(CONCAT(first_name, ' ', last_name)), ''), 'SereniBase user'),
		   COALESCE(email, ''), COALESCE(avatar, '')
		 FROM %s WHERE id::text = ANY($1)`, st.t("users")), pq.Array(lower))
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read the names of users")
	}
	defer rows.Close()
	out := map[string]dto.Person{}
	for rows.Next() {
		p := dto.Person{Type: platform.PersonSereniBase}
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &p.Avatar); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read the name of a user")
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}

// keyNames reads the names of a workspace's API keys, revoked ones too
func (st *store) keyNames(ctx context.Context, workspaceID string, ids []string) (map[string]dto.Person, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT id::text, COALESCE(NULLIF(name, ''), 'API key') FROM %s WHERE id::text = ANY($1) AND workspace_id::text = $2`,
		st.t("api_tokens")), pq.Array(ids), workspaceID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to read the names of API keys")
	}
	defer rows.Close()
	out := map[string]dto.Person{}
	for rows.Next() {
		p := dto.Person{Type: platform.PersonKey}
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read the name of an API key")
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}
