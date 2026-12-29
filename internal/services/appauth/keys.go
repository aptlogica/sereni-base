// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/google/uuid"
)

// API keys of a base (Developer › API keys). A key belongs to one base and never works on another.
//   pk_live_… public key: for apps; every request is checked against the access rules. Kept whole, it is not a
//             secret.
//   sk_live_… secret key: for servers; skips access rules. Only its SHA-256 is kept; the full key is shown once.
// Keys reuse the api_tokens table (tenant.APIToken).

const (
	KeyKindPublic = "public"
	KeyKindSecret = "secret"
	// ScopeSchemaWrite lets a secret key create, change and delete tables and fields
	ScopeSchemaWrite = "schema:write"
	// ScopeUsersManage lets a secret key list the base's app users, set their roles and block them
	ScopeUsersManage = "users:manage"
	keyRandomBytes   = 16
	keyPrefixShown   = 12 // characters of a key shown in lists, e.g. sk_live_51c0
	maxKeyName       = 80
)

var allowedKeyExpiry = map[int]bool{0: true, 30: true, 90: true, 365: true}

func kindCode(kind string) string {
	if kind == KeyKindPublic {
		return "pk"
	}
	return "sk"
}

// NewKey returns a new key of a kind and its SHA-256
func NewKey(kind string) (key, hash string, err error) {
	b := make([]byte, keyRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("failed to read random bytes: %w", err)
	}
	key = kindCode(kind) + "_live_" + hex.EncodeToString(b)
	return key, HashKey(key), nil
}

// HashKey is how a key is stored and looked up
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// keyColumns are the columns scanKey reads. The last one is the creator's name as it is now.
func keyColumns(st *store) string {
	return keyFields + ", " + platform.UserNameSQL(st.schema, st.t("api_tokens")+".user_id")
}

const keyFields = `id::text, name, COALESCE(kind, 'sk'), prefix, COALESCE(public_value, ''), COALESCE(scopes, ''),
	COALESCE(status, 'active'), created_time, last_used_at, COALESCE(usage_count, 0), expires_at, revoked_at,
	COALESCE(user_id, '')`

func scanKey(scan func(dest ...any) error) (dto.APIKey, error) {
	var k dto.APIKey
	var kind, prefix, value, scopes, status string
	var lastUsed, expires, revoked sql.NullTime
	var created time.Time
	if err := scan(&k.ID, &k.Name, &kind, &prefix, &value, &scopes, &status, &created, &lastUsed, &k.UsageCount,
		&expires, &revoked, &k.CreatedBy, &k.CreatedByName); err != nil {
		return k, err
	}
	k.Kind = KeyKindSecret
	if kind == "pk" {
		k.Kind = KeyKindPublic
		k.Value = value
	}
	k.Prefix = prefix
	k.SchemaWrite = strings.Contains(scopes, ScopeSchemaWrite)
	k.UsersManage = strings.Contains(scopes, ScopeUsersManage)
	k.CreatedAt = created
	if lastUsed.Valid {
		k.LastUsedAt = &lastUsed.Time
	}
	if expires.Valid {
		k.ExpiresAt = &expires.Time
	}
	if revoked.Valid {
		k.RevokedAt = &revoked.Time
	}
	k.Status = "active"
	switch {
	case status == "revoked" || revoked.Valid:
		k.Status = "revoked"
	case expires.Valid && expires.Time.Before(time.Now()):
		k.Status = "expired"
	}
	return k, nil
}

func (s *service) ListKeys(ctx context.Context, schemaName, baseID string) ([]dto.APIKey, error) {
	st := newStore(s.db, schemaName)
	if _, err := st.base(ctx, baseID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT %s FROM %s WHERE base_id = $1 AND kind IS NOT NULL ORDER BY created_time DESC`, keyColumns(st), st.t("api_tokens")), baseID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list API keys")
	}
	defer rows.Close()
	out := []dto.APIKey{}
	for rows.Next() {
		k, err := scanKey(rows.Scan)
		if err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read API key")
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *service) CreateKey(ctx context.Context, schemaName, baseID, userID string, req dto.CreateAPIKeyRequest) (dto.CreatedAPIKey, error) {
	req.Name = strings.TrimSpace(req.Name)
	switch {
	case req.Name == "" || len(req.Name) > maxKeyName:
		return dto.CreatedAPIKey{}, refused(http.StatusBadRequest, "invalid_key_name", fmt.Sprintf("Give the key a name of 1 to %d characters.", maxKeyName))
	case req.Kind != KeyKindPublic && req.Kind != KeyKindSecret:
		return dto.CreatedAPIKey{}, refused(http.StatusBadRequest, "invalid_key_kind", "The key type is public or secret.")
	case !allowedKeyExpiry[req.ExpiresInDays]:
		return dto.CreatedAPIKey{}, refused(http.StatusBadRequest, "invalid_key_expiry", "A key expires in 30, 90 or 365 days, or never (0).")
	case req.SchemaWrite && req.Kind != KeyKindSecret:
		return dto.CreatedAPIKey{}, refused(http.StatusBadRequest, "schema_write_needs_secret_key", "Only a secret key can make schema changes.")
	case req.UsersManage && req.Kind != KeyKindSecret:
		return dto.CreatedAPIKey{}, refused(http.StatusBadRequest, "users_manage_needs_secret_key", "Only a secret key can manage app users.")
	}
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.CreatedAPIKey{}, err
	}
	return s.insertKey(ctx, st, base, userID, req)
}

func (s *service) insertKey(ctx context.Context, st *store, base baseRow, userID string, req dto.CreateAPIKeyRequest) (dto.CreatedAPIKey, error) {
	key, hash, err := NewKey(req.Kind)
	if err != nil {
		return dto.CreatedAPIKey{}, err
	}
	var expires any
	if req.ExpiresInDays > 0 {
		expires = time.Now().UTC().AddDate(0, 0, req.ExpiresInDays)
	}
	var scopes []string
	if req.SchemaWrite {
		scopes = append(scopes, ScopeSchemaWrite)
	}
	if req.UsersManage {
		scopes = append(scopes, ScopeUsersManage)
	}
	publicValue := ""
	if req.Kind == KeyKindPublic {
		publicValue = key
	}
	id := uuid.NewString()
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (id, user_id, workspace_id, base_id, name, token_hash, prefix, scopes, status, expires_at, kind, public_value)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), 'active', $9, $10, NULLIF($11, ''))`, st.t("api_tokens")),
		id, userID, base.WorkspaceID, base.ID, req.Name, hash, key[:keyPrefixShown], strings.Join(scopes, " "), expires, kindCode(req.Kind), publicValue)
	if err != nil {
		return dto.CreatedAPIKey{}, app_errors.LogDatabaseError(err, "failed to create API key")
	}
	k, err := scanKey(s.db.QueryRow(fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1`, keyColumns(st), st.t("api_tokens")), id).Scan)
	if err != nil {
		return dto.CreatedAPIKey{}, app_errors.LogDatabaseError(err, "failed to read new API key")
	}
	return dto.CreatedAPIKey{Key: k, Secret: key}, nil
}

func (s *service) RevokeKey(ctx context.Context, schemaName, baseID, keyID, userID string) (dto.APIKey, error) {
	st := newStore(s.db, schemaName)
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET status = 'revoked', revoked_at = COALESCE(revoked_at, now()), revoked_by = COALESCE(revoked_by, NULLIF($3, '')),
		   last_modified_time = now()
		 WHERE id = $1 AND base_id = $2 AND kind IS NOT NULL`, st.t("api_tokens")), keyID, baseID, userID)
	if err != nil {
		return dto.APIKey{}, app_errors.LogDatabaseError(err, "failed to revoke API key")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return dto.APIKey{}, refused(http.StatusNotFound, "key_not_found", "No such key on this base.")
	}
	k, err := scanKey(s.db.QueryRow(fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1`, keyColumns(st), st.t("api_tokens")), keyID).Scan)
	if err != nil {
		return dto.APIKey{}, app_errors.LogDatabaseError(err, "failed to read API key")
	}
	return k, nil
}

// ResolveKey finds an active, unexpired key by its full value, for the request check. found is false for an
// unknown, revoked or expired key.
func (s *service) ResolveKey(ctx context.Context, schemaName, key string) (dto.ResolvedKey, bool, error) {
	if !strings.HasPrefix(key, "pk_") && !strings.HasPrefix(key, "sk_") {
		return dto.ResolvedKey{}, false, nil
	}
	st := newStore(s.db, schemaName)
	var r dto.ResolvedKey
	var kind, scopes string
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT id::text, base_id, COALESCE(kind, ''), COALESCE(scopes, '') FROM %s
		 WHERE token_hash = $1 AND kind IS NOT NULL AND COALESCE(status, 'active') = 'active' AND revoked_at IS NULL
		   AND (expires_at IS NULL OR expires_at > now())`, st.t("api_tokens")), HashKey(key)).
		Scan(&r.KeyID, &r.BaseID, &kind, &scopes)
	if errors.Is(err, sql.ErrNoRows) {
		return dto.ResolvedKey{}, false, nil
	}
	if err != nil {
		return dto.ResolvedKey{}, false, app_errors.LogDatabaseError(err, "failed to look up API key")
	}
	r.Kind = KeyKindSecret
	if kind == "pk" {
		r.Kind = KeyKindPublic
	}
	r.SchemaWrite = strings.Contains(scopes, ScopeSchemaWrite)
	r.UsersManage = strings.Contains(scopes, ScopeUsersManage)
	return r, true, nil
}

// keyCounts counts a base's active public and secret keys, and returns one active public key for the snippet
func (st *store) keyCounts(ctx context.Context, baseID string) (public, secret int, publicValue string) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT kind, COALESCE(public_value, '') FROM %s
		 WHERE base_id = $1 AND kind IS NOT NULL AND COALESCE(status, 'active') = 'active' AND revoked_at IS NULL
		   AND (expires_at IS NULL OR expires_at > now())
		 ORDER BY created_time`, st.t("api_tokens")), baseID)
	if err != nil {
		return 0, 0, ""
	}
	defer rows.Close()
	for rows.Next() {
		var kind, value string
		if rows.Scan(&kind, &value) != nil {
			continue
		}
		if kind == "pk" {
			public++
			if publicValue == "" {
				publicValue = value
			}
		} else {
			secret++
		}
	}
	return public, secret, publicValue
}
