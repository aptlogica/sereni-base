// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"fmt"
	"sync"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Deleting a workspace or a base never waits for sereni-auth. Triggers (tenant.BaseAuthAppDeletion) mark the
// workspace's realm "deleting" and queue each deleted base's application; this clean-up then deletes them in
// sereni-auth. A call that fails stays and is tried again: at start, after the next delete, and every
// cleanupEvery.

// cleanupEvery is how often failed clean-ups are tried again
const cleanupEvery = 10 * time.Minute

type cleanupState struct {
	mu   *sync.Mutex // one pass at a time
	kick chan struct{}
}

func newCleanupState() cleanupState {
	return cleanupState{mu: &sync.Mutex{}, kick: make(chan struct{}, 1)}
}

// KickCleanup asks RunCleanup for a pass now, e.g. after a delete; it never waits
func (s *service) KickCleanup() {
	select {
	case s.cleanup.kick <- struct{}{}:
	default: // a pass is already asked for
	}
}

// RunCleanup runs a pass at once, then on every KickCleanup and every cleanupEvery, until ctx ends
func (s *service) RunCleanup(ctx context.Context, schemaName string) {
	tick := time.NewTicker(cleanupEvery)
	defer tick.Stop()
	for {
		if err := s.CleanupDeleted(ctx, schemaName); err != nil {
			logger.Get().Error().Err(err).Msg("could not clean up app login of deleted workspaces and bases")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.cleanup.kick:
		}
	}
}

// CleanupDeleted deletes in sereni-auth the realms of deleted workspaces, then the applications of deleted
// bases. A realm or application sereni-auth no longer has counts as deleted.
func (s *service) CleanupDeleted(ctx context.Context, schemaName string) error {
	if s.auth == nil || !s.auth.Configured() {
		return nil // nothing was ever made in sereni-auth
	}
	if s.cleanup.mu != nil {
		s.cleanup.mu.Lock()
		defer s.cleanup.mu.Unlock()
	}
	st := newStore(s.db, schemaName)
	if err := s.deleteRealms(ctx, st); err != nil {
		return err
	}
	return s.deleteApplications(ctx, st)
}

func (s *service) deleteRealms(ctx context.Context, st *store) error {
	type realm struct{ workspaceID, publicID string }
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT workspace_id, public_id FROM %s WHERE status = '%s' ORDER BY last_modified_time`,
		st.t("workspace_auth_realm"), tenant.AppAuthStatusDeleting))
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to list realms to delete")
	}
	var realms []realm
	for rows.Next() {
		var r realm
		if err := rows.Scan(&r.workspaceID, &r.publicID); err != nil {
			_ = rows.Close()
			return app_errors.LogDatabaseError(err, "failed to read a realm to delete")
		}
		realms = append(realms, r)
	}
	_ = rows.Close()

	for _, r := range realms {
		err := s.auth.DeleteRealm(ctx, r.publicID)
		if err == nil || sereniauth.IsCode(err, sereniauth.CodeRealmNotFound) || sereniauth.IsCode(err, sereniauth.CodeRealmPendingDeletion) {
			if err := st.setRealmStatus(ctx, r.workspaceID, tenant.AppAuthStatusDeleted, "", ""); err != nil {
				return err
			}
			continue
		}
		logger.Get().Error().Err(err).Str("realm", r.publicID).Msg("could not delete the realm of a deleted workspace")
		if _, dbErr := s.db.ExecContext(ctx, fmt.Sprintf(
			`UPDATE %s SET last_error = $2, last_modified_time = now() WHERE workspace_id = $1`,
			st.t("workspace_auth_realm")), r.workspaceID, describe(err)); dbErr != nil {
			return app_errors.LogDatabaseError(dbErr, "failed to save why a realm was not deleted")
		}
	}
	return nil
}

func (s *service) deleteApplications(ctx context.Context, st *store) error {
	type app struct{ realm, clientID, realmStatus string }
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT d.realm, d.client_id, COALESCE(r.status, '') FROM %s d
		 LEFT JOIN %s r ON r.public_id = d.realm
		 ORDER BY d.created_time`, st.t("base_auth_app_deletion"), st.t("workspace_auth_realm")))
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to list applications to delete")
	}
	var apps []app
	for rows.Next() {
		var a app
		if err := rows.Scan(&a.realm, &a.clientID, &a.realmStatus); err != nil {
			_ = rows.Close()
			return app_errors.LogDatabaseError(err, "failed to read an application to delete")
		}
		apps = append(apps, a)
	}
	_ = rows.Close()

	for _, a := range apps {
		// A realm being deleted takes its applications with it
		gone := a.realmStatus == tenant.AppAuthStatusDeleting || a.realmStatus == tenant.AppAuthStatusDeleted
		if !gone {
			err := s.auth.DeleteApplication(ctx, a.realm, a.clientID)
			gone = err == nil || sereniauth.IsCode(err, sereniauth.CodeApplicationNotFound) || sereniauth.IsCode(err, sereniauth.CodeRealmNotFound)
			if !gone {
				logger.Get().Error().Err(err).Str("client_id", a.clientID).Msg("could not delete the application of a deleted base")
				if _, dbErr := s.db.ExecContext(ctx, fmt.Sprintf(
					`UPDATE %s SET attempts = attempts + 1, last_error = $3 WHERE realm = $1 AND client_id = $2`,
					st.t("base_auth_app_deletion")), a.realm, a.clientID, describe(err)); dbErr != nil {
					return app_errors.LogDatabaseError(dbErr, "failed to save why an application was not deleted")
				}
				continue
			}
		}
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
			`DELETE FROM %s WHERE realm = $1 AND client_id = $2`, st.t("base_auth_app_deletion")), a.realm, a.clientID); err != nil {
			return app_errors.LogDatabaseError(err, "failed to take a deleted application off the queue")
		}
	}
	return nil
}
