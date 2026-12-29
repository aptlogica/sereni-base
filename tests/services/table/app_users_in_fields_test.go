package table_test

import (
	"context"
	"errors"
	"testing"

	services "github.com/aptlogica/sereni-base/internal/services/table"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// App users in user fields, saved in the dashboard: the field must allow them and they must be able to use the app

type knownAppUser struct {
	id  string
	err error
}

func (k knownAppUser) UnknownAppUsers(_ context.Context, _, _ string, ids []string) ([]string, error) {
	var unknown []string
	for _, id := range ids {
		if id != k.id {
			unknown = append(unknown, id)
		}
	}
	return unknown, k.err
}

func TestAppUsersInUserFields(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  string
		value   interface{}
		checker services.PeopleChecker
		want    string // part of the refusal; empty when the value is saved
	}{
		{"a field that takes app users", "app", "app_user:a1", knownAppUser{id: "a1"}, ""},
		{"a field that takes both", "both", "u1,app_user:a1", knownAppUser{id: "a1"}, ""},
		{"a field without the setting", "", "app_user:a1", knownAppUser{id: "a1"}, "takes SereniBase users only"},
		{"a user without access", "app", "app_user:a2", knownAppUser{id: "a1"}, "has no access to this app"},
		{"one of several without access", "both", []interface{}{"app_user:a1", "app_user:a2"}, knownAppUser{id: "a1"}, "has no access to this app"},
		{"no app login on the server", "app", "app_user:a1", nil, "can't be checked"},
		{"the check fails", "app", "app_user:a1", knownAppUser{err: errors.New("no answer")}, "no answer"},
		{"a SereniBase user is saved unchecked", "", "u1", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWriteFixture(t)
			col := plainCol(uuid.New(), w.modelID.String(), "assignee", "user")
			col.Title = "Assignee"
			if tc.source != "" {
				col.Meta = map[string]interface{}{"userSource": tc.source}
			}
			w.column.On("GetColumnByID", mock.Anything, relSchema, col.ID.String()).Return(col, nil)
			w.table.On("UpdateByColumns", mock.Anything, mock.Anything, mock.Anything).
				Return(map[string]interface{}{"code": "OLD", "yr": 2.0}, nil).Maybe()
			if tc.checker != nil {
				w.svc.(interface{ SetPeopleChecker(services.PeopleChecker) }).SetPeopleChecker(tc.checker)
			}
			err := w.write(col, tc.value)
			if tc.want == "" {
				require.NoError(t, err)
				w.table.AssertCalled(t, "UpdateByColumns", mock.Anything, mock.Anything, mock.Anything)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			w.table.AssertNotCalled(t, "UpdateByColumns", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}
