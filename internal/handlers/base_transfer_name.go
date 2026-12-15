// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/sbase"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"
	"github.com/gin-gonic/gin"
)

// The limits of the name of a base: the ones the create base dialog has
const (
	baseNameMinLength = 3
	baseNameMaxLength = 50

	errBaseNameTooShort = "Base name must be at least 3 characters"
	errBaseNameTooLong  = "Base name must be less than 50 characters"
	errBaseNameTaken    = "Base name already exists"
)

// baseTitleChecker is what a transfer service can say about the bases of a workspace: whether one already has a title
// (case does not matter). A service that cannot says nothing, and a name is then only checked for its length.
type baseTitleChecker interface {
	BaseTitleTaken(ctx context.Context, schemaName, workspaceID, title string) (bool, error)
}

// baseNameProblem says what is wrong with the length of a name of a base, or "" when it is fine. A name is counted without
// the spaces around it.
func baseNameProblem(name string) string {
	switch n := utf8.RuneCountInString(strings.TrimSpace(name)); {
	case n < baseNameMinLength:
		return errBaseNameTooShort
	case n > baseNameMaxLength:
		return errBaseNameTooLong
	}
	return ""
}

// checkImportBaseName refuses an import whose new base would have a name that is too short, too long or, for a name typed,
// already used in the workspace (the response is sent then, and no job starts).
//   - A name typed is checked for its length and for being free (case does not matter).
//   - With none typed, a csv, a workbook or a json file is named after the file, and that name is only checked for its length:
//     a name that is already used is numbered ("name (2)") when the base is created, as the name stored in a Sereni Base file is.
//   - A Sereni Base file with no name typed keeps the name stored in it and is not checked.
func (h *BaseTransferHandler) checkImportBaseName(c *gin.Context, schema, workspaceID, format, typed, fromFile string) bool {
	name := strings.TrimSpace(typed)
	given := name != ""
	if !given {
		if format == sbase.Name {
			return true
		}
		name = strings.TrimSpace(fromFile)
	}
	if problem := baseNameProblem(name); problem != "" {
		response.SendErrorWithMessage(c, responseConst.Error.InvalidPayload, problem)
		return false
	}
	if !given {
		return true
	}
	if checker, ok := h.transferService.(baseTitleChecker); ok {
		taken, err := checker.BaseTitleTaken(c.Request.Context(), schema, workspaceID, name)
		if err != nil {
			response.SendError(c, responseConst.Error.InternalError)
			return false
		}
		if taken {
			response.SendErrorWithMessage(c, responseConst.Error.InvalidPayload, errBaseNameTaken)
			return false
		}
	}
	return true
}
