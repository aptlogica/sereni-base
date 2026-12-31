// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/gin-gonic/gin"
)

// schemaLockWait is how long a schema write waits for another one on the same base before answering 503
const schemaLockWait = 30 * time.Second

// dbLockPoll is how often a waiting schema write tries the Postgres lock again
const dbLockPoll = 200 * time.Millisecond

// schemaLockKeyPrefix names the Postgres advisory lock of a base's schema writes: the lock key is
// hashtextextended(prefix || base ID, 0), so it can't collide with other advisory locks of the app by accident
const schemaLockKeyPrefix = "sereni:schema-write:"

// SchemaServices are the app services the base management routes call. They are the same services the
// dashboard uses, so every rule the app enforces applies here too.
type SchemaServices struct {
	Tables      interfaces.TableManagementService
	Constraints interfaces.TableConstraintService
	PrimaryKeys interfaces.PrimaryKeyService
}

// WithSchemaServices turns on the base management routes
func (a *API) WithSchemaServices(s SchemaServices) *API {
	a.schemaSvc = &s
	a.refresher = newCacheRefresher(a)
	return a
}

// StartBackground starts the cache refresh worker and sweep; they stop with ctx
func (a *API) StartBackground(ctx context.Context) {
	if a.refresher != nil {
		go a.refresher.run(ctx)
	}
}

// ---- Locks: one schema write per base at a time ----

type schemaLocks struct {
	mu    sync.Mutex
	byKey map[string]chan struct{}
}

func (l *schemaLocks) chanFor(key string) chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byKey == nil {
		l.byKey = map[string]chan struct{}{}
	}
	ch, ok := l.byKey[key]
	if !ok {
		ch = make(chan struct{}, 1)
		l.byKey[key] = ch
	}
	return ch
}

// acquire waits up to wait for the base's lock; the returned func releases it
func (l *schemaLocks) acquire(ctx context.Context, key string, wait time.Duration) (func(), bool) {
	ch := l.chanFor(key)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}

// acquireDBLock takes the base's schema lock in Postgres, so schema writes on one base never run at the same
// time on two server instances. It is a transaction-level advisory lock: Postgres releases it when the
// transaction ends, also when the connection drops, so a lock is never left behind. A waiting request holds
// no connection between tries; only the holder keeps one, for the length of its request. ok is false when
// wait ran out (or the request ended) before the lock was free.
func (a *API) acquireDBLock(ctx context.Context, baseID string, wait time.Duration) (release func(), ok bool, err error) {
	deadline := time.Now().Add(wait)
	for {
		tx, err := a.db.Begin()
		if err != nil {
			return nil, false, err
		}
		var got bool
		if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))`,
			schemaLockKeyPrefix+baseID).Scan(&got); err != nil {
			_ = tx.Rollback()
			return nil, false, err
		}
		if got {
			return func() { _ = tx.Rollback() }, true, nil
		}
		_ = tx.Rollback()
		if !time.Now().Before(deadline) {
			return nil, false, nil
		}
		timer := time.NewTimer(dbLockPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, false, nil
		case <-timer.C:
		}
	}
}

// ---- Middleware ----

// schemaWrite guards every base management write route: the server-wide kill switch, the per-base switch,
// and a per-base lock so two schema changes never interleave. After a successful write it queues a cache
// refresh.
//
// requireSchemaAccess runs before it: only a secret key or a signed-in user that may change the schema gets here.
func (a *API) schemaWrite() []gin.HandlerFunc {
	return []gin.HandlerFunc{a.schemaWritesSwitch(), a.requireFeature(featureBaseManagement), a.lockSchema()}
}

// WithSchemaWritesDisabled sets the server-wide kill switch (PUBLIC_API_SCHEMA_WRITES_DISABLED): while it is
// on, every base management write answers 403 feature_disabled, whatever each base's own setting says.
// Reads are not affected. It can be called at any time; the next request sees the new value.
func (a *API) WithSchemaWritesDisabled(disabled bool) *API {
	a.schemaWritesOff.Store(disabled)
	return a
}

// schemaWritesSwitch answers 403 feature_disabled while the kill switch is on; it is read on every request
func (a *API) schemaWritesSwitch() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.schemaWritesOff.Load() {
			respondError(c, NewError(CodeFeatureDisabled,
				"Schema changes through the API are turned off on this server for now. Try again later."))
			return
		}
		c.Next()
	}
}

var featureOffMessages = map[string]string{
	featureBaseManagement: "Base management is off for this base. Turn it on in the Developer settings.",
	featureUserManagement: "User management is off for this base. Turn it on in the Developer settings.",
}

// requireFeature answers 403 feature_disabled while the feature is off for the base
func (a *API) requireFeature(feature string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !currentBase(c).Settings.enabled(feature) {
			respondError(c, NewError(CodeFeatureDisabled, featureOffMessages[feature]))
			return
		}
		c.Next()
	}
}

// lockSchema runs one schema write per base at a time. The in-process lock comes first (inside one server it
// costs no database round trip), then the Postgres lock, which holds across server instances. Both share
// the one schemaLockWait: a request that can't get both in time answers 503 with Retry-After.
func (a *API) lockSchema() gin.HandlerFunc {
	busy := func(c *gin.Context) {
		c.Header("Retry-After", "5")
		respondError(c, NewError(CodeUnavailable, "Another schema change on this base is still running. Try again shortly."))
	}
	return func(c *gin.Context) {
		base := currentBase(c)
		ctx := c.Request.Context()
		start := time.Now()
		release, ok := a.locks.acquire(ctx, base.ID, schemaLockWait)
		if !ok {
			busy(c)
			return
		}
		defer release()
		dbRelease, ok, err := a.acquireDBLock(ctx, base.ID, schemaLockWait-time.Since(start))
		if err != nil {
			logger.Get().Error().Err(err).Str("base_id", base.ID).Msg("could not take the schema lock in Postgres")
			busy(c)
			return
		}
		if !ok {
			busy(c)
			return
		}
		defer dbRelease()
		c.Next()
		if !c.IsAborted() && c.Writer.Status() < http.StatusBadRequest && a.refresher != nil {
			a.refresher.enqueue(base)
		}
	}
}

// actor is the user schema writes are made in the name of: the user who turned base management on, or the
// base owner when that user has left the base or was deleted
func (a *API) actor(ctx context.Context, base baseRef) string {
	enabledBy := base.Settings.BaseManagement.EnabledBy
	if enabledBy != "" && a.userIsActive(base, enabledBy) {
		return enabledBy
	}
	logger.Get().Warn().Str("base_id", base.ID).Str("enabled_by", enabledBy).Str("owner", base.Owner).
		Msg("base management actor is gone; schema write falls back to the base owner")
	return base.Owner
}

func (a *API) userIsActive(base baseRef, userID string) bool {
	var one int
	err := a.db.QueryRow(fmt.Sprintf(
		`SELECT 1 FROM %[1]s.users u WHERE u.id::text = $1 AND COALESCE(u.is_deleted, false) = false
		   AND EXISTS (SELECT 1 FROM %[1]s.workspace_members m WHERE m.user_id::text = $1 AND m.workspace_id::text = $2)`,
		a.schemaIdent()), userID, base.WorkspaceID).Scan(&one)
	return err == nil
}

// guardedError turns an error of the app's services into an API error that says what is wrong; errors
// that are not recognised are returned as they are (and become internal_error)
func guardedError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*Error); ok {
		return err
	}
	// A schema change that hit its lock or statement time limit: nothing changed, trying again works
	if errors.Is(err, app_errors.SchemaChangeTimedOut) || app_errors.IsSchemaChangeTimeout(err) {
		return NewError(CodeUnavailable,
			"The table is busy, or too large to change within the time limit. Nothing was changed. Try again shortly.")
	}
	if stopped := stoppedWriteError(err); stopped != nil {
		return stopped
	}
	if m := userMessage(err); m != cantSaveMessage {
		return NewError(CodeValidationFailed, m)
	}
	return err
}

// schemaTableOut is a table as base management returns it
type schemaTableOut struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	BaseID      string `json:"base_id"`
}

func schemaTableOf(base baseRef, m dto.ModelResponse) schemaTableOut {
	return schemaTableOut{
		ID: EncodeUUID(PrefixTable, m.ID.String()), Name: m.Title, Description: m.Description,
		BaseID: EncodeUUID(PrefixBase, base.ID),
	}
}
