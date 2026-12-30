// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// The split and the merge of tables, and their previews, answer in the same way
func TestTableHandler_SplitAndMerge(t *testing.T) {
	splitReq := dto.SplitTableRequest{Kind: dto.SplitKindRows, NewTableTitle: "Churned"}
	mergeReq := dto.MergeTablesRequest{Kind: dto.MergeKindRows, Tables: []dto.MergeTableInput{{TableID: "t1"}, {TableID: "t2"}}}
	type expect = *mocks.MockTableManagementServiceMockRecorder
	for _, c := range []struct {
		name    string
		req     interface{}
		call    func(h *handlers.TableHandler, c *gin.Context)
		returns func(e expect, err error)
		// refused is the error that lists problems for the user; a preview has none
		refused error
		data    string
	}{
		{"split preview", splitReq, (*handlers.TableHandler).PreviewSplitTable, func(e expect, err error) {
			e.PreviewSplitTable(gomock.Any(), "test", "t1", splitReq).Return(dto.SplitPreviewResponse{Kind: "rows"}, err)
		}, nil, ""},
		{"split", splitReq, (*handlers.TableHandler).SplitTable, func(e expect, err error) {
			e.SplitTable(gomock.Any(), "test", "t1", "u1", splitReq).Return(dto.SplitTableResponse{Kind: "rows"}, err)
		}, &dto.SplitTableError{Problems: []string{"No rows match this filter."}}, `["No rows match this filter."]`},
		{"merge preview", mergeReq, (*handlers.TableHandler).PreviewMergeTables, func(e expect, err error) {
			e.PreviewMergeTables(gomock.Any(), "test", "t1", mergeReq).Return(dto.MergePreviewResponse{Kind: "rows"}, err)
		}, nil, ""},
		{"merge", mergeReq, (*handlers.TableHandler).MergeTables, func(e expect, err error) {
			e.MergeTables(gomock.Any(), "test", "t1", "u1", mergeReq).Return(dto.MergeTablesResponse{Kind: "rows"}, err)
		}, &dto.MergeTablesError{Problems: []string{"The same table is chosen twice."}}, `["The same table is chosen twice."]`},
	} {
		run := func(t *testing.T, body interface{}, setup func(e expect)) (*httptest.ResponseRecorder, map[string]json.RawMessage) {
			svc := mocks.NewMockTableManagementService(gomock.NewController(t))
			if setup != nil {
				setup(svc.EXPECT())
			}
			w, ctx := postJSONContext(body)
			ctx.Set("user_id", "u1")
			ctx.Params = gin.Params{{Key: "id", Value: "t1"}}
			c.call(handlers.NewTableHandler(svc, nil), ctx)
			var out map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
			return w, out
		}
		t.Run(c.name+"/success", func(t *testing.T) {
			w, out := run(t, c.req, func(e expect) { c.returns(e, nil) })
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, string(out["data"]), `"kind":"rows"`)
		})
		t.Run(c.name+"/a body that is not valid", func(t *testing.T) {
			w, _ := run(t, map[string]interface{}{"kind": "cells"}, nil)
			assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
		})
		t.Run(c.name+"/table not found", func(t *testing.T) {
			w, _ := run(t, c.req, func(e expect) { c.returns(e, app_errors.TableNotFound) })
			assert.Equal(t, http.StatusNotFound, w.Code)
		})
		t.Run(c.name+"/service error", func(t *testing.T) {
			w, _ := run(t, c.req, func(e expect) { c.returns(e, errors.New("boom")) })
			assert.Equal(t, http.StatusInternalServerError, w.Code)
		})
		if c.refused == nil {
			continue
		}
		t.Run(c.name+"/refused with the problems", func(t *testing.T) {
			w, out := run(t, c.req, func(e expect) { c.returns(e, c.refused) })
			assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
			assert.JSONEq(t, c.data, string(out["data"]))
		})
	}
}
