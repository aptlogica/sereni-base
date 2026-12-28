// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package constants

import "net/http"

// AppAuthError: the base API with app login (sereni-auth), Developer › Overview
var AppAuthError = struct {
	NotConfigured  ResponseCode
	Unavailable    ResponseCode
	EnableFailed   ResponseCode
	NotOn          ResponseCode
	PublicIDFailed ResponseCode
	WorkspaceOff   ResponseCode
}{
	NotConfigured:  "APA_1001",
	Unavailable:    "APA_1002",
	EnableFailed:   "APA_1003",
	NotOn:          "APA_1004",
	PublicIDFailed: "APA_1005",
	WorkspaceOff:   "APA_1006",
}

var AppAuthErrorCodes = map[ResponseCode]MetaResponse{
	AppAuthError.NotConfigured: {
		HTTPStatus:  http.StatusServiceUnavailable,
		Message:     "App login is not configured on this server",
		Description: "SERENI_AUTH_SVC_URL or SERENI_AUTH_SERVICE_CREDENTIAL is empty",
	},
	AppAuthError.Unavailable: {
		HTTPStatus:  http.StatusBadGateway,
		Message:     "Login service unreachable, nothing was changed",
		Description: "sereni-auth could not be reached, timed out or failed",
	},
	AppAuthError.EnableFailed: {
		HTTPStatus:  http.StatusBadGateway,
		Message:     "The API couldn't be turned on",
		Description: "The login service refused a step of turning the API on; the message says which",
	},
	AppAuthError.NotOn: {
		HTTPStatus:  http.StatusConflict,
		Message:     "The API is not on for this base",
		Description: "Turn the API on first",
	},
	AppAuthError.PublicIDFailed: {
		HTTPStatus:  http.StatusInternalServerError,
		Message:     "App login could not be turned on",
		Description: "No unused workspace login ID was found after several attempts; try again",
	},
	AppAuthError.WorkspaceOff: {
		HTTPStatus:  http.StatusConflict,
		Message:     "App login is off for this workspace",
		Description: "Turn it on in the workspace's Developer first; then each base can turn its API on",
	},
}

var AppAuthSuccess = struct {
	Fetched  ResponseCode
	Enabled  ResponseCode
	Disabled ResponseCode
	Synced   ResponseCode
}{
	Fetched:  "APA_SUCCESS_2001",
	Enabled:  "APA_SUCCESS_2002",
	Disabled: "APA_SUCCESS_2003",
	Synced:   "APA_SUCCESS_2004",
}

var AppAuthSuccessCodes = map[ResponseCode]MetaResponse{
	AppAuthSuccess.Fetched: {
		HTTPStatus:  http.StatusOK,
		Message:     "API status fetched successfully",
		Description: "The base API, its app login and the setup checklist",
	},
	AppAuthSuccess.Enabled: {
		HTTPStatus:  http.StatusOK,
		Message:     "API turned on successfully",
		Description: "The base API is on with app login, its application and built-in roles",
	},
	AppAuthSuccess.Disabled: {
		HTTPStatus:  http.StatusOK,
		Message:     "API turned off successfully",
		Description: "The base API is off; its keys, roles and rules are kept",
	},
	AppAuthSuccess.Synced: {
		HTTPStatus:  http.StatusOK,
		Message:     "Access rules synced",
		Description: "The grants of every table were sent to the login service",
	},
}
