// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package constants

import "net/http"

var TableError = struct {
	BaseIDRequired                 ResponseCode
	BaseIDInvalid                  ResponseCode
	WorkspaceIDRequired            ResponseCode
	WorkspaceIDInvalid             ResponseCode
	TitleRequired                  ResponseCode
	TitleTooLong                   ResponseCode
	ViewTitleTooLong               ResponseCode
	TitleInvalid                   ResponseCode
	DescriptionRequired            ResponseCode
	DescriptionInvalid             ResponseCode
	OrderIndexRequired             ResponseCode
	OrderIndexInvalid              ResponseCode
	ValidationFailed               ResponseCode
	TableNotFound                  ResponseCode
	TableAlreadyExists             ResponseCode
	TableNotCreated                ResponseCode
	TableNotUpdated                ResponseCode
	TableNotDeleted                ResponseCode
	ModelIDRequired                ResponseCode
	ModelIDInvalid                 ResponseCode
	ColumnNameRequired             ResponseCode
	ColumnNameInvalid              ResponseCode
	UIDTRequired                   ResponseCode
	UIDTInvalid                    ResponseCode
	DTRequired                     ResponseCode
	DTInvalid                      ResponseCode
	VirtualRequired                ResponseCode
	VirtualInvalid                 ResponseCode
	SystemRequired                 ResponseCode
	SystemInvalid                  ResponseCode
	TypeRequired                   ResponseCode
	TypeInvalid                    ResponseCode
	ViewNotFound                   ResponseCode
	ViewUploadFailed               ResponseCode
	UpdateNotAllowed               ResponseCode
	DeleteNotAllowed               ResponseCode
	ColumnNotFound                 ResponseCode
	ColumnUpdateFailed             ResponseCode
	ColumnIdRequired               ResponseCode
	ColumnIdInvalid                ResponseCode
	ValueRequired                  ResponseCode
	ValueInvalid                   ResponseCode
	RowIdRequired                  ResponseCode
	RowIdInvalid                   ResponseCode
	InvalidColumnMetaForLinkType   ResponseCode
	MetaRequired                   ResponseCode
	MetaInvalid                    ResponseCode
	ViewAttachmentFieldIDRequired  ResponseCode
	ViewAttachmentFieldIDInvalid   ResponseCode
	ViewTargetFieldRequired        ResponseCode
	ViewTargetFieldInvalid         ResponseCode
	ViewDateFieldIDRequired        ResponseCode
	ViewDateFieldIDInvalid         ResponseCode
	ViewStartDateFieldIDRequired   ResponseCode
	ViewStartDateFieldIDInvalid    ResponseCode
	ViewEndDateFieldIDRequired     ResponseCode
	ViewEndDateFieldIDInvalid      ResponseCode
	SplitNotPossible               ResponseCode
	RowNotFound                    ResponseCode
	ActionRequired                 ResponseCode
	ActionInvalid                  ResponseCode
	AttachmentRequired             ResponseCode
	AttachmentInvalid              ResponseCode
	InvalidColumnMetaForLookupType ResponseCode
	LimitRequired                  ResponseCode
	LimitInvalid                   ResponseCode
	PageRequired                   ResponseCode
	PageInvalid                    ResponseCode
	AssetIdRequired                ResponseCode
	AssetIdInvalid                 ResponseCode
	ContentRequired                ResponseCode
	ContentInvalid                 ResponseCode
	UpdatesRequired                ResponseCode
	UpdatesInvalid                 ResponseCode
	SelfReferenceNotAllowed        ResponseCode
	LinkCycleDetected              ResponseCode
	InvalidLookupLinkColumn        ResponseCode
	LinkTargetRowNotFound          ResponseCode
	InvalidLookupTargetColumn      ResponseCode
	InvalidDisplayColumn           ResponseCode
	DisplayColumnInUse             ResponseCode
	ColumnTitleInvalid             ResponseCode
	LinkColumnNotWritable          ResponseCode
	FieldValueRequired             ResponseCode
	InvalidFieldValue              ResponseCode
}{
	BaseIDRequired:                 "TBL_1001",
	BaseIDInvalid:                  "TBL_1002",
	WorkspaceIDRequired:            "TBL_1003",
	WorkspaceIDInvalid:             "TBL_1004",
	TitleRequired:                  "TBL_1005",
	TitleTooLong:                   "TBL_1070",
	ViewTitleTooLong:               "TBL_1071",
	TitleInvalid:                   "TBL_1006",
	DescriptionRequired:            "TBL_1007",
	DescriptionInvalid:             "TBL_1008",
	OrderIndexRequired:             "TBL_1009",
	OrderIndexInvalid:              "TBL_1010",
	ValidationFailed:               "TBL_1011",
	TableNotFound:                  "TBL_1012",
	TableAlreadyExists:             "TBL_1013",
	TableNotCreated:                "TBL_1014",
	TableNotUpdated:                "TBL_1015",
	TableNotDeleted:                "TBL_1016",
	ModelIDRequired:                "TBL_1017",
	ModelIDInvalid:                 "TBL_1018",
	ColumnNameRequired:             "TBL_1019",
	ColumnNameInvalid:              "TBL_1020",
	UIDTRequired:                   "TBL_1021",
	UIDTInvalid:                    "TBL_1022",
	DTRequired:                     "TBL_1023",
	DTInvalid:                      "TBL_1024",
	VirtualRequired:                "TBL_1025",
	VirtualInvalid:                 "TBL_1026",
	SystemRequired:                 "TBL_1027",
	SystemInvalid:                  "TBL_1028",
	TypeRequired:                   "TBL_1029",
	TypeInvalid:                    "TBL_1030",
	ViewNotFound:                   "TBL_1031",
	ViewUploadFailed:               "TBL_1032",
	UpdateNotAllowed:               "TBL_1033",
	DeleteNotAllowed:               "TBL_1034",
	ColumnNotFound:                 "TBL_1035",
	ColumnUpdateFailed:             "TBL_1036",
	ColumnIdRequired:               "TBL_1037",
	ColumnIdInvalid:                "TBL_1038",
	ValueRequired:                  "TBL_1039",
	ValueInvalid:                   "TBL_1040",
	RowIdRequired:                  "TBL_1041",
	RowIdInvalid:                   "TBL_1042",
	MetaRequired:                   "TBL_1043",
	MetaInvalid:                    "TBL_1044",
	ViewAttachmentFieldIDRequired:  "TBL_1060",
	ViewAttachmentFieldIDInvalid:   "TBL_1061",
	ViewTargetFieldRequired:        "TBL_1062",
	ViewTargetFieldInvalid:         "TBL_1063",
	ViewDateFieldIDRequired:        "TBL_1064",
	ViewDateFieldIDInvalid:         "TBL_1065",
	ViewStartDateFieldIDRequired:   "TBL_1066",
	ViewStartDateFieldIDInvalid:    "TBL_1067",
	ViewEndDateFieldIDRequired:     "TBL_1068",
	ViewEndDateFieldIDInvalid:      "TBL_1069",
	SplitNotPossible:               "TBL_1074",
	RowNotFound:                    "TBL_1045",
	ActionRequired:                 "TBL_1046",
	ActionInvalid:                  "TBL_1047",
	InvalidColumnMetaForLinkType:   "TBL_1048",
	AttachmentRequired:             "TBL_1049",
	AttachmentInvalid:              "TBL_1050",
	InvalidColumnMetaForLookupType: "TBL_1051",
	LimitRequired:                  "TBL_1052",
	LimitInvalid:                   "TBL_1053",
	PageRequired:                   "TBL_1054",
	PageInvalid:                    "TBL_1055",
	AssetIdRequired:                "TBL_1056",
	AssetIdInvalid:                 "TBL_1057",
	ContentRequired:                "TBL_1058",
	ContentInvalid:                 "TBL_1059",
	UpdatesRequired:                "TBL_1060",
	UpdatesInvalid:                 "TBL_1061",
	SelfReferenceNotAllowed:        "TBL_1075",
	LinkCycleDetected:              "TBL_1076",
	InvalidLookupLinkColumn:        "TBL_1077",
	LinkTargetRowNotFound:          "TBL_1078",
	InvalidLookupTargetColumn:      "TBL_1079",
	LinkColumnNotWritable:          "TBL_1080",
	InvalidDisplayColumn:           "TBL_1081",
	DisplayColumnInUse:             "TBL_1082",
	FieldValueRequired:             "TBL_1083",
	InvalidFieldValue:              "TBL_1084",
	ColumnTitleInvalid:             "TBL_1085",
}

var TableErrorCodes = map[ResponseCode]MetaResponse{
	TableError.BaseIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Base ID is required",
		Description: "The base_id field is required",
	},
	TableError.BaseIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid Base ID",
		Description: "The provided base_id is invalid or malformed",
	},
	TableError.WorkspaceIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Workspace ID is required",
		Description: "The workspace_id field is required",
	},
	TableError.WorkspaceIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid Workspace ID",
		Description: "The provided workspace_id is invalid or malformed",
	},
	TableError.TitleRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Title is required",
		Description: "The title field is required",
	},
	TableError.TitleTooLong: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Title must be 50 characters or fewer. Please shorten the title and try again",
		Description: "The title exceeds the allowed limit of 50 characters. Use a shorter title with 50 characters or fewer",
	},
	TableError.ViewTitleTooLong: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "View title must be 50 characters or fewer. Please shorten the title and try again",
		Description: "The view title exceeds the allowed limit of 50 characters. Use a shorter view title with 50 characters or fewer",
	},
	TableError.TitleInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid title",
		Description: "The provided title is invalid or malformed",
	},
	TableError.DescriptionRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Description is required",
		Description: "The description field is required",
	},
	TableError.DescriptionInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid description",
		Description: "The provided description is invalid or malformed",
	},
	TableError.OrderIndexRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Order index is required",
		Description: "The order_index field is required",
	},
	TableError.OrderIndexInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid order index",
		Description: "The provided order_index is invalid or malformed",
	},
	TableError.ValidationFailed: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Validation failed",
		Description: "One or more fields failed validation",
	},
	TableError.TableNotFound: {
		HTTPStatus:  http.StatusNotFound,
		Message:     "Table not found",
		Description: "The specified table could not be found",
	},
	TableError.TableAlreadyExists: {
		HTTPStatus:  http.StatusConflict,
		Message:     "Table already exists",
		Description: "A table with the given information already exists",
	},
	TableError.TableNotCreated: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "Table not created",
		Description: "The table could not be created due to an internal error",
	},
	TableError.TableNotUpdated: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "Table not updated",
		Description: "The table could not be updated due to an internal error",
	},
	TableError.TableNotDeleted: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "Table not deleted",
		Description: "The table could not be deleted due to an internal error",
	},
	TableError.ModelIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Model ID is required",
		Description: "The model_id field is required",
	},
	TableError.ModelIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid model ID",
		Description: "The provided model_id is invalid or malformed",
	},
	TableError.ColumnNameRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Column name is required",
		Description: "The column_name field is required",
	},
	TableError.ColumnNameInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid column name",
		Description: "The provided column_name is invalid or malformed",
	},
	TableError.UIDTRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "UIDT is required",
		Description: "The uidt field is required",
	},
	TableError.UIDTInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid UIDT",
		Description: "The provided uidt is invalid or malformed",
	},
	TableError.DTRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "DT is required",
		Description: "The dt field is required",
	},
	TableError.DTInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid DT",
		Description: "The provided dt is invalid or malformed",
	},
	TableError.VirtualRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Virtual is required",
		Description: "The virtual field is required",
	},
	TableError.VirtualInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid virtual",
		Description: "The provided virtual value is invalid or malformed",
	},
	TableError.SystemRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "System is required",
		Description: "The system field is required",
	},
	TableError.SystemInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid system",
		Description: "The provided system value is invalid or malformed",
	},
	TableError.TypeRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Type is required",
		Description: "The type field is required",
	},
	TableError.TypeInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid type",
		Description: "The provided type is invalid or malformed",
	},
	TableError.ViewNotFound: {
		HTTPStatus:  http.StatusNotFound,
		Message:     "View not found",
		Description: "The requested view could not be found",
	},
	TableError.ViewUploadFailed: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "View upload failed",
		Description: "Failed to upload the view due to an internal error",
	},
	TableError.UpdateNotAllowed: {
		HTTPStatus:  http.StatusForbidden,
		Message:     "Update not allowed",
		Description: "Updates are not permitted for this table",
	},
	TableError.DeleteNotAllowed: {
		HTTPStatus:  http.StatusForbidden,
		Message:     "Delete not allowed",
		Description: "Deletes are not permitted for this table",
	},
	TableError.ColumnNotFound: {
		HTTPStatus:  http.StatusNotFound,
		Message:     "Column not found",
		Description: "The requested column could not be found",
	},
	TableError.ColumnUpdateFailed: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "Column update failed",
		Description: "Failed to update the column due to an internal error",
	},
	TableError.ColumnIdRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Column ID is required",
		Description: "The column ID field is required",
	},
	TableError.ColumnIdInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid column ID",
		Description: "The provided column ID is invalid or malformed",
	},
	TableError.ValueRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Value is required",
		Description: "The value field is required",
	},
	TableError.ValueInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid value",
		Description: "The provided value is invalid or malformed",
	},
	TableError.RowIdRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Row ID is required",
		Description: "The row ID field is required",
	},
	TableError.RowIdInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid row ID",
		Description: "The provided row ID is invalid or malformed",
	},
	TableError.InvalidColumnMetaForLinkType: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid payload",
		Description: "The meta field for a link type column is missing required relation information",
	},
	TableError.MetaRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Meta is required",
		Description: "The meta field is required",
	},
	TableError.MetaInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid meta",
		Description: "The provided meta value is invalid or malformed",
	},
	TableError.ViewAttachmentFieldIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "attachment_field_id is required",
		Description: "The meta.attachment_field_id field is required for gallery view",
	},
	TableError.ViewAttachmentFieldIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid attachment_field_id",
		Description: "The meta.attachment_field_id field must be a valid UUID",
	},
	TableError.ViewTargetFieldRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "view_target_field is required",
		Description: "The meta.view_target_field field is required for kanban view",
	},
	TableError.ViewTargetFieldInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid view_target_field",
		Description: "The meta.view_target_field field must be a valid UUID",
	},
	TableError.ViewDateFieldIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "date_field_id is required",
		Description: "The meta.date_field_id field is required for calendar view",
	},
	TableError.ViewDateFieldIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid date_field_id",
		Description: "The meta.date_field_id field must be a valid UUID",
	},
	TableError.ViewStartDateFieldIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "start_date_field_id is required",
		Description: "The meta.start_date_field_id field is required for ganttchart view",
	},
	TableError.ViewStartDateFieldIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid start_date_field_id",
		Description: "The meta.start_date_field_id field must be a valid UUID",
	},
	TableError.ViewEndDateFieldIDRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "end_date_field_id is required",
		Description: "The meta.end_date_field_id field is required for ganttchart view",
	},
	TableError.ViewEndDateFieldIDInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid end_date_field_id",
		Description: "The meta.end_date_field_id field must be a valid UUID",
	},
	TableError.SplitNotPossible: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Split is not possible",
		Description: "The selected column cannot be split into multiple parts",
	},
	TableError.RowNotFound: {
		HTTPStatus:  http.StatusNotFound,
		Message:     "Row not found",
		Description: "The requested row could not be found",
	},
	TableError.ActionRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Action is required",
		Description: "The action field is required",
	},
	TableError.ActionInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid action",
		Description: "The provided action is invalid or not supported",
	},
	TableError.AttachmentRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Attachment is required",
		Description: "The attachment field is required",
	},
	TableError.AttachmentInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid attachment",
		Description: "The provided attachment is invalid or malformed",
	},
	TableError.InvalidColumnMetaForLookupType: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid payload",
		Description: "The meta field for a lookup type column is missing required information",
	},
	TableError.LimitRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Limit is required",
		Description: "The page size (limit) field is required",
	},
	TableError.LimitInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid limit",
		Description: "The provided page size (limit) is invalid or malformed",
	},
	TableError.PageRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Page number is required",
		Description: "The page number field is required",
	},
	TableError.PageInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid page number",
		Description: "The provided page number is invalid or malformed",
	},
	TableError.AssetIdRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Asset ID is required",
		Description: "The asset ID field is required",
	},
	TableError.AssetIdInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid asset ID",
		Description: "The provided asset ID is invalid or malformed",
	},
	TableError.ContentRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Content is required",
		Description: "The content field is required",
	},
	TableError.ContentInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid content",
		Description: "The provided content is invalid or malformed",
	},
	TableError.SelfReferenceNotAllowed: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Self reference not allowed",
		Description: "A record cannot be linked to itself",
	},
	TableError.LinkCycleDetected: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Link would create a cycle",
		Description: "Linking these records would create a circular parent-child chain",
	},
	TableError.InvalidLookupLinkColumn: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid lookup link field",
		Description: "The link field for this lookup is missing, is not a link field, or does not belong to this table and relation",
	},
	TableError.LinkTargetRowNotFound: {
		HTTPStatus:  http.StatusNotFound,
		Message:     "Linked record not found",
		Description: "The record to link or unlink does not exist",
	},
	TableError.InvalidLookupTargetColumn: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Lookup field not allowed",
		Description: "A lookup cannot point to a link, lookup or rollup field",
	},
	TableError.LinkColumnNotWritable: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Field is not directly writable",
		Description: "Link and lookup fields cannot be written through this endpoint; use the link endpoint instead",
	},
	TableError.InvalidDisplayColumn: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Field can't be used as the display column",
		Description: "The display column must be a plain field of the linked table; links, lookups, rollups, attachments, JSON and system fields can't be used",
	},
	TableError.DisplayColumnInUse: {
		HTTPStatus:  http.StatusConflict,
		Message:     "Field is used as a display column",
		Description: "A link field shows this field as its label, so its type can't be changed to links, lookup, rollup, attachment or JSON",
	},
	TableError.FieldValueRequired: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Field can't be empty",
		Description: "The field doesn't allow empty values (NOT NULL), so every record needs a value in it",
	},
	TableError.InvalidFieldValue: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Value not allowed",
		Description: "The value doesn't fit the field's settings, e.g. an option the field doesn't have or an invalid email",
	},
	TableError.ColumnTitleInvalid: {
		HTTPStatus:  http.StatusBadRequest,
		Message:     "Invalid column title",
		Description: "The column title is empty or too long",
	},
}

var TableSuccess = struct {
	TableCreated                       ResponseCode
	TableUpdated                       ResponseCode
	TableDeleted                       ResponseCode
	TableFetched                       ResponseCode
	ColumnAdded                        ResponseCode
	ColumnFetched                      ResponseCode
	ColumnUpdated                      ResponseCode
	TrimWhitespaceBoth                 ResponseCode
	TrimWhitespaceLeading              ResponseCode
	TrimWhitespaceTrailing             ResponseCode
	TrimWhitespaceCollapse             ResponseCode
	CaseNormalizationLowercase         ResponseCode
	CaseNormalizationUppercase         ResponseCode
	CaseNormalizationTitleCase         ResponseCode
	CaseNormalizationSentenceCase      ResponseCode
	FindReplace                        ResponseCode
	FindReplaceMatchCase               ResponseCode
	FindReplaceIgnoreCase              ResponseCode
	FindReplaceEntireValue             ResponseCode
	RemoveSpecialCharacters            ResponseCode
	RemoveSpecialCharactersSymbols     ResponseCode
	RemoveSpecialCharactersCurrency    ResponseCode
	RemoveSpecialCharactersBrackets    ResponseCode
	RemoveSpecialCharactersPunctuation ResponseCode
	RemoveSpecialCharactersCustom      ResponseCode
	RemoveFormatting                   ResponseCode
	RemoveFormattingCurrency           ResponseCode
	RemoveFormattingPercentage         ResponseCode
	RemoveFormattingSeparator          ResponseCode
	RemoveFormattingPhone              ResponseCode
	RemoveFormattingDate               ResponseCode
	RemoveFormattingCustom             ResponseCode
	RemoveDuplicates                   ResponseCode
	ColumnSplit                  	   ResponseCode
	TableSplit                         ResponseCode
	TableSplitPreview                  ResponseCode
	TableMerge                         ResponseCode
	TableMergePreview                  ResponseCode
	MergeColumns                       ResponseCode
	ExtractSubstring                   ResponseCode
	ViewCreated                        ResponseCode
	ViewFetched                        ResponseCode
	ViewUpdated                        ResponseCode
	ViewDeleted                        ResponseCode
	ColumnDeleted                      ResponseCode
	RecordCreated                      ResponseCode
	RecordsFetched                     ResponseCode
	RowDataInserted                    ResponseCode
	RowDeleted                         ResponseCode
	ColumnReordered                    ResponseCode
	RowDataRemoved                     ResponseCode
}{
	TableCreated:                       "TBL_SUCCESS_5001",
	TableUpdated:                       "TBL_SUCCESS_5002",
	TableDeleted:                       "TBL_SUCCESS_5003",
	TableFetched:                       "TBL_SUCCESS_5004",
	ColumnAdded:                        "TBL_SUCCESS_5005",
	ColumnFetched:                      "TBL_SUCCESS_5006",
	ColumnUpdated:                      "TBL_SUCCESS_5011",
	TrimWhitespaceBoth:                 "TBL_SUCCESS_5019",
	TrimWhitespaceLeading:              "TBL_SUCCESS_5020",
	TrimWhitespaceTrailing:             "TBL_SUCCESS_5021",
	TrimWhitespaceCollapse:             "TBL_SUCCESS_5022",
	CaseNormalizationLowercase:         "TBL_SUCCESS_5023",
	CaseNormalizationUppercase:         "TBL_SUCCESS_5024",
	CaseNormalizationTitleCase:         "TBL_SUCCESS_5025",
	CaseNormalizationSentenceCase:      "TBL_SUCCESS_5026",
	FindReplace:                        "TBL_SUCCESS_5027",
	FindReplaceMatchCase:               "TBL_SUCCESS_5028",
	FindReplaceIgnoreCase:              "TBL_SUCCESS_5029",
	FindReplaceEntireValue:             "TBL_SUCCESS_5030",
	RemoveSpecialCharacters:            "TBL_SUCCESS_5031",
	RemoveSpecialCharactersSymbols:     "TBL_SUCCESS_5032",
	RemoveSpecialCharactersCurrency:    "TBL_SUCCESS_5033",
	RemoveSpecialCharactersBrackets:    "TBL_SUCCESS_5034",
	RemoveSpecialCharactersPunctuation: "TBL_SUCCESS_5035",
	RemoveSpecialCharactersCustom:      "TBL_SUCCESS_5036",
	RemoveFormatting:                   "TBL_SUCCESS_5037",
	RemoveFormattingCurrency:           "TBL_SUCCESS_5038",
	RemoveFormattingPercentage:         "TBL_SUCCESS_5039",
	RemoveFormattingSeparator:          "TBL_SUCCESS_5040",
	RemoveFormattingPhone:              "TBL_SUCCESS_5041",
	RemoveFormattingDate:               "TBL_SUCCESS_5042",
	RemoveFormattingCustom:             "TBL_SUCCESS_5043",
	RemoveDuplicates:                   "TBL_SUCCESS_5044",
	ColumnSplit:                        "TBL_SUCCESS_5047",
	TableSplit:                         "TBL_SUCCESS_5048",
	TableSplitPreview:                  "TBL_SUCCESS_5049",
	TableMerge:                         "TBL_SUCCESS_5050",
	TableMergePreview:                  "TBL_SUCCESS_5051",
	MergeColumns:                       "TBL_SUCCESS_5045",
	ExtractSubstring:                   "TBL_SUCCESS_5046",
	ViewCreated:                        "TBL_SUCCESS_5007",
	ViewFetched:                        "TBL_SUCCESS_5008",
	ViewUpdated:                        "TBL_SUCCESS_5009",
	ViewDeleted:                        "TBL_SUCCESS_5010",
	ColumnDeleted:                      "TBL_SUCCESS_5012",
	RecordCreated:                      "TBL_SUCCESS_5013",
	RecordsFetched:                     "TBL_SUCCESS_5014",
	RowDataInserted:                    "TBL_SUCCESS_5015",
	RowDeleted:                         "TBL_SUCCESS_5016",
	ColumnReordered:                    "TBL_SUCCESS_5017",
	RowDataRemoved:                     "TBL_SUCCESS_5018",
}

var TableSuccessCodes = map[ResponseCode]MetaResponse{
	TableSuccess.TableCreated: {
		HTTPStatus:  http.StatusCreated,
		Message:     "Table created successfully",
		Description: "The table has been created successfully",
	},
	TableSuccess.TableUpdated: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table updated successfully",
		Description: "The table has been updated successfully",
	},
	TableSuccess.TableDeleted: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table deleted successfully",
		Description: "The table has been deleted successfully",
	},
	TableSuccess.TableFetched: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table fetched successfully",
		Description: "The table has been fetched successfully",
	},
	TableSuccess.ColumnAdded: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column added successfully",
		Description: "The column has been added to the table successfully",
	},
	TableSuccess.ColumnFetched: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column fetched successfully",
		Description: "The column has been fetched successfully",
	},
	TableSuccess.ViewCreated: {
		HTTPStatus:  http.StatusCreated,
		Message:     "View created successfully",
		Description: "The view has been created successfully",
	},
	TableSuccess.ViewFetched: {
		HTTPStatus:  http.StatusOK,
		Message:     "View fetched successfully",
		Description: "The view has been fetched successfully",
	},
	TableSuccess.ViewUpdated: {
		HTTPStatus:  http.StatusOK,
		Message:     "View updated successfully",
		Description: "The view has been updated successfully",
	},
	TableSuccess.ViewDeleted: {
		HTTPStatus:  http.StatusOK,
		Message:     "View deleted successfully",
		Description: "The view has been deleted successfully",
	},
	TableSuccess.ColumnUpdated: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column updated successfully",
		Description: "The column has been updated successfully",
	},
	TableSuccess.ColumnDeleted: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column deleted successfully",
		Description: "The column has been deleted successfully",
	},
	TableSuccess.RecordCreated: {
		HTTPStatus:  http.StatusCreated,
		Message:     "Record created successfully",
		Description: "The record has been created successfully",
	},
	TableSuccess.RecordsFetched: {
		HTTPStatus:  http.StatusOK,
		Message:     "Records fetched successfully",
		Description: "The records have been fetched successfully",
	},
	TableSuccess.RowDataInserted: {
		HTTPStatus:  http.StatusCreated,
		Message:     "Row data inserted successfully",
		Description: "The row data has been inserted successfully",
	},
	TableSuccess.RowDeleted: {
		HTTPStatus:  http.StatusOK,
		Message:     "Row deleted successfully",
		Description: "The row has been deleted successfully",
	},
	TableSuccess.ColumnReordered: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column reordered successfully",
		Description: "The columns have been reordered successfully",
	},
	TableSuccess.RowDataRemoved: {
		HTTPStatus:  http.StatusOK,
		Message:     "Row data removed successfully",
		Description: "The row data has been removed successfully",
	},
	TableSuccess.TrimWhitespaceBoth: {
		HTTPStatus:  http.StatusOK,
		Message:     "Leading and trailing whitespace trimmed successfully",
		Description: "Leading and trailing whitespace have been removed where applicable; summary included in response data",
	},
	TableSuccess.TrimWhitespaceLeading: {
		HTTPStatus:  http.StatusOK,
		Message:     "Leading whitespace trimmed successfully",
		Description: "Leading whitespace has been removed where applicable; summary included in response data",
	},
	TableSuccess.TrimWhitespaceTrailing: {
		HTTPStatus:  http.StatusOK,
		Message:     "Trailing whitespace trimmed successfully",
		Description: "Trailing whitespace has been removed where applicable; summary included in response data",
	},
	TableSuccess.TrimWhitespaceCollapse: {
		HTTPStatus:  http.StatusOK,
		Message:     "Internal spaces collapsed successfully",
		Description: "Multiple internal spaces collapsed into single spaces where applicable; summary included in response data",
	},
	TableSuccess.MergeColumns: {
		HTTPStatus:  http.StatusOK,
		Message:     "Columns merged successfully",
		Description: "Selected columns have been merged into a new column; summary included in response data",
	},
	TableSuccess.ExtractSubstring: {
		HTTPStatus:  http.StatusOK,
		Message:     "Substring extracted successfully",
		Description: "Substring extraction completed successfully; summary included in response data",
	},
	TableSuccess.CaseNormalizationLowercase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Converted to lowercase successfully",
		Description: "Selected columns converted to lowercase where applicable; summary included in response data",
	},
	TableSuccess.CaseNormalizationUppercase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Converted to uppercase successfully",
		Description: "Selected columns converted to uppercase where applicable; summary included in response data",
	},
	TableSuccess.CaseNormalizationTitleCase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Converted to title case successfully",
		Description: "Selected columns converted to title case where applicable; summary included in response data",
	},
	TableSuccess.CaseNormalizationSentenceCase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Converted to sentence case successfully",
		Description: "Selected columns converted to sentence case where applicable; summary included in response data",
	},

	TableSuccess.FindReplace: {
		HTTPStatus:  http.StatusOK,
		Message:     "Find and replace completed successfully",
		Description: "Find & Replace operation completed where applicable; summary included in response data",
	},

	TableSuccess.FindReplaceMatchCase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Find & replace (case-sensitive) completed successfully",
		Description: "Case-sensitive find & replace operation completed where applicable; summary included in response data",
	},

	TableSuccess.FindReplaceIgnoreCase: {
		HTTPStatus:  http.StatusOK,
		Message:     "Find & replace (case-insensitive) completed successfully",
		Description: "Case-insensitive find & replace operation completed where applicable; summary included in response data",
	},

	TableSuccess.FindReplaceEntireValue: {
		HTTPStatus:  http.StatusOK,
		Message:     "Find & replace (entire value match) completed successfully",
		Description: "Find & replace operation that matched entire cell values completed where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharacters: {
		HTTPStatus:  http.StatusOK,
		Message:     "Special characters removed successfully",
		Description: "Special characters have been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharactersSymbols: {
		HTTPStatus:  http.StatusOK,
		Message:     "Symbol characters removed successfully",
		Description: "Common symbol characters have been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharactersCurrency: {
		HTTPStatus:  http.StatusOK,
		Message:     "Currency symbols removed successfully",
		Description: "Currency symbols have been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharactersBrackets: {
		HTTPStatus:  http.StatusOK,
		Message:     "Bracket characters removed successfully",
		Description: "Bracket characters have been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharactersPunctuation: {
		HTTPStatus:  http.StatusOK,
		Message:     "Punctuation characters removed successfully",
		Description: "Punctuation characters have been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveSpecialCharactersCustom: {
		HTTPStatus:  http.StatusOK,
		Message:     "Custom character removed successfully",
		Description: "The specified custom character has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormatting: {
		HTTPStatus:  http.StatusOK,
		Message:     "Formatting removed successfully",
		Description: "Formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingCurrency: {
		HTTPStatus:  http.StatusOK,
		Message:     "Currency formatting removed successfully",
		Description: "Currency formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingPercentage: {
		HTTPStatus:  http.StatusOK,
		Message:     "Percentage formatting removed successfully",
		Description: "Percentage formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingSeparator: {
		HTTPStatus:  http.StatusOK,
		Message:     "Separator formatting removed successfully",
		Description: "Separator formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingPhone: {
		HTTPStatus:  http.StatusOK,
		Message:     "Phone formatting removed successfully",
		Description: "Phone formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingDate: {
		HTTPStatus:  http.StatusOK,
		Message:     "Date formatting removed successfully",
		Description: "Date formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveFormattingCustom: {
		HTTPStatus:  http.StatusOK,
		Message:     "Custom formatting removed successfully",
		Description: "Custom formatting has been removed from selected columns where applicable; summary included in response data",
	},
	TableSuccess.RemoveDuplicates: {
		HTTPStatus:  http.StatusOK,
		Message:     "Duplicates removed successfully",
		Description: "Duplicate rows have been processed; summary with total rows affected and duplicate rows identified included in response data",
	},
	TableSuccess.ColumnSplit: {
		HTTPStatus:  http.StatusOK,
		Message:     "Column split completed successfully",
		Description: "The selected column has been split into new columns successfully",
	},
	TableSuccess.TableSplit: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table split completed successfully",
		Description: "The chosen rows or columns have been split off into a new table",
	},
	TableSuccess.TableSplitPreview: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table split preview ready",
		Description: "What the new table would hold, with the errors and warnings of the split; nothing was written",
	},
	TableSuccess.TableMerge: {
		HTTPStatus:  http.StatusOK,
		Message:     "Tables merged successfully",
		Description: "The tables have been merged into one table",
	},
	TableSuccess.TableMergePreview: {
		HTTPStatus:  http.StatusOK,
		Message:     "Table merge preview ready",
		Description: "What the merged table would hold, with the errors and warnings of the merge; nothing was written",
	},
}
