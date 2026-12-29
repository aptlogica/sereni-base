// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App access for owners: a user's apps, how many users a stricter setting would lock out, and the job that
// gives every current user access before switching.

const (
	accessJobRunning = "running"
	accessJobDone    = "done"
	accessJobFailed  = "failed"

	// accessLookups is how many users' roles are read or changed at once
	accessLookups = 5
	// maxImpactUsers bounds the count of a stricter setting: past it, the numbers are "at least"
	maxImpactUsers = 2000
	usersPage      = 100
)

// workspaceApp is a base of the workspace whose app (application) is on
type workspaceApp struct {
	BaseID, Title, ClientID string
}

func (st *store) workspaceApps(ctx context.Context, workspaceID string) ([]workspaceApp, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT a.base_id, b.title, a.client_id FROM %s a JOIN %s b ON b.id::text = a.base_id
		 WHERE a.workspace_id = $1 AND a.status = '%s' AND COALESCE(b.status, 'active') = 'active'
		 ORDER BY b.title, a.base_id`, st.t("base_auth_app"), st.t("bases"), tenant.AppAuthStatusOn), workspaceID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list the workspace's apps")
	}
	defer rows.Close()
	var out []workspaceApp
	for rows.Next() {
		var a workspaceApp
		if err := rows.Scan(&a.BaseID, &a.Title, &a.ClientID); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read an app of the workspace")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// accessState reads the setting and the last access job
func (st *store) accessState(ctx context.Context, workspaceID string) (string, *dto.AppAccessJob, error) {
	var setting string
	var state, target, jobErr sql.NullString
	var users int
	var at *time.Time
	err := st.db.QueryRow(fmt.Sprintf(
		`SELECT app_access, access_job_state, access_job_target, access_job_users, access_job_error, access_job_at
		 FROM %s WHERE workspace_id = $1`, st.t("workspace_auth_settings")), workspaceID).
		Scan(&setting, &state, &target, &users, &jobErr, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return AppAccessEveryApp, nil, nil
	}
	if err != nil {
		return "", nil, app_errors.LogDatabaseError(err, "failed to read the app access setting")
	}
	if !validAppAccess(setting) {
		setting = AppAccessEveryApp
	}
	if !state.Valid {
		return setting, nil, nil
	}
	return setting, &dto.AppAccessJob{State: state.String, Target: target.String, Users: users, Error: jobErr.String, At: at}, nil
}

func (st *store) setAppAccess(ctx context.Context, workspaceID, value string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, app_access) VALUES ($1, $2)
		 ON CONFLICT (workspace_id) DO UPDATE SET app_access = EXCLUDED.app_access, last_modified_time = now()`,
		st.t("workspace_auth_settings")), workspaceID, value)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save the app access setting")
	}
	return nil
}

// setAccessJob saves the job's progress; the state and target given replace the old ones
func (st *store) setAccessJob(ctx context.Context, workspaceID, state, target string, users int, jobErr string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET access_job_state = $2, access_job_target = $3, access_job_users = $4,
		   access_job_error = NULLIF($5, ''), access_job_at = now(), last_modified_time = now()
		 WHERE workspace_id = $1`, st.t("workspace_auth_settings")), workspaceID, state, target, users, jobErr)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save the app access job")
	}
	return nil
}

// changeAppAccess switches the setting. A stricter value with giveCurrent starts the job, which switches when
// every current user has access; anything else switches at once.
func (s *service) changeAppAccess(ctx context.Context, st *store, workspaceID, current, target string, giveCurrent bool) error {
	if !giveCurrent || strictness(target) <= strictness(current) {
		return st.setAppAccess(ctx, workspaceID, target)
	}
	if err := st.setAccessJob(ctx, workspaceID, accessJobRunning, target, 0, ""); err != nil {
		return err
	}
	go s.runAccessJob(context.WithoutCancel(ctx), st, workspaceID, target)
	return nil
}

// ResumeAccessJobs starts again the jobs a restart stopped. Users who have access already are skipped.
func (s *service) ResumeAccessJobs(ctx context.Context, schemaName string) {
	if s.auth == nil || !s.auth.Configured() {
		return
	}
	st := newStore(s.db, schemaName)
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT workspace_id, COALESCE(access_job_target, '') FROM %s WHERE access_job_state = $1`,
		st.t("workspace_auth_settings")), accessJobRunning)
	if err != nil {
		logger.Get().Error().Err(err).Msg("could not list the app access jobs to resume")
		return
	}
	var jobs [][2]string
	for rows.Next() {
		var j [2]string
		if rows.Scan(&j[0], &j[1]) == nil && validAppAccess(j[1]) {
			jobs = append(jobs, j)
		}
	}
	_ = rows.Close()
	for _, j := range jobs {
		go s.runAccessJob(context.WithoutCancel(ctx), st, j[0], j[1])
	}
}

// runAccessJob gives every user of the workspace access to every app that is on, then switches App access to
// target. A failure stops it with the reason saved; it can be started again.
func (s *service) runAccessJob(ctx context.Context, st *store, workspaceID, target string) {
	log := logger.Get().With().Str("workspace_id", workspaceID).Logger()
	handled, err := s.giveEveryoneAccess(ctx, st, workspaceID, func(n int) {
		_ = st.setAccessJob(ctx, workspaceID, accessJobRunning, target, n, "")
	})
	if err != nil {
		log.Error().Err(err).Msg("app access job failed")
		_ = st.setAccessJob(ctx, workspaceID, accessJobFailed, target, handled, describe(err))
		return
	}
	if err := st.setAppAccess(ctx, workspaceID, target); err != nil {
		_ = st.setAccessJob(ctx, workspaceID, accessJobFailed, target, handled, "The setting could not be saved.")
		return
	}
	_ = st.setAccessJob(ctx, workspaceID, accessJobDone, target, handled, "")
	log.Info().Int("users", handled).Str("app_access", target).Msg("app access job done")
}

func (s *service) giveEveryoneAccess(ctx context.Context, st *store, workspaceID string, progress func(int)) (int, error) {
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return 0, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	for _, a := range apps {
		if err := s.ensureAccessRole(ctx, realm, a.ClientID); err != nil {
			return 0, err
		}
	}
	handled := 0
	err = s.eachUser(ctx, realm, 0, func(users []sereniauth.User) error {
		err := forEach(users, func(u sereniauth.User) error {
			held, err := s.auth.GetUserRoles(ctx, realm, u.ID)
			if sereniauth.IsCode(err, sereniauth.CodeUserNotFound) {
				return nil // deleted since the page was read
			}
			if err != nil {
				return err
			}
			for _, a := range apps {
				if _, access := splitAccess(held.ApplicationRoles[a.ClientID]); !access {
					if err := s.giveAccess(ctx, realm, a.ClientID, u.ID); err != nil && !sereniauth.IsCode(err, sereniauth.CodeUserNotFound) {
						return err
					}
				}
			}
			return nil
		})
		handled += len(users)
		progress(handled)
		return err
	})
	return handled, err
}

// eachUser calls fn with every page of the realm's users; limit > 0 stops after that many
func (s *service) eachUser(ctx context.Context, realm string, limit int, fn func([]sereniauth.User) error) error {
	seen := 0
	for page := 1; ; page++ {
		res, err := s.auth.ListUsers(ctx, realm, sereniauth.UserQuery{Page: page, PageSize: usersPage})
		if err != nil {
			return err
		}
		if err := fn(res.Items); err != nil {
			return err
		}
		seen += len(res.Items)
		if !res.HasMore || len(res.Items) == 0 || (limit > 0 && seen >= limit) {
			return nil
		}
	}
}

// forEach runs fn for every user, a few at a time, and returns the first error
func forEach(users []sereniauth.User, fn func(sereniauth.User) error) error {
	slots := make(chan struct{}, accessLookups)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for _, u := range users {
		wg.Add(1)
		go func(u sereniauth.User) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := fn(u); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}(u)
	}
	wg.Wait()
	return first
}

// AppAccessImpact counts who would lose access to each app with a stricter value. It reads at most
// maxImpactUsers users; past that, the counts are "at least".
func (s *service) AppAccessImpact(ctx context.Context, schemaName, workspaceID, value string) (dto.AppAccessImpact, error) {
	if !validAppAccess(value) {
		return dto.AppAccessImpact{}, refused(http.StatusBadRequest, "invalid_app_access", "App access is every_app, with_role or chosen.")
	}
	st := newStore(s.db, schemaName)
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return dto.AppAccessImpact{}, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return dto.AppAccessImpact{}, err
	}
	out := dto.AppAccessImpact{Value: value, Apps: make([]dto.AppAccessAppCount, len(apps))}
	for i, a := range apps {
		out.Apps[i] = dto.AppAccessAppCount{BaseID: a.BaseID, Title: a.Title}
	}
	if value == AppAccessEveryApp || len(apps) == 0 {
		return out, nil
	}
	var mu sync.Mutex
	err = s.eachUser(ctx, realm, maxImpactUsers, func(users []sereniauth.User) error {
		return forEach(users, func(u sereniauth.User) error {
			held, err := s.auth.GetUserRoles(ctx, realm, u.ID)
			if sereniauth.IsCode(err, sereniauth.CodeUserNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			lost := 0
			mu.Lock()
			defer mu.Unlock()
			for i, a := range apps {
				custom, access := splitAccess(held.ApplicationRoles[a.ClientID])
				keeps := access || (value == AppAccessWithRole && len(custom) > 0)
				if !keeps {
					out.Apps[i].Lose++
					lost++
				}
			}
			out.Users++
			if lost > 0 {
				out.LoseSome++
			}
			if lost == len(apps) {
				out.LoseAll++
			}
			return nil
		})
	})
	if err != nil {
		return dto.AppAccessImpact{}, authError(err)
	}
	out.Partial = out.Users >= maxImpactUsers
	return out, nil
}

// SetUserApps gives the user access to exactly the apps (bases) listed, and takes it from the others
func (s *service) SetUserApps(ctx context.Context, schemaName, workspaceID, userID string, baseIDs []string) (dto.AppUserDetail, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, "")
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	want := map[string]bool{}
	known := map[string]bool{}
	for _, a := range apps {
		known[a.BaseID] = true
	}
	for _, id := range baseIDs {
		if !known[id] {
			return dto.AppUserDetail{}, refused(http.StatusBadRequest, "app_not_found",
				"One of the bases is not in this workspace, or its API is off.")
		}
		want[id] = true
	}
	held, err := s.auth.GetUserRoles(ctx, scope.realm, userID)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	// Access is given first, so a failure never leaves the user with less than before
	for _, a := range apps {
		if _, access := splitAccess(held.ApplicationRoles[a.ClientID]); want[a.BaseID] && !access {
			if err := s.giveAccess(ctx, scope.realm, a.ClientID, userID); err != nil {
				return dto.AppUserDetail{}, authError(err)
			}
		}
	}
	for _, a := range apps {
		if _, access := splitAccess(held.ApplicationRoles[a.ClientID]); !want[a.BaseID] && access {
			if err := s.takeAccess(ctx, scope.realm, a.ClientID, userID); err != nil {
				return dto.AppUserDetail{}, authError(err)
			}
		}
	}
	return s.userDetail(ctx, scope, userID)
}

// userApps lists the workspace's apps and the user's access to each, from roles already read
func userApps(apps []workspaceApp, held sereniauth.UserRoles) []dto.AppUserApp {
	out := make([]dto.AppUserApp, 0, len(apps))
	for _, a := range apps {
		custom, access := splitAccess(held.ApplicationRoles[a.ClientID])
		out = append(out, dto.AppUserApp{BaseID: a.BaseID, Title: a.Title, Access: access, Roles: custom})
	}
	return out
}
