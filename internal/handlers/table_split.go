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

// @Summary      Preview a table split
// @Description  Dry run of a split: what the new table would hold, with the errors that stop the split and the warnings about it. Nothing is written. Without new_table_title the next free name is generated and returned in new_table.title; with name_only only the name is given or checked.
// @Tags         Admin Table Column
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string                 true  "Source table ID"
// @Param        request  body      dto.SplitTableRequest  true  "Kind (rows or columns), new table name, and the row filter or the columns"
// @Success      200      {object}  dto.SplitPreviewResponse  "Preview returned in success.data"
// @Failure      400      {object}  models.ErrorResponse      "Bad Request — invalid payload"
// @Failure      401      {object}  models.ErrorResponse      "Unauthorized"
// @Failure      403      {object}  models.ErrorResponse      "Forbidden"
// @Failure      404      {object}  models.ErrorResponse      "Not Found — table missing"
// @Security     BearerAuth
// @Router       /table/{id}/split/preview [post]
func (h *TableHandler) PreviewSplitTable(c *gin.Context) {
	var req dto.SplitTableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	schemaName, _ := c.Get("schema")
	schema, _ := schemaName.(string)

	result, err := h.tableManagementService.PreviewSplitTable(c, schema, c.Param("id"), req)
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.TableSuccess.TableSplitPreview, result)
}

// @Summary      Split a table
// @Description  Splits rows (chosen with a filter) or columns off a table into a new table. What is split off is taken out of the source table. The source is only changed after the new table is created and checked.
// @Tags         Admin Table Column
// @Accept       json
// @Produce      json
// @Param        X-Request-ID  header  string  false  "Optional client-generated request trace ID"
// @Param        id       path      string                 true  "Source table ID"
// @Param        request  body      dto.SplitTableRequest  true  "Kind (rows or columns), new table name, and the row filter or the columns"
// @Success      200      {object}  dto.SplitTableResponse  "The new table in success.data"
// @Failure      400      {object}  models.ErrorResponse    "Bad Request — invalid payload"
// @Failure      401      {object}  models.ErrorResponse    "Unauthorized"
// @Failure      403      {object}  models.ErrorResponse    "Forbidden"
// @Failure      404      {object}  models.ErrorResponse    "Not Found — table missing"
// @Failure      422      {object}  models.ErrorResponse    "The split is not valid; the problems are in error data"
// @Failure      500      {object}  models.ErrorResponse    "Internal Server Error"
// @Security     BearerAuth
// @Router       /table/{id}/split [post]
func (h *TableHandler) SplitTable(c *gin.Context) {
	var req dto.SplitTableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	schemaName, _ := c.Get("schema")
	schema, _ := schemaName.(string)
	userIDVal, _ := c.Get("user_id")
	userID, _ := userIDVal.(string)

	result, err := h.tableManagementService.SplitTable(c, schema, c.Param("id"), userID, req)
	var invalid *dto.SplitTableError
	if errors.As(err, &invalid) {
		response.SendErrorWithData(c, responseConst.Error.ValidationFailed, "the table cannot be split", invalid.Problems)
		return
	}
	if err != nil {
		response.CheckAndSendError(c, err)
		return
	}
	response.SendSuccess(c, responseConst.TableSuccess.TableSplit, result)
}
