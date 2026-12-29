// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package email

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
)

const (
	// lease is how long a worker has an email to itself. If its server stops before the result is saved, another
	// worker sends the email after this time. It must be longer than sendTimeout.
	lease = 3 * time.Minute

	keepSent   = 7 * 24 * time.Hour
	keepFailed = 30 * 24 * time.Hour

	maxErrorLength = 300
)

// DB is the database of the outbox: *sql.DB and go-postgres-rest's DB both fit
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Latest is the newest email about a user
type Latest struct {
	Kind   string
	Status string // tenant.EmailStatus...
	At     time.Time
}

// outbox reads and writes the email_outbox table. All times are the database's, so servers with different
// clocks agree.
type outbox struct {
	db    DB
	table string
}

// claimed is an email a worker has to itself until its lease ends
type claimed struct {
	EmailJob
	id       string
	attempts int
	expired  bool
}

// add saves an email. An older waiting email of the same kind to the same user is dropped: its link stopped
// working when the new one was made.
func (o *outbox) add(ctx context.Context, job EmailJob) error {
	var expires any
	if !job.ExpiresAt.IsZero() {
		expires = job.ExpiresAt
	}
	_, err := o.db.ExecContext(ctx, fmt.Sprintf(
		`WITH replaced AS (
		   UPDATE %[1]s SET status = 'failed', body = '', last_error = 'replaced by a newer email', finished_at = now()
		   WHERE status = 'queued' AND user_id <> '' AND kind <> '' AND user_id = $7 AND kind = $6)
		 INSERT INTO %[1]s (id, recipient, subject, body, from_name, kind, user_id, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, o.table),
		uuid.NewString(), job.To, job.Subject, job.Body, job.FromName, job.Kind, job.UserID, expires)
	return err
}

// claim takes the next email that is due. SKIP LOCKED keeps two workers or servers from taking the same one.
func (o *outbox) claim(ctx context.Context) (claimed, bool, error) {
	var c claimed
	rows, err := o.db.QueryContext(ctx, fmt.Sprintf(
		`UPDATE %[1]s SET attempts = attempts + 1, next_attempt_at = now() + $1 * interval '1 second'
		 WHERE id = (SELECT id FROM %[1]s WHERE status = 'queued' AND next_attempt_at <= now()
		             ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		 RETURNING id::text, recipient, subject, body, from_name, kind, user_id, attempts,
		           COALESCE(expires_at <= now(), false)`, o.table), int(lease.Seconds()))
	if err != nil {
		return c, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return c, false, rows.Err()
	}
	err = rows.Scan(&c.id, &c.To, &c.Subject, &c.Body, &c.FromName, &c.Kind, &c.UserID, &c.attempts, &c.expired)
	return c, err == nil, err
}

// The attempts check below keeps a worker whose lease ended from overwriting the result of the next one.

func (o *outbox) sent(ctx context.Context, c claimed) error {
	_, err := o.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET status = 'sent', body = '', last_error = NULL, finished_at = now()
		 WHERE id = $1 AND status = 'queued' AND attempts = $2`, o.table), c.id, c.attempts)
	return err
}

func (o *outbox) failed(ctx context.Context, c claimed, cause error) error {
	_, err := o.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET status = 'failed', body = '', last_error = $3, finished_at = now()
		 WHERE id = $1 AND status = 'queued' AND attempts = $2`, o.table), c.id, c.attempts, errorText(cause))
	return err
}

// retry sends the email again after wait, or fails it when it expires before that
func (o *outbox) retry(ctx context.Context, c claimed, cause error, wait time.Duration) error {
	_, err := o.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET last_error = $3, next_attempt_at = now() + $4 * interval '1 second',
		   status = CASE WHEN late THEN 'failed' ELSE 'queued' END,
		   body = CASE WHEN late THEN '' ELSE body END,
		   finished_at = CASE WHEN late THEN now() END
		 FROM (SELECT COALESCE(expires_at <= now() + $4 * interval '1 second', false) AS late FROM %[1]s WHERE id = $1) e
		 WHERE id = $1 AND status = 'queued' AND attempts = $2`, o.table),
		c.id, c.attempts, errorText(cause), int(wait.Seconds()))
	return err
}

// latest returns the newest email about a user; false when there is none (old ones are deleted)
func (o *outbox) latest(ctx context.Context, userID string) (Latest, bool, error) {
	var l Latest
	rows, err := o.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT kind, status, COALESCE(finished_at, created_at) FROM %s
		 WHERE user_id <> '' AND user_id = $1 ORDER BY created_at DESC LIMIT 1`, o.table), userID)
	if err != nil {
		return l, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return l, false, rows.Err()
	}
	err = rows.Scan(&l.Kind, &l.Status, &l.At)
	return l, err == nil, err
}

func (o *outbox) cleanup(ctx context.Context) error {
	_, err := o.db.ExecContext(ctx, fmt.Sprintf(
		`DELETE FROM %s WHERE (status = $1 AND finished_at < now() - $2 * interval '1 second')
		                   OR (status = $3 AND finished_at < now() - $4 * interval '1 second')`, o.table),
		tenant.EmailStatusSent, int(keepSent.Seconds()), tenant.EmailStatusFailed, int(keepFailed.Seconds()))
	return err
}

// errorText is a cause fit for the last_error column: short, and valid for Postgres
func errorText(err error) string {
	if err == nil {
		err = errors.New("unknown error")
	}
	s := err.Error()
	if len(s) > maxErrorLength {
		s = s[:maxErrorLength]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}
