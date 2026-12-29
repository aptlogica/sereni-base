// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth_test

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthorizeFile(t *testing.T) {
	const all, own = "storage.docs:read", "storage.docs:read.own"
	for _, tc := range []struct {
		name         string
		token        string
		grants       map[string][]string
		anonymousToo bool
		own          bool
		refused      bool
	}{
		{name: "anonymous with a rule", grants: map[string][]string{"": {all}}},
		{name: "anonymous without a rule", refused: true},
		{name: "a user with a rule for all files", token: "jwt", grants: map[string][]string{"jwt": {all}}},
		{name: "own files are allowed and marked", token: "jwt", grants: map[string][]string{"jwt": {own}}, own: true},
		{name: "own and all files", token: "jwt", grants: map[string][]string{"jwt": {own, all}}},
		{name: "own files, and all through Anonymous", token: "jwt", grants: map[string][]string{"jwt": {own}, "": {all}}, anonymousToo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, auth, _, svc := requestSetup(t)
			auth.grants = tc.grants
			expectLoginOn(m)
			expectAppAccess(m, "every_app")
			expectLoginSettings(m, "[]", "[]", tc.anonymousToo)
			access, err := svc.AuthorizeFile(context.Background(), schema, baseID, tc.token, "GET", "/storage/docs/file")
			if tc.refused {
				assert.Equal(t, "forbidden", codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.own, access.OwnOnly)
		})
	}
}

func expectFileCount(m sqlmock.Sqlmock, rows *sqlmock.Rows) {
	m.ExpectQuery(q(`FROM "public".base_storage_file`)).WithArgs(baseID).WillReturnRows(rows)
}

func TestDeleteFolderWithFilesNeedsForce(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	expectLoginOn(m)
	m.ExpectExec(q(`DELETE FROM "public".base_storage_folder d`)).WithArgs(baseID, "docs", false).WillReturnResult(sqlmock.NewResult(0, 0))
	expectFileCount(m, sqlmock.NewRows([]string{"folder", "n"}).AddRow("docs", 2))
	_, err := svc.DeleteFolder(context.Background(), schema, baseID, "docs", false)
	var apiErr *app_errors.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, 409, apiErr.StatusCode)
	assert.Equal(t, "folder_not_empty", apiErr.Code)
	assert.Equal(t, map[string]any{"file_count": int64(2)}, apiErr.Details)
}

func TestFileSizeLimitIsWhatTheVirusScanTakes(t *testing.T) {
	_, _, _, _, svc := requestSetup(t)
	tooBig := platform.MaxStorageFileMB + 1
	_, err := svc.UpdateStorage(context.Background(), schema, baseID, dto.UpdateStorageRequest{MaxFileMB: &tooBig})
	var apiErr *app_errors.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "invalid_max_file_size", apiErr.Code)
}

func TestUpdateFolder(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	expectBase(m)
	m.ExpectExec(q(`UPDATE "public".base_storage_folder SET public = $3`)).WithArgs(baseID, "nope", true).WillReturnResult(sqlmock.NewResult(0, 0))
	public := true
	_, err := svc.UpdateFolder(context.Background(), schema, baseID, "nope", dto.UpdateFolderRequest{Public: &public})
	var apiErr *app_errors.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, 404, apiErr.StatusCode)
	assert.Equal(t, "folder_not_found", apiErr.Code)
}
