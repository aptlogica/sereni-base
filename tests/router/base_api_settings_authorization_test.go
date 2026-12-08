package tests

// Order 3 (S12): PATCH /base/{id}/api/settings turns base management on or off, and the user who turns it on
// becomes the actor of every schema write made through the base's API. Only an owner or co-owner of THAT
// base's workspace may do it.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// ownWorkspaceOwnerAccess models a user who owns their own workspace (ws-attacker) and has no role anywhere else
type ownWorkspaceOwnerAccess struct{ regularMemberAccess }

func (ownWorkspaceOwnerAccess) GetUserHighestRole(_ context.Context, _, _, _ string, scopeID *string) (*dto.AccessRoleDTO, error) {
	if scopeID != nil && *scopeID == "ws-attacker" {
		return &dto.AccessRoleDTO{Name: constant.RBACRoleNames.Owner}, nil
	}
	return &dto.AccessRoleDTO{Name: constant.RBACRoleNames.BaseMember}, nil
}

func settingsRouter(access interfaces.AccessMemberService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	middlewares := createMockMiddlewares()
	middlewares.AuthMiddleware = func() gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_id", "user-b")
			c.Set("schema", "tenant")
			c.Next()
		}
	}
	middlewares.AccessMemberService = access
	middlewares.ScopeLookups = testScopeLookups()
	return router.Setup(&config.Config{}, createMockHandlers(), middlewares)
}

func patchSettings(r *gin.Engine, baseID string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/base/"+baseID+"/api/settings",
		strings.NewReader(`{"base_management":{"enabled":true}}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestBaseAPISettings_PlainMemberIsRefused(t *testing.T) {
	w := patchSettings(settingsRouter(regularMemberAccess{}), "base-own")
	assert.Contains(t, w.Body.String(), "ERR_0002", "a base member must not turn base management on: %d %s", w.Code, w.Body.String())
}

func TestBaseAPISettings_OwnerOfTheBasesWorkspacePasses(t *testing.T) {
	w := patchSettings(settingsRouter(ownWorkspaceOwnerAccess{}), "base-own")
	// The stub handler fails after the guards; it must not be refused by them
	assert.NotContains(t, w.Body.String(), "ERR_0002", "the owner of the base's workspace was refused: %d %s", w.Code, w.Body.String())
}

func TestBaseAPISettings_OwnerOfAnotherWorkspaceIsRefused(t *testing.T) {
	// user-b owns ws-attacker only. base-victim belongs to ws-victim. Being an owner somewhere must not be
	// enough to switch base management on for someone else's base.
	w := patchSettings(settingsRouter(ownWorkspaceOwnerAccess{}), "base-victim")
	assert.Contains(t, w.Body.String(), "ERR_0002",
		"an owner of another workspace turned base management on for base-victim: %d %s", w.Code, w.Body.String())
}
