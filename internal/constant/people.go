// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package constant

// How people other than SereniBase users are stored in a record's text columns: with a mark before their ID
const (
	AppUserMark = "app_user:"
	APIKeyMark  = "api_key:"
)

// UserSourceKey is the setting of a user field that says who it takes: SereniBase users (the default), app
// users or both
const (
	UserSourceKey        = "userSource"
	UserSourceSereniBase = "serenibase"
	UserSourceApp        = "app"
	UserSourceBoth       = "both"
)
