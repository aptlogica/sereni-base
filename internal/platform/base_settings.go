// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/lib/pq"
)

// Settings of a base's API live in base_api.settings (jsonb), one key per feature. A missing key means the
// feature is off, so no feature needs a backfill. Each feature has its own typed struct; unknown keys are
// rejected on write (see dto.UpdateBaseAPISettingsRequest) and ignored on read.
const (
	// The names requireFeature takes, which are also the keys in settings
	featureBaseManagement = "base_management"
	featureUserManagement = "user_management"
	// settingDocs is the key of docsSettings
	settingDocs = "docs"
)

// docsSettings says who may open the base's API docs. They show table and field names. A base from before this
// setting has no key: its docs stay public, as they were. New ones start private (newBaseSettings).
type docsSettings struct {
	Private bool `json:"private"`
}

// newBaseSettings is JSON text: the repository passes values to the driver as they are, which takes no maps
func newBaseSettings() string {
	out, _ := json.Marshal(map[string]any{settingDocs: docsSettings{Private: true}})
	return string(out)
}

// featureSettings is one feature's key of base_api.settings
type featureSettings struct {
	Enabled   bool       `json:"enabled"`
	EnabledBy string     `json:"enabled_by,omitempty"`
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
}

// baseSettings is every feature's settings of one base, with defaults for what is missing
type baseSettings struct {
	BaseManagement featureSettings `json:"base_management"`
	UserManagement featureSettings `json:"user_management"`
	Docs           docsSettings    `json:"docs"`
}

// parseBaseSettings reads base_api.settings. Unreadable settings count as "everything off" and private docs.
func parseBaseSettings(raw []byte) baseSettings {
	var s baseSettings
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return baseSettings{Docs: docsSettings{Private: true}}
		}
	}
	return s
}

func (s baseSettings) enabled(feature string) bool {
	switch feature {
	case featureBaseManagement:
		return s.BaseManagement.Enabled
	case featureUserManagement:
		return s.UserManagement.Enabled
	}
	return false
}

// UpdateSettings applies the settings in the request, one feature at a time and in one statement per feature
// (settings || jsonb_build_object(key, value)), so features saved together never overwrite each other.
func (s *baseAPIService) UpdateSettings(ctx context.Context, schemaName, baseID, userID string, req dto.UpdateBaseAPISettingsRequest) (dto.BaseAPIResponse, error) {
	row, found, err := s.find(schemaName, baseID)
	if err != nil {
		return dto.BaseAPIResponse{}, err
	}
	if !found || !row.Enabled {
		return dto.BaseAPIResponse{}, errBaseAPINotEnabled
	}
	if req.BaseManagement != nil && req.BaseManagement.Enabled != nil {
		if err := s.setFeature(ctx, schemaName, baseID, userID, featureBaseManagement, *req.BaseManagement.Enabled); err != nil {
			return dto.BaseAPIResponse{}, err
		}
	}
	if req.UserManagement != nil && req.UserManagement.Enabled != nil {
		if err := s.setFeature(ctx, schemaName, baseID, userID, featureUserManagement, *req.UserManagement.Enabled); err != nil {
			return dto.BaseAPIResponse{}, err
		}
	}
	if req.Docs != nil && req.Docs.Private != nil {
		if err := s.saveSetting(ctx, schemaName, baseID, settingDocs, docsSettings{Private: *req.Docs.Private}); err != nil {
			return dto.BaseAPIResponse{}, err
		}
	}
	return s.Get(ctx, schemaName, baseID)
}

func (s *baseAPIService) setFeature(ctx context.Context, schemaName, baseID, userID, feature string, on bool) error {
	value := featureSettings{Enabled: on}
	if on {
		// For base management, the user who turns it on is the actor of every schema write made through the API
		now := time.Now().UTC()
		value.EnabledBy, value.EnabledAt = userID, &now
	}
	return s.saveSetting(ctx, schemaName, baseID, feature, value)
}

// saveSetting replaces one key of base_api.settings
func (s *baseAPIService) saveSetting(ctx context.Context, schemaName, baseID, feature string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := s.repo.DB.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s.base_api SET settings = settings || jsonb_build_object($1::text, $2::jsonb), last_modified_time = now()
		 WHERE base_id::text = $3`, pq.QuoteIdentifier(schemaName)), feature, string(encoded), baseID); err != nil {
		return fmt.Errorf("update base API settings: %w", err)
	}
	// The per-base spec lists a feature's paths only while it is on: rebuild it on the next request
	if _, err := s.repo.DB.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s.base_api SET schema_version = schema_version + 1 WHERE base_id::text = $1`, pq.QuoteIdentifier(schemaName)), baseID); err != nil {
		return fmt.Errorf("bump schema version: %w", err)
	}
	return nil
}

// settings reads base_api.settings of a base
func (s *baseAPIService) settings(ctx context.Context, schemaName, baseID string) baseSettings {
	if s.repo == nil || s.repo.DB == nil {
		// No raw connection (a repository without one, as in unit tests): the defaults, everything off
		return baseSettings{}
	}
	var raw []byte
	err := s.repo.DB.QueryRow(fmt.Sprintf(`SELECT settings::text FROM %s.base_api WHERE base_id::text = $1`,
		pq.QuoteIdentifier(schemaName)), baseID).Scan(&raw)
	if err != nil {
		return baseSettings{}
	}
	return parseBaseSettings(raw)
}

// namedSettings is the answer for s, with the current names of the users who turned the features on
func (s *baseAPIService) namedSettings(schemaName string, set baseSettings) *dto.BaseAPISettings {
	out := toSettingsResponse(set)
	out.BaseManagement.EnabledByName = s.userName(schemaName, out.BaseManagement.EnabledBy)
	if out.UserManagement.EnabledBy == out.BaseManagement.EnabledBy {
		out.UserManagement.EnabledByName = out.BaseManagement.EnabledByName
	} else {
		out.UserManagement.EnabledByName = s.userName(schemaName, out.UserManagement.EnabledBy)
	}
	return out
}

// userName is a SereniBase user's current name. It is only shown, so a failed lookup leaves it empty.
func (s *baseAPIService) userName(schemaName, userID string) string {
	if userID == "" || s.repo == nil || s.repo.DB == nil {
		return ""
	}
	var name string
	if err := s.repo.DB.QueryRow("SELECT "+UserNameSQL(pq.QuoteIdentifier(schemaName), "$1::text"), userID).Scan(&name); err != nil {
		logger.Get().Warn().Err(err).Msg("could not read the name of the user who turned on a base API feature")
		return ""
	}
	return name
}

// UserNameSQL is an SQL expression for the current name of the SereniBase user whose ID is idExpr: the display
// name, else first and last name, else the email, or ” when there is no such user. Only IDs are stored, so a
// renamed user shows under the new name everywhere. quotedSchema and idExpr are SQL, never user input.
func UserNameSQL(quotedSchema, idExpr string) string {
	return fmt.Sprintf(`COALESCE((SELECT COALESCE(NULLIF(btrim(u.display_name), ''),
		NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.email)
		FROM %s.users u WHERE u.id::text = %s LIMIT 1), '')`, quotedSchema, idExpr)
}

func toSettingsResponse(s baseSettings) *dto.BaseAPISettings {
	return &dto.BaseAPISettings{BaseManagement: dto.BaseManagementSettings{
		Enabled: s.BaseManagement.Enabled, EnabledBy: s.BaseManagement.EnabledBy, EnabledAt: s.BaseManagement.EnabledAt,
	}, UserManagement: dto.UserManagementSettings{
		Enabled: s.UserManagement.Enabled, EnabledBy: s.UserManagement.EnabledBy, EnabledAt: s.UserManagement.EnabledAt,
	}, Docs: dto.BaseDocsSettings{Private: s.Docs.Private}}
}

// errBaseAPINotEnabled: settings exist only once the base's API has been turned on
var errBaseAPINotEnabled = app_errors.InvalidPayload
