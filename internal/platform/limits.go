// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/gin-gonic/gin"
)

// Limits. Every caller of a base has a limit of their own, so one can't use up the requests of the others:
//   - a visitor (no user token), per IP address
//   - a signed-in app user, per user
//   - a secret key, per key
//
// Requests with a wrong key or token count for the IP address, or made-up ones would have no limit. On top, a
// base has a safety limit for all callers together. Only requests a caller's own limit lets through count for
// it, so a caller over their limit doesn't use up the base's.
//
// Who a user token belongs to is known only once sereni-auth has checked it. Tokens it has confirmed are
// remembered for a while, so their next requests are counted for the user before anything else is done. A new
// token gets through while its IP address has requests left.

// Limits are the requests per minute of each kind of caller; 0 takes the default
type Limits struct {
	Visitor int
	User    int
	Key     int
}

const (
	defaultLimitVisitor = 60
	defaultLimitUser    = 120
	defaultLimitKey     = 600
	defaultLimitBase    = 3000
	// rememberCaller is how long a confirmed token or key is recognised after its last use
	rememberCaller = 10 * time.Minute
	// ctxUnknownCaller marks a request whose caller isn't known yet
	ctxUnknownCaller = "platform.unknownCaller"
)

type callerLimits struct {
	Limits
	base    int
	counter *middleware.Limiter
	known   knownCallers
}

func newCallerLimits(basePerMinute int) *callerLimits {
	l := &callerLimits{base: orDefault(basePerMinute, defaultLimitBase), counter: middleware.NewLimiter(),
		known: knownCallers{byHash: map[credentialHash]knownCaller{}}}
	l.set(Limits{})
	return l
}

func (l *callerLimits) set(in Limits) {
	l.Limits = Limits{
		Visitor: orDefault(in.Visitor, defaultLimitVisitor),
		User:    orDefault(in.User, defaultLimitUser),
		Key:     orDefault(in.Key, defaultLimitKey),
	}
}

func orDefault(n, def int) int {
	if n <= 0 {
		return def
	}
	return n
}

// WithLimits sets the requests per minute of each kind of caller. Call before Register.
func (a *API) WithLimits(l Limits) *API {
	a.limits.set(l)
	return a
}

// knownCallers remembers whose a confirmed credential is, by its hash. It is used for counting only: every
// request is still checked in full.
type knownCallers struct {
	mu     sync.Mutex
	byHash map[credentialHash]knownCaller
}

type credentialHash [sha256.Size]byte

type knownCaller struct {
	key     string // what the caller is counted as
	expires time.Time
}

// maxKnownCallers bounds the memory. Over it, expired ones are dropped, and then new ones not remembered.
const maxKnownCallers = 100000

// hashOf ties the credential to the base: tokens and keys are valid for one base only
func hashOf(baseID, credential string) credentialHash {
	return sha256.Sum256([]byte(baseID + "\n" + credential))
}

func (k *knownCallers) get(h credentialHash, now time.Time) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c, ok := k.byHash[h]
	if !ok || now.After(c.expires) {
		return "", false
	}
	return c.key, true
}

func (k *knownCallers) remember(h credentialHash, key string, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.byHash) >= maxKnownCallers {
		for old, c := range k.byHash {
			if now.After(c.expires) {
				delete(k.byHash, old)
			}
		}
		if len(k.byHash) >= maxKnownCallers {
			return
		}
	}
	k.byHash[h] = knownCaller{key: key, expires: now.Add(rememberCaller)}
}

func visitorKey(c *gin.Context) string {
	return "visitor " + currentBase(c).ID + " " + middleware.ClientAddress(c)
}

// credentialOf is what tells the caller apart, or empty for a visitor: the user's token, or a secret key.
func credentialOf(key, token string) string {
	if strings.HasPrefix(key, "sk_") {
		return key
	}
	return token
}

// limitVisitors counts every request for its IP address: the docs pages, which take no key
func (a *API) limitVisitors() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.countVisitor(c) {
			c.Next()
		}
	}
}

// limitCallers counts a request for its caller before the key and rules are checked. A caller it doesn't know
// yet is counted once the check has said who it is (countUser, countSecretKey), or else for the IP address.
func (a *API) limitCallers() gin.HandlerFunc {
	return func(c *gin.Context) {
		credential := credentialOf(credentials(c))
		if credential == "" {
			if a.countVisitor(c) {
				c.Next()
			}
			return
		}
		if caller, ok := a.limits.known.get(hashOf(currentBase(c).ID, credential), a.now()); ok {
			if a.countCaller(c, caller) {
				c.Next()
			}
			return
		}
		if q := a.limits.counter.Peek(visitorKey(c), a.limits.Visitor); !q.OK {
			a.refuseVisitor(c, q)
			return
		}
		c.Set(ctxUnknownCaller, credential)
		c.Next()
		// Still unknown: a wrong key or token, or a user the rules gave nothing. A server error is not the
		// caller's doing.
		if c.GetString(ctxUnknownCaller) != "" && c.Writer.Status() < http.StatusInternalServerError {
			a.limits.counter.Take(visitorKey(c), a.limits.Visitor)
		}
	}
}

// countVisitor counts the request for its IP address; false when it was refused
func (a *API) countVisitor(c *gin.Context) bool {
	q := a.limits.counter.Take(visitorKey(c), a.limits.Visitor)
	if !q.OK {
		a.refuseVisitor(c, q)
		return false
	}
	return a.countBase(c, q)
}

func (a *API) refuseVisitor(c *gin.Context, q middleware.Quota) {
	setQuota(c, q)
	respondLimited(c, q.RetryAfter, fmt.Sprintf(
		"Too many requests from this address: visitors who aren't signed in may send %d per minute. Try again after the time in Retry-After.", q.Limit))
}

const (
	userCaller = "user "
	keyCaller  = "key "
)

// countUser counts the request for the signed-in user the check found, unless it was counted already; false
// when it was refused. An empty userID leaves the caller unknown.
func (a *API) countUser(c *gin.Context, userID string) bool {
	if userID == "" {
		return true
	}
	return a.countFound(c, userCaller+currentBase(c).ID+" "+userID)
}

// countSecretKey is countUser for a secret key the check has confirmed
func (a *API) countSecretKey(c *gin.Context, key string) bool {
	hash := hashOf(currentBase(c).ID, key)
	return a.countFound(c, keyCaller+fmt.Sprintf("%x", hash[:]))
}

func (a *API) countFound(c *gin.Context, caller string) bool {
	credential := credentialOf(credentials(c))
	if credential == "" {
		return true
	}
	a.limits.known.remember(hashOf(currentBase(c).ID, credential), caller, a.now())
	if c.GetString(ctxUnknownCaller) == "" {
		return true // counted before the check
	}
	c.Set(ctxUnknownCaller, "")
	return a.countCaller(c, caller)
}

func (a *API) countCaller(c *gin.Context, caller string) bool {
	limit, who := a.limits.User, "one user"
	if strings.HasPrefix(caller, keyCaller) {
		limit, who = a.limits.Key, "one secret key"
	}
	q := a.limits.counter.Take(caller, limit)
	if !q.OK {
		setQuota(c, q)
		respondLimited(c, q.RetryAfter, fmt.Sprintf(
			"Too many requests: %s may send %d per minute. Try again after the time in Retry-After.", who, limit))
		return false
	}
	return a.countBase(c, q)
}

// countBase counts a request its caller's limit let through for the whole base; caller is what they have left
func (a *API) countBase(c *gin.Context, caller middleware.Quota) bool {
	if q := a.limits.counter.Take("base "+currentBase(c).ID, a.limits.base); !q.OK {
		respondLimited(c, q.RetryAfter, "Too many requests: this base is getting more than the server allows. Try again after the time in Retry-After.")
		return false
	}
	setQuota(c, caller)
	return true
}

// setQuota tells the caller their own limit and how much of it is left
func setQuota(c *gin.Context, q middleware.Quota) {
	c.Header("X-RateLimit-Limit", strconv.Itoa(q.Limit))
	c.Header("X-RateLimit-Remaining", strconv.Itoa(q.Remaining))
}

func respondLimited(c *gin.Context, retryAfter time.Duration, message string) {
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
	respondError(c, NewError(CodeRateLimited, message))
}
