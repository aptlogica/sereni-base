package middleware_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestTableGrantsAllows(t *testing.T) {
	g := dto.TableGrants{"": "read", "orders": "write", "salaries": "none"}
	for _, tc := range []struct {
		table, resource, action string
		want                    bool
	}{
		{"orders", "records", "read", true}, {"orders", "records", "create", true}, {"orders", "records", "delete", true},
		{"orders", "views", "update", true}, {"orders", "table", "read", true},
		{"orders", "table", "update", false}, {"orders", "table", "delete", false}, {"orders", "records", "export", false},
		{"other", "records", "read", true}, {"other", "records", "update", false},
		{"salaries", "table", "read", false}, {"salaries", "records", "read", false},
	} {
		assert.Equal(t, tc.want, g.Allows(tc.table, tc.resource, tc.action), "%s %s.%s", tc.table, tc.resource, tc.action)
	}
	assert.False(t, dto.TableGrants{"orders": "read"}.Allows("other", "records", "read"), "no default means no access")
	assert.False(t, dto.TableGrants{"": "admin"}.Allows("other", "records", "read"), "an unknown level gives nothing")
}

func TestObjectPermissionGuard_CustomRole(t *testing.T) {
	const custom, standard = "role-custom", "role-default"
	base := func(role string) dto.AccessMemberDTO {
		return dto.AccessMemberDTO{ScopeType: constant.ScopeLevels.Base, ScopeID: strPtr(ownBaseID), RoleID: role}
	}
	workspace := dto.AccessMemberDTO{ScopeType: constant.ScopeLevels.Workspace, ScopeID: strPtr(ownWorkspaceID)}

	for name, tc := range map[string]struct {
		members  []dto.AccessMemberDTO
		access   string
		action   string
		rolesErr error
		want     bool
	}{
		"write may change records":                     {members: []dto.AccessMemberDTO{base(custom)}, access: "write", action: "update", want: true},
		"read may read":                                {members: []dto.AccessMemberDTO{base(custom)}, access: "read", action: "read", want: true},
		"read may not change":                          {members: []dto.AccessMemberDTO{base(custom)}, access: "read", action: "update"},
		"none may not read":                            {members: []dto.AccessMemberDTO{base(custom)}, access: "none", action: "read"},
		"a default role beside it adds nothing":        {members: []dto.AccessMemberDTO{base(custom), base(standard)}, access: "none", action: "read"},
		"a workspace membership still counts":          {members: []dto.AccessMemberDTO{base(custom), workspace}, access: "none", action: "read", want: true},
		"denied when the grants can't be read":         {members: []dto.AccessMemberDTO{base(custom)}, access: "write", action: "read", rolesErr: errors.New("db down")},
		"a default role alone uses its own permission": {members: []dto.AccessMemberDTO{base(standard)}, action: "update", want: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc := membersMock(tc.members, nil)
			svc.roleGrants = map[string]dto.TableGrants{custom: {"": "read", ownModelID: tc.access}}
			svc.roleGrantsErr = tc.rolesErr
			// The permission exists on the role; only the table grants may stop it
			svc.On("CheckUserPermission", mock.Anything, guardSchema, guardUserID, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Return(true, nil).Maybe()
			guard := middleware.NewObjectPermissionGuard(constant.ResourceCodes.Records, tc.action, svc, fixedTargets(ownTableTarget))
			_, reached := serveObjectGuard(t, guard, true)
			assert.Equal(t, tc.want, reached)
		})
	}
}

func TestBaseTableFilter(t *testing.T) {
	visible := func(members []dto.AccessMemberDTO, grantsErr error) (reached bool, canSee func(string) bool) {
		svc := membersMock(members, nil)
		svc.roleGrants = map[string]dto.TableGrants{"custom": {"": "none", ownModelID: "read"}}
		svc.roleGrantsErr = grantsErr
		svc.On("CheckUserPermission", mock.Anything, guardSchema, guardUserID, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(true, nil).Maybe()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("user_id", guardUserID); c.Set("schema", guardSchema) })
		r.GET("/base/:id/tables", middleware.NewBaseTableFilter(svc, fixtureLookups(), "id"), func(c *gin.Context) {
			reached = true
			canSee, _ = c.Value(middleware.ModelAccessFilterKey).(func(string) bool)
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/base/"+ownBaseID+"/tables", nil))
		return reached, canSee
	}
	custom := dto.AccessMemberDTO{ScopeType: constant.ScopeLevels.Base, ScopeID: strPtr(ownBaseID), RoleID: "custom"}

	reached, canSee := visible([]dto.AccessMemberDTO{custom}, nil)
	assert.True(t, reached)
	assert.True(t, canSee(ownModelID))
	assert.False(t, canSee("another-table"))

	reached, canSee = visible([]dto.AccessMemberDTO{{ScopeType: constant.ScopeLevels.Base, ScopeID: strPtr(ownBaseID), RoleID: "default"}}, nil)
	assert.True(t, reached)
	assert.Nil(t, canSee, "default roles see every table")

	reached, canSee = visible([]dto.AccessMemberDTO{custom, {ScopeType: constant.ScopeLevels.System}}, nil)
	assert.True(t, reached)
	assert.Nil(t, canSee, "an owner sees every table")

	reached, _ = visible([]dto.AccessMemberDTO{custom}, errors.New("db down"))
	assert.False(t, reached)
}
