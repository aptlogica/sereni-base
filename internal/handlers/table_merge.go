// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"errors"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConst "github.com/aptlogica/sereni-base/internal/utils/response/constants"
	"github.com/gin-gonic/gin"
)

// @Summary      Preview a table merge
// @Description  Dry run of a merge: what the target table would hold, with the errors that stop the merge and the warnings about it. Nothing is written. Without new_table_title and target_table_id the next free name is generated and returned in result.title; with name_only only the name is given or checked.
// @Tags         Admin Table Column
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string                  true  "This table ID (one of the tables to merge)"
// @Param        request  body      dto.MergeTablesRequest  true  "Kind (rows or columns), the tables and what is taken from each, and the target"
// @Success      200      {object}  dto.MergePreviewResponse  "Preview returned in success.data"
// @Failure      400      {object}  models.ErrorResponse      "Bad Request — invalid payload"
// @Failure      401      {object}  models.ErrorResponse      "Unauthorized"
// @Failure      403      {object}  models.ErrorResponse      "Forbidden"
// @Failure      404      {object}  models.ErrorResponse      "Not Found — table missing"
// @Security     BearerAuth
// @Router       /table/{id}/merge/preview [post]
func (h *TableHandler) PreviewMergeTables(c *gin.Context) {
	var req dto.MergeTablesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	schemaName, _ := c.Get("schema")
	schema, _ := schemaName.(string)

	result, err := h.tableManagementService.PreviewMergeTables(c, schema, c.Param("id"), req)
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.TableSuccess.TableMergePreview, result)
}

// @Summary      Merge tables
// @Description  Merges tables by rows or by columns into a new table or into one of them. What was merged is only deleted from the tables it came from after the target is complete and checked, and only when asked to.
// @Tags         Admin Table Column
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string                  true  "This table ID (one of the tables to merge)"
// @Param        request  body      dto.MergeTablesRequest  true  "Kind (rows or columns), the tables and what is taken from each, and the target"
// @Success      200      {object}  dto.MergeTablesResponse  "The target table in success.data"
// @Failure      400      {object}  models.ErrorResponse     "Bad Request — invalid payload"
// @Failure      401      {object}  models.ErrorResponse     "Unauthorized"
// @Failure      403      {object}  models.ErrorResponse     "Forbidden"
// @Failure      404      {object}  models.ErrorResponse     "Not Found — table missing"
// @Failure      422      {object}  models.ErrorResponse     "The merge is not valid; the problems are in error data"
// @Failure      500      {object}  models.ErrorResponse     "Internal Server Error"
// @Security     BearerAuth
// @Router       /table/{id}/merge [post]
func (h *TableHandler) MergeTables(c *gin.Context) {
	var req dto.MergeTablesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	schemaName, _ := c.Get("schema")
	schema, _ := schemaName.(string)
	userIDVal, _ := c.Get("user_id")
	userID, _ := userIDVal.(string)

	result, err := h.tableManagementService.MergeTables(c, schema, c.Param("id"), userID, req)
	var invalid *dto.MergeTablesError
	if errors.As(err, &invalid) {
		response.SendErrorWithData(c, responseConst.Error.ValidationFailed, "the tables cannot be merged", invalid.Problems)
		return
	}
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.TableSuccess.TableMerge, result)
}
