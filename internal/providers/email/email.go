// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package email

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

const (
	// sendTimeout covers one call to email-service, which answers only once the SMTP server took the email.
	// Giving up too early would send the email twice.
	sendTimeout = 90 * time.Second
	dbTimeout   = 10 * time.Second
	stopTimeout = 10 * time.Second

	// pollInterval finds retries that are due, and emails another server left behind. New emails wake a worker.
	pollInterval    = 30 * time.Second
	cleanupInterval = time.Hour
)

// retryDelays are the waits after each failed attempt; after the last one the email has failed
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// errRejected marks an email that email-service will never accept, so it isn't tried again
var errRejected = errors.New("rejected by email-service")

// ErrNoOutbox is returned by Enqueue when the service has no database
var ErrNoOutbox = errors.New("email outbox is not available")

// Service saves emails in the outbox table; its workers send them through email-service
type Service struct {
	url    string
	apiKey string
	outbox *outbox // nil without a database

	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	workers  sync.WaitGroup
}

// NewService returns the email service. db holds the email_outbox table, in schema; with a nil db nothing can be
// sent. Start the workers once the table exists.
func NewService(cfg config.EmailConfig, db DB, schema string) EmailService {
	s := &Service{
		url:    strings.TrimRight(cfg.URL, "/"),
		apiKey: strings.TrimSpace(cfg.APIKey),
		wake:   make(chan struct{}, 1),
		stop:   make(chan struct{}),
	}
	if db != nil {
		s.outbox = &outbox{db: db, table: tenant.EmailOutbox{}.TableName(schema)}
	}
	return s
}

// Start launches the workers
func (s *Service) Start(workers int) {
	if s.outbox == nil {
		return
	}
	if s.apiKey == "" {
		log.Print("WARNING: EMAIL_API_KEY is not set. A future release of email-service will require it.")
	}
	s.workers.Add(workers + 1)
	for i := 0; i < workers; i++ {
		go s.worker()
	}
	go s.poll()
	s.poke() // emails left from before a restart
}

// Stop ends the workers and waits a short while for the emails being sent. One that takes longer is sent again
// after its lease.
func (s *Service) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	done := make(chan struct{})
	go func() {
		s.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopTimeout):
		log.Print("email workers did not finish in time; emails being sent may go out again")
	}
}

// Enqueue saves an email to be sent. An error means it will not be sent; it is already logged.
func (s *Service) Enqueue(job EmailJob) error {
	if s.outbox == nil {
		log.Printf("email %q to %s is not sent: %v", job.Kind, job.To, ErrNoOutbox)
		return ErrNoOutbox
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	if err := s.outbox.add(ctx, job); err != nil {
		log.Printf("could not save email %q to %s: %v", job.Kind, job.To, err)
		return fmt.Errorf("save email: %w", err)
	}
	s.poke()
	return nil
}

// Latest returns the newest email about a user
func (s *Service) Latest(ctx context.Context, userID string) (Latest, bool, error) {
	if s.outbox == nil {
		return Latest{}, false, nil
	}
	return s.outbox.latest(ctx, userID)
}

// poke wakes a worker, unless one is about to wake anyway
func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) poll() {
	defer s.workers.Done()
	tick, clean := time.NewTicker(pollInterval), time.NewTicker(cleanupInterval)
	defer tick.Stop()
	defer clean.Stop()
	s.cleanup()
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
			s.poke()
		case <-clean.C:
			s.cleanup()
		}
	}
}

func (s *Service) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	if err := s.outbox.cleanup(ctx); err != nil {
		log.Printf("could not delete old emails: %v", err)
	}
}

func (s *Service) worker() {
	defer s.workers.Done()
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
		}
		for s.sendNext() {
			select {
			case <-s.stop:
				return
			default:
			}
		}
	}
}

// sendNext sends one email that is due, and says whether there was one
func (s *Service) sendNext() bool {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	c, found, err := s.outbox.claim(ctx)
	cancel()
	if err != nil {
		log.Printf("could not read the email outbox: %v", err)
		return false
	}
	if !found {
		return false
	}
	s.poke() // there may be more: let another worker look

	// The body and the link in it are never logged
	var result error
	if c.expired {
		result = fmt.Errorf("%w: it expired before it could be sent", errRejected)
	} else {
		result = s.sendEmail(c.EmailJob)
	}

	ctx, cancel = context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	switch {
	case result == nil:
		log.Printf("email %q sent to %s", c.Kind, c.To)
		err = s.outbox.sent(ctx, c)
	case errors.Is(result, errRejected) || c.attempts > len(retryDelays):
		log.Printf("email %q to %s failed for good after %d attempt(s): %v", c.Kind, c.To, c.attempts, result)
		err = s.outbox.failed(ctx, c, result)
	default:
		wait := retryDelays[c.attempts-1]
		log.Printf("email %q to %s failed, next attempt in %s: %v", c.Kind, c.To, wait, result)
		err = s.outbox.retry(ctx, c, result, wait)
	}
	if err != nil {
		log.Printf("could not save the result of email %q to %s: %v", c.Kind, c.To, err)
	}
	return true
}

// sendEmail sends one email through email-service
func (s *Service) sendEmail(job EmailJob) error {
	payload := map[string]any{
		"to":      []string{job.To},
		"subject": job.Subject,
		"body":    job.Body,
		"is_html": true,
	}
	if job.FromName != "" {
		payload["from_name"] = job.FromName
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal email payload: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/send", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.apiKey != "" {
		req.Header.Set("X-API-Key", s.apiKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to reach email-service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	reason, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorLength))
	err = fmt.Errorf("email-service answered %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
	if resp.StatusCode == http.StatusBadRequest {
		return fmt.Errorf("%w: %w", errRejected, err) // e.g. an invalid address; a retry can't help
	}
	return err
}
