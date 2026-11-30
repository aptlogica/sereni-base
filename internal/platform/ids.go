// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"strings"

	"github.com/google/uuid"
)

// Public ID prefixes. Bases, tables and fields are UUIDs without dashes; records are the row's id (a uuid; older tables an integer).
const (
	PrefixBase   = "bse_"
	PrefixTable  = "tbl_"
	PrefixField  = "fld_"
	PrefixRecord = "rec_"
)

// EncodeUUID returns prefix + the UUID without dashes, e.g. tbl_3f2a9c1e...; id is a dashed or plain UUID
func EncodeUUID(prefix, id string) string {
	if u, err := uuid.Parse(id); err == nil {
		return prefix + strings.ReplaceAll(u.String(), "-", "")
	}
	return prefix + strings.ReplaceAll(strings.ToLower(id), "-", "")
}

// DecodeUUID returns the dashed UUID in a prefixed ID. ok is false when value lacks the prefix or the
// rest is not 32 hex characters.
func DecodeUUID(prefix, value string) (string, bool) {
	rest, found := strings.CutPrefix(value, prefix)
	if !found || len(rest) != 32 {
		return "", false
	}
	u, err := uuid.Parse(rest)
	if err != nil {
		return "", false
	}
	return u.String(), true
}

// EncodeRecordID returns rec_<id> for a row id as the database holds it: rec_ + the uuid without dashes for
// tables with a uuid id, rec_ + the number for older tables with an integer id.
func EncodeRecordID(id string) string {
	if u, err := uuid.Parse(id); err == nil {
		return PrefixRecord + strings.ReplaceAll(u.String(), "-", "")
	}
	return PrefixRecord + id
}

// DecodeRecordID returns the row id in rec_<id> as the database holds it: the dashed lowercase uuid, or the
// number for older tables. Dashes, uppercase, leading zeros, signs and zero are rejected, so every record has
// exactly one ID.
func DecodeRecordID(value string) (string, bool) {
	rest, found := strings.CutPrefix(value, PrefixRecord)
	if !found || rest == "" {
		return "", false
	}
	if len(rest) == 32 {
		for _, r := range rest {
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
				return "", false
			}
		}
		u, err := uuid.Parse(rest)
		if err != nil {
			return "", false
		}
		return u.String(), true
	}
	if rest[0] == '0' || len(rest) > 18 {
		return "", false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return rest, true
}

// isUUIDID reports whether value starts with the prefix, i.e. must be resolved as an ID, not a name
func isUUIDID(prefix, value string) bool {
	return strings.HasPrefix(value, prefix)
}
