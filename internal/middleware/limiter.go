// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package middleware

import (
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// limitWindow is the time a request counts for
const limitWindow = 60 // seconds

// Limiter counts requests per key in any 60 second window. It lives in this server's memory: several servers
// each count on their own. Keys not used for a window are dropped, so made-up keys don't fill the memory.
type Limiter struct {
	mu        sync.Mutex
	requests  map[string][]int64 // times of the requests in the window, oldest first
	lastSweep int64
	now       func() time.Time
}

// Quota is what is left of a key's limit. RetryAfter is set when the request was refused.
type Quota struct {
	OK         bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

func NewLimiter() *Limiter {
	return &Limiter{requests: map[string][]int64{}, now: time.Now}
}

// WithClock sets the time source, for tests
func (l *Limiter) WithClock(now func() time.Time) *Limiter {
	l.now = now
	return l
}

// Take counts a request of key and says whether it is within perMinute. Refused requests don't count.
func (l *Limiter) Take(key string, perMinute int) Quota {
	return l.check(key, perMinute, true)
}

// Peek says what Take would answer, without counting a request
func (l *Limiter) Peek(key string, perMinute int) Quota {
	return l.check(key, perMinute, false)
}

func (l *Limiter) check(key string, perMinute int, count bool) Quota {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now().Unix()
	l.sweep(now)

	recent := inWindow(l.requests[key], now)
	if len(recent) >= perMinute {
		l.requests[key] = recent
		// The oldest request in the window leaves it first
		wait := time.Minute
		if len(recent) > 0 {
			wait = time.Duration(limitWindow-(now-recent[0])) * time.Second
		}
		return Quota{Limit: perMinute, RetryAfter: wait}
	}
	if count {
		recent = append(recent, now)
		l.requests[key] = recent
	}
	return Quota{OK: true, Limit: perMinute, Remaining: perMinute - len(recent)}
}

// inWindow drops the requests that no longer count. Times are in order, so it cuts at the first that does.
func inWindow(times []int64, now int64) []int64 {
	for i, t := range times {
		if now-t < limitWindow {
			return times[i:]
		}
	}
	return nil
}

// sweep drops the keys without requests in the window, once a window
func (l *Limiter) sweep(now int64) {
	if now-l.lastSweep < limitWindow {
		return
	}
	l.lastSweep = now
	for key, times := range l.requests {
		if len(inWindow(times, now)) == 0 {
			delete(l.requests, key)
		}
	}
}

// Keys is how many keys are held, for tests
func (l *Limiter) Keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.requests)
}

// ClientAddress is the client's IP address as limits count it. An IPv6 client usually has a whole /64 to pick
// addresses from, so those count as one.
func ClientAddress(c *gin.Context) string {
	ip := c.ClientIP()
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Unmap().Is4() {
		return ip
	}
	prefix, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return prefix.String()
}

// RateLimiter provides basic rate limiting per client IP
func RateLimiter(requestsPerMinute int) gin.HandlerFunc {
	return RateLimiterBy(ClientAddress, requestsPerMinute,
		func(c *gin.Context, _ time.Duration) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": "Rate limit exceeded",
			})
			c.Abort()
		})
}

// RateLimiterBy allows requestsPerMinute requests per key in any 60 second window. Over the limit it
// calls onLimit, which must write the response and abort, with the time until the next request is allowed.
func RateLimiterBy(key func(*gin.Context) string, requestsPerMinute int, onLimit func(c *gin.Context, retryAfter time.Duration)) gin.HandlerFunc {
	limiter := NewLimiter()
	return func(c *gin.Context) {
		if q := limiter.Take(key(c), requestsPerMinute); !q.OK {
			onLimit(c, q.RetryAfter)
			return
		}
		c.Next()
	}
}
