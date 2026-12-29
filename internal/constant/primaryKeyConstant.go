// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package constant

const (
	// UIDTLinks is the uidt of link fields
	UIDTLinks = "links"

	// PrimaryKeyIDColumn is the name of the uuid id column a new table is created with as its default primary key.
	// Only table creation relies on it: a record is addressed by the table's current key columns, which may not include id.
	PrimaryKeyIDColumn = "id"
)

// PrimaryKeyEligibleUIDTs are the field types that may be primary key fields: text-like fields, uuid, and
// number as the only numeric type. Dates, times, booleans, decimals and the like are left out because their
// text form in a row key (and in the API) is not the same as the database's.
var PrimaryKeyEligibleUIDTs = []string{
	"text", "email", "phoneNumber", "url", "uuid", "number",
}

// LinkIsMulti reports whether the link field on this side of a relation holds many linked records
func LinkIsMulti(entityRole, relationType string) bool {
	switch relationType {
	case "many-to-many":
		return true
	case "has-many":
		return entityRole == "source"
	}
	return false
}
