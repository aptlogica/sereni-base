// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package servicecheck finds out which of the services SereniBase works with are missing: not set up, or not
// answering. The result is in the log at start-up and on Developer > Overview.
package servicecheck

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
)

const (
	OK          = "ok"
	NotSet      = "not_set"
	Unreachable = "unreachable"
)

const (
	timeout = 3 * time.Second
	// maxAge is how old a result may be before the next reader starts a new check
	maxAge = time.Minute
)

// Service is one service: where it is, the setting that says so, and what doesn't work without it
type Service struct {
	Key, Name, URL, Setting, Without string
}

// Checker checks the services and remembers the last result
type Checker struct {
	services []Service
	client   *http.Client

	mu      sync.Mutex
	last    []dto.ServiceStatus
	at      time.Time
	running bool
}

func New(services []Service) *Checker {
	return &Checker{services: services, client: &http.Client{Timeout: timeout}}
}

// Status is the last result. It never waits: an old result starts a new check in the background.
func (c *Checker) Status() []dto.ServiceStatus {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) > maxAge && !c.running {
		c.running = true
		go c.Check(context.Background())
	}
	return c.last
}

// Check asks every service at once and keeps the result
func (c *Checker) Check(ctx context.Context) []dto.ServiceStatus {
	out := make([]dto.ServiceStatus, len(c.services))
	var wg sync.WaitGroup
	for i, s := range c.services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = c.one(ctx, s)
		}()
	}
	wg.Wait()
	c.mu.Lock()
	c.last, c.at, c.running = out, time.Now(), false
	c.mu.Unlock()
	return out
}

func (c *Checker) one(ctx context.Context, s Service) dto.ServiceStatus {
	out := dto.ServiceStatus{Key: s.Key, Name: s.Name, State: OK}
	address := strings.TrimRight(strings.TrimSpace(s.URL), "/")
	if address == "" {
		out.State, out.Message = NotSet, s.Name+" is not set up on this server ("+s.Setting+"). "+s.Without
		return out
	}
	// Any answer will do, whatever its status: the service is there. A proxy in front of a dead one says 502 to 504.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/health", nil)
	if err == nil {
		var res *http.Response
		if res, err = c.client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			_ = res.Body.Close()
			if res.StatusCode < http.StatusBadGateway || res.StatusCode > http.StatusGatewayTimeout {
				return out
			}
		}
	}
	out.State, out.Message = Unreachable, s.Name+" doesn't answer. "+s.Without
	return out
}

// LogMissing checks and writes what is missing to the log. Services that start together with this one get a little
// time first.
func (c *Checker) LogMissing(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(wait):
	}
	missing := 0
	for _, s := range c.Check(ctx) {
		if s.State != OK {
			missing++
			logger.Get().Warn().Str("service", s.Key).Str("state", s.State).Msg(s.Message)
		}
	}
	if missing == 0 {
		logger.Get().Info().Msg("all services answer")
	}
}
