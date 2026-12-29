// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	pgmodels "github.com/aptlogica/go-postgres-rest/pkg/models"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/lib/pq"
)

// People on records: who created or last changed a record, and the users in a user field. Three kinds are kept
// in the same text columns: a SereniBase user is stored as their plain ID, as always, and an app user or an API
// key with a mark in front, so the two kinds of user IDs can't be mixed up.

const (
	PersonSereniBase = "serenibase_user"
	PersonApp        = "app_user"
	PersonKey        = "api_key"

	appUserMark = constant.AppUserMark
	apiKeyMark  = constant.APIKeyMark
)

// Who a user field accepts, from its userSource setting. A field without it accepts SereniBase users.
const (
	UserSourceKey        = constant.UserSourceKey
	UserSourceSereniBase = constant.UserSourceSereniBase
	UserSourceApp        = constant.UserSourceApp
	UserSourceBoth       = constant.UserSourceBoth
)

// ValidUserSource tells whether v can be a user field's userSource setting
func ValidUserSource(v interface{}) bool {
	s, ok := v.(string)
	return ok && (s == UserSourceSereniBase || s == UserSourceApp || s == UserSourceBoth)
}

// UserSourceOf reads the setting from a user column's meta
func UserSourceOf(meta map[string]interface{}) string {
	if v := meta[UserSourceKey]; ValidUserSource(v) {
		return v.(string)
	}
	return UserSourceSereniBase
}

// AppUserRef is how an app user is stored in a record
func AppUserRef(id string) string { return appUserMark + id }

// APIKeyRef is how an API key is stored in a record
func APIKeyRef(id string) string { return apiKeyMark + id }

// SplitPersonRef returns the kind and the ID of a stored reference
func SplitPersonRef(ref string) (kind, id string) {
	if id, ok := strings.CutPrefix(ref, appUserMark); ok {
		return PersonApp, id
	}
	if id, ok := strings.CutPrefix(ref, apiKeyMark); ok {
		return PersonKey, id
	}
	return PersonSereniBase, ref
}

// PersonOut is a person in a record. Name is nil when they can't be found (deleted) or the login service can't
// be reached. An email is never part of it: other app users read records too.
type PersonOut struct {
	ID   string  `json:"id"`
	Type string  `json:"type"`
	Name *string `json:"name"`

	ref string // as stored
}

// actorOut is who created or changed a record. It has no name, so a list needs no lookup and doesn't tell
// visitors who works on the app.
type actorOut struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

func actorOf(v interface{}) *actorOut {
	ref, _ := v.(string)
	if ref = strings.TrimSpace(ref); ref == "" {
		return nil
	}
	kind, id := SplitPersonRef(ref)
	return &actorOut{ID: id, Type: kind}
}

func personOut(ref string) *PersonOut {
	kind, id := SplitPersonRef(ref)
	return &PersonOut{ID: id, Type: kind, ref: ref}
}

// Person is what is known about a stored reference
type Person struct {
	ID   string
	Type string // it can differ from the reference's: app user IDs saved before the mark existed have none
	Name string
}

// People finds the people in records (appauth.Service)
type People interface {
	// FindPeople returns the people the references mean, by reference. Unknown ones are left out.
	FindPeople(ctx context.Context, schemaName, baseID string, refs []string) (map[string]Person, error)
	// AssignablePeople returns those of the IDs that name a SereniBase user, or an app user who may use the
	// base's app, by ID. An ID may carry the mark of its kind.
	AssignablePeople(ctx context.Context, schemaName, baseID string, ids []string) (map[string]Person, error)
}

// StoredRef is how the person is stored in a record
func (p Person) StoredRef() string {
	if p.Type == PersonApp {
		return AppUserRef(p.ID)
	}
	return p.ID
}

// AcceptsPerson tells whether a user field with this source takes the kind of person
func AcceptsPerson(source, kind string) bool {
	switch source {
	case UserSourceBoth:
		return kind == PersonApp || kind == PersonSereniBase
	case UserSourceApp:
		return kind == PersonApp
	}
	return kind == PersonSereniBase
}

// ---- Reading ----

// collectPeople finds the people in a value about to be returned, inside lists and link objects too
func collectPeople(v interface{}, out *[]*PersonOut) {
	switch v := v.(type) {
	case *PersonOut:
		if v != nil {
			*out = append(*out, v)
		}
	case []interface{}:
		for _, item := range v {
			collectPeople(item, out)
		}
	case []orderedFields:
		for _, item := range v {
			collectPeople(item, out)
		}
	case orderedFields:
		for _, fv := range v {
			collectPeople(fv.value, out)
		}
	}
}

// namePeople fills in the names of the people in the records. A failed lookup leaves names empty: the records
// are still right.
func (a *API) namePeople(ctx context.Context, base baseRef, records []recordOut) {
	if a.access == nil {
		return
	}
	var people []*PersonOut
	for i := range records {
		collectPeople(records[i].Fields, &people)
	}
	seen := map[string]bool{}
	var refs []string
	for _, p := range people {
		if p.Name == nil && !seen[p.ref] {
			seen[p.ref] = true
			refs = append(refs, p.ref)
		}
	}
	if len(refs) == 0 {
		return
	}
	found, err := a.access.FindPeople(ctx, a.schema, base.ID, refs)
	if err != nil {
		logger.Get().Warn().Err(err).Msg("failed to read the names of people in records")
		return
	}
	for _, p := range people {
		if who, ok := found[p.ref]; ok {
			name := who.Name
			p.ID, p.Type, p.Name = who.ID, who.Type, &name
		}
	}
}

// ---- Writing ----

// actorRef is who makes the request, as created_by and last_modified_by keep it: the signed-in app user, else
// the API key
func actorRef(ctx context.Context) string {
	who, ok := callerOf(ctx)
	switch {
	case !ok:
		return ""
	case who.userID != "":
		return AppUserRef(who.userID)
	case who.ID != "":
		return APIKeyRef(who.ID)
	}
	return ""
}

// signChange notes who creates or changes a record in its values (by column name)
func signChange(ctx context.Context, values map[string]interface{}, created bool) {
	who := actorRef(ctx)
	if who == "" {
		return
	}
	values["last_modified_by"] = who
	if created {
		values["created_by"] = who
	}
}

// userIDsOf reads a user field's value: an ID, the object the API returns ({"id", "type", "name"}), or a list
// of them. An ID may hold several, separated by commas.
func userIDsOf(v interface{}) ([]string, bool) {
	list, isList := v.([]interface{})
	if !isList {
		list = []interface{}{v}
	}
	ids := []string{}
	for _, item := range list {
		var id string
		switch item := item.(type) {
		case string:
			id = item
		case json.Number:
			id = item.String()
		case map[string]interface{}:
			s, ok := item["id"].(string)
			if !ok {
				return nil, false
			}
			id = s
			if item["type"] == PersonApp && !strings.HasPrefix(id, appUserMark) {
				id = AppUserRef(id)
			}
		default:
			return nil, false
		}
		for _, one := range strings.Split(id, ",") {
			if one = strings.TrimSpace(one); one != "" && !slices.Contains(ids, one) {
				ids = append(ids, one)
			}
		}
	}
	return ids, true
}

// userFieldWrite is a user field's value in a request, before its users are checked
type userFieldWrite struct {
	field *field
	ids   []string
	index int
}

// checkUsers replaces the user IDs of the writes by how they are stored, and reports those that name nobody,
// or somebody the field doesn't accept
func (a *API) checkUsers(ctx context.Context, base baseRef, writes []writeInput) ([]ErrorDetail, error) {
	var ids []string
	for _, w := range writes {
		for _, u := range w.users {
			for _, id := range u.ids {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if a.access == nil {
		return nil, errAccessUnavailable
	}
	found, err := a.access.AssignablePeople(ctx, a.schema, base.ID, ids)
	if err != nil {
		return nil, err
	}
	var details []ErrorDetail
	for _, w := range writes {
		for _, u := range w.users {
			refs := make([]string, 0, len(u.ids))
			for _, id := range u.ids {
				who, ok := found[id]
				issue := ""
				switch {
				case !ok:
					issue = "no user with this ID can use this app"
				case !AcceptsPerson(u.field.UserSource, who.Type):
					issue = userSourceIssue(u.field.UserSource)
				}
				if issue != "" {
					d := ErrorDetail{Field: u.field.Name, ID: id, Issue: issue}
					if u.index >= 0 {
						i := u.index
						d.Index = &i
					}
					details = append(details, d)
					continue
				}
				refs = append(refs, who.StoredRef())
			}
			w.values[u.field.ColumnName] = strings.Join(refs, ",")
		}
	}
	return details, nil
}

func userSourceIssue(source string) string {
	if source == UserSourceApp {
		return "the field takes app users only"
	}
	return `the field takes SereniBase users only; the owner can allow app users in the field's settings ("userSource")`
}

// ---- The owner of a record ----

// ownerInput reads "owner" of a record in a request: an app user ID, or null for none. given is false without it.
func ownerInput(in map[string]interface{}, where string) (owner string, given bool, err error) {
	v, given := in["owner"]
	if !given || v == nil {
		return "", given, nil
	}
	s, ok := v.(string)
	if s = strings.TrimSpace(s); !ok || s == "" {
		return "", true, badRequest(fmt.Sprintf("%s must be the ID of an app user, or null.", where))
	}
	return strings.TrimPrefix(s, appUserMark), true, nil
}

// setOwners puts the owners the request names into the values. Only a secret key may name one, and only users
// who can use the app.
func (a *API) setOwners(ctx context.Context, tc *tableContext, inputs, values []map[string]interface{}, many bool) error {
	owners := make([]string, len(inputs))
	given := make([]bool, len(inputs))
	var ids []string
	for i, in := range inputs {
		where := "owner"
		if many {
			where = fmt.Sprintf("records[%d].owner", i)
		}
		var err error
		if owners[i], given[i], err = ownerInput(in, where); err != nil {
			return err
		}
		if owners[i] != "" && !slices.Contains(ids, AppUserRef(owners[i])) {
			ids = append(ids, AppUserRef(owners[i]))
		}
	}
	if !slices.Contains(given, true) {
		return nil
	}
	if who, ok := callerOf(ctx); !ok || !who.Secret {
		return NewError(CodeForbidden, "Only a secret key can set the owner of a record.")
	}
	found := map[string]Person{}
	if len(ids) > 0 {
		var err error
		if found, err = a.access.AssignablePeople(ctx, a.schema, tc.base.ID, ids); err != nil {
			return err
		}
	}
	var details []ErrorDetail
	for i := range inputs {
		if !given[i] {
			continue
		}
		if owners[i] == "" {
			values[i][OwnerColumn] = nil
			continue
		}
		if _, ok := found[AppUserRef(owners[i])]; !ok {
			d := ErrorDetail{Field: "owner", ID: owners[i], Issue: "no app user with this ID can use this app"}
			if many {
				at := i
				d.Index = &at
			}
			details = append(details, d)
			continue
		}
		values[i][OwnerColumn] = owners[i]
	}
	if len(details) > 0 {
		return validationFailed(details)
	}
	return a.ensureOwnerColumn(ctx, tc.table)
}

// AssignOwner makes an app user the owner of the records (by row key), or takes the owner away with an empty
// userID. It is for the base's owners in the dashboard, who checked their rights already.
func (a *API) AssignOwner(ctx context.Context, baseID, tableID string, rowKeys []string, userID string) error {
	table, err := a.dashboardTable(ctx, baseID, tableID)
	if err != nil {
		return err
	}
	if userID != "" {
		if a.access == nil {
			return errAccessUnavailable
		}
		found, err := a.access.AssignablePeople(ctx, a.schema, baseID, []string{AppUserRef(userID)})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return validationFailed([]ErrorDetail{{Field: "owner", ID: userID, Issue: "no app user with this ID can use this app"}})
		}
	}
	if err := a.ensureOwnerColumn(ctx, table); err != nil {
		return err
	}
	pk, err := a.recordKeyOf(ctx, &tableContext{base: baseRef{ID: baseID}, table: table})
	if err != nil {
		return err
	}
	where, args, err := pk.cols.InPredicate("t", rowKeys, 2)
	if err != nil {
		return notFound("Some records don't exist. Nothing was changed.")
	}
	var owner interface{}
	if userID != "" {
		owner = userID
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, fmt.Sprintf(`UPDATE %s AS t SET %s = $1 WHERE %s`,
		a.recordsTable(table), pq.QuoteIdentifier(OwnerColumn), where), append([]interface{}{owner}, args...)...)
	if err != nil {
		if isDataException(err) {
			return notFound("Some records don't exist. Nothing was changed.")
		}
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != int64(len(slices.Compact(slices.Sorted(slices.Values(rowKeys))))) {
		return notFound("Some records don't exist. Nothing was changed.")
	}
	return tx.Commit()
}

// RecordOwner is the ID of the app user who owns the record, empty without one. It is for the base's owners in
// the dashboard, like AssignOwner.
func (a *API) RecordOwner(ctx context.Context, baseID, tableID, rowKey string) (string, error) {
	table, err := a.dashboardTable(ctx, baseID, tableID)
	if err != nil {
		return "", err
	}
	// The table gets the owner column when it is first needed; reading must not change the table
	var exists bool
	if err := a.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 AND column_name = $3)`,
		a.schema, table.Alias, OwnerColumn).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	pk, err := a.recordKeyOf(ctx, &tableContext{base: baseRef{ID: baseID}, table: table})
	if err != nil {
		return "", err
	}
	missing := notFound("The record doesn't exist.")
	where, args, err := pk.cols.PredicateFor("t", rowKey, 1)
	if err != nil {
		return "", missing
	}
	var owner sql.NullString
	err = a.db.QueryRow(fmt.Sprintf(`SELECT t.%s FROM %s AS t WHERE %s`,
		pq.QuoteIdentifier(OwnerColumn), a.recordsTable(table), where), args...).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || isDataException(err) {
		return "", missing
	}
	return owner.String, err
}

// dashboardTable reads a table of the base for a dashboard request
func (a *API) dashboardTable(ctx context.Context, baseID, tableID string) (*tableInfo, error) {
	rows, err := a.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT %s FROM %s.models WHERE id::text = $1 AND base_id::text = $2 AND COALESCE(deleted, false) = false`,
		tableColumns, a.schemaIdent()), tableID, baseID)
	if err != nil {
		return nil, err
	}
	tables, err := scanTables(rows)
	if err != nil {
		return nil, err
	}
	if len(tables) == 0 {
		return nil, notFound("No such table in this base.")
	}
	return tables[0], nil
}

// ---- Filters ----

// userEquals matches a user column holding the user, however they were stored
func userEquals(col, id string) pgmodels.ComplexFilter {
	kind, plain := SplitPersonRef(strings.TrimSpace(id))
	marked := leaf(col, "eq", AppUserRef(plain), "")
	if kind == PersonApp {
		return marked
	}
	return anyOf(leaf(col, "eq", plain, ""), marked)
}

// storedForms are the ways the user IDs of a filter can be stored
func storedForms(ids []string) []string {
	out := make([]string, 0, 2*len(ids))
	for _, id := range ids {
		kind, plain := SplitPersonRef(strings.TrimSpace(id))
		if kind != PersonApp {
			out = append(out, plain)
		}
		out = append(out, AppUserRef(plain))
	}
	return out
}

// ownerOut is the owner as records show it: the app user's ID, or null
type ownerOut struct{ id string }

// MarshalJSON writes the ID alone
func (o *ownerOut) MarshalJSON() ([]byte, error) {
	if o.id == "" {
		return []byte("null"), nil
	}
	return json.Marshal(o.id)
}

// withOwnerOf is the body of a single create as one entry of a bulk create
func withOwnerOf(body, fields map[string]interface{}) map[string]interface{} {
	in := map[string]interface{}{"fields": fields}
	if owner, ok := body["owner"]; ok {
		in["owner"] = owner
	}
	return in
}
