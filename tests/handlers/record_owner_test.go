package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ownerService struct {
	appauth.Developer
	people []dto.Person
}

func (s ownerService) LookupPeople(context.Context, string, string, []string) ([]dto.Person, error) {
	return s.people, nil
}

type ownerStore struct {
	owner    string
	err      error
	assigned []string // the calls: row keys and user
}

func (s *ownerStore) AssignOwner(_ context.Context, _, _ string, rowKeys []string, userID string) error {
	s.assigned = append(s.assigned, strings.Join(rowKeys, ",")+"="+userID)
	return s.err
}

func (s *ownerStore) RecordOwner(context.Context, string, string, string) (string, error) {
	return s.owner, s.err
}

func callOwner(store *ownerStore, people []dto.Person, method, body string) (int, string) {
	gin.SetMode(gin.TestMode)
	h := handlers.NewDeveloperHandler(ownerService{people: people}).WithRecordOwners(store)
	r := gin.New()
	r.GET("/base/:id/records/owner", h.GetRecordOwner)
	r.PUT("/base/:id/records/owner", h.AssignOwner)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/base/b1/records/owner?table_id=t1&row_key=1", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestGetRecordOwner(t *testing.T) {
	ownerOf := func(store *ownerStore, people ...dto.Person) *dto.Person {
		t.Helper()
		code, body := callOwner(store, people, "GET", "")
		require.Equal(t, http.StatusOK, code, body)
		var out struct {
			Data dto.RecordOwner `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &out))
		return out.Data.Owner
	}
	assert.Nil(t, ownerOf(&ownerStore{}))
	assert.Equal(t, "Ben", ownerOf(&ownerStore{owner: "a1"}, dto.Person{Ref: "app_user:a1", Name: "Ben"}).Name)
	assert.Equal(t, "a1", ownerOf(&ownerStore{owner: "a1"}).ID, "a deleted user is still named by ID")

	code, _ := callOwner(&ownerStore{err: platform.NewError(platform.CodeNotFound, "The record doesn't exist.")}, nil, "GET", "")
	assert.Equal(t, http.StatusNotFound, code)
}

func TestAssignOwner(t *testing.T) {
	store := &ownerStore{}
	code, body := callOwner(store, nil, "PUT", `{"table_id":"t1","row_keys":["1","2"],"user_id":"a1"}`)
	assert.Equal(t, http.StatusOK, code, body)
	code, _ = callOwner(store, nil, "PUT", `{"table_id":"t1","row_keys":["1"],"user_id":null}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{"1,2=a1", "1="}, store.assigned)

	code, _ = callOwner(store, nil, "PUT", `{"table_id":"t1","row_keys":[]}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Len(t, store.assigned, 2)

	refused := platform.NewError(platform.CodeValidationFailed, "Some values are not valid.")
	refused.Details = []platform.ErrorDetail{{Field: "owner", Issue: "no app user with this ID can use this app"}}
	code, body = callOwner(&ownerStore{err: refused}, nil, "PUT", `{"table_id":"t1","row_keys":["1"],"user_id":"zz"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Contains(t, body, "no app user with this ID can use this app")
}
