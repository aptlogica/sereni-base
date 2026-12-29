package email_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The outbox against a real Postgres. Skipped unless PLATFORM_TEST_PG_PASSWORD is set, as in tests/platform.

type outboxDB struct {
	t      *testing.T
	db     *pkg.DatabaseService
	schema string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newOutbox(t *testing.T) *outboxDB {
	t.Helper()
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres")
	}
	port, _ := strconv.Atoi(env("PLATFORM_TEST_PG_PORT", "5432"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: env("PLATFORM_TEST_PG_HOST", "localhost"), Driver: "postgres", Port: port,
		Username: env("PLATFORM_TEST_PG_USER", "postgres"), Password: password,
		DatabaseName: env("PLATFORM_TEST_PG_DB", "serenibase"), SSLMode: "disable",
	}})
	require.NoError(t, err)
	o := &outboxDB{t: t, db: db, schema: "outbox_" + uuid.NewString()[:8]}
	require.NoError(t, scripts.CreateEmailOutbox(db, o.schema))
	require.NoError(t, scripts.CreateEmailOutbox(db, o.schema), "safe at every start")
	t.Cleanup(func() {
		_, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, o.schema))
		_ = db.DB.Close()
	})
	return o
}

func (o *outboxDB) service(url, key string) email.EmailService {
	return email.NewService(config.EmailConfig{URL: url, APIKey: key}, o.db.DB, o.schema)
}

func (o *outboxDB) exec(set string) {
	o.t.Helper()
	_, err := o.db.DB.Exec(fmt.Sprintf(`UPDATE %q.email_outbox SET %s`, o.schema, set))
	require.NoError(o.t, err)
}

type row struct {
	status, body string
	attempts     int
	lastError    sql.NullString
	waitSeconds  float64
}

func (r row) failed() bool { return r.lastError.String != "" }

func (o *outboxDB) row(recipient string) row {
	o.t.Helper()
	var r row
	require.NoError(o.t, o.db.DB.QueryRow(fmt.Sprintf(
		`SELECT status, body, attempts, last_error, extract(epoch FROM next_attempt_at - now()) FROM %q.email_outbox
		 WHERE recipient = $1 ORDER BY created_at DESC LIMIT 1`, o.schema), recipient).
		Scan(&r.status, &r.body, &r.attempts, &r.lastError, &r.waitSeconds))
	return r
}

func (o *outboxDB) waitFor(recipient string, ok func(row) bool) row {
	o.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		last := o.row(recipient)
		if ok(last) {
			return last
		}
		if time.Now().After(end) {
			o.t.Fatalf("never reached: %+v", last)
		}
	}
}

// server is email-service: it answers status and records what it got
type server struct {
	*httptest.Server
	mu   sync.Mutex
	got  []map[string]any
	keys []string
}

func newServer(t *testing.T, status int) *server {
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.got, s.keys = append(s.got, p), append(s.keys, r.URL.Path+" "+r.Header.Get("X-API-Key"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"answer"}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) received() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.got...)
}

func start(t *testing.T, s email.EmailService) {
	s.Start(3)
	t.Cleanup(s.Stop)
}

func TestEmailIsSentAndItsBodyForgotten(t *testing.T) {
	o, srv := newOutbox(t), newServer(t, 200)
	s := o.service(srv.URL, "secret")
	start(t, s)
	require.NoError(t, s.Enqueue(email.EmailJob{To: "a@b.co", Subject: "Hi", Body: "link", FromName: "Acme", Kind: "invite", UserID: "u1"}))

	r := o.waitFor("a@b.co", func(r row) bool { return r.status == "sent" })
	assert.Empty(t, r.body)
	got := srv.received()
	require.Len(t, got, 1)
	assert.Equal(t, "Hi", got[0]["subject"])
	assert.Equal(t, "link", got[0]["body"])
	assert.Equal(t, "Acme", got[0]["from_name"])
	assert.Equal(t, []string{"/send secret"}, srv.keys)

	last, found, err := s.Latest(context.Background(), "u1")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "invite sent", last.Kind+" "+last.Status)
	assert.WithinDuration(t, time.Now(), last.At, time.Minute)
	_, found, err = s.Latest(context.Background(), "u2")
	require.NoError(t, err)
	assert.False(t, found)
}

// With email-service stopped, or after a restart of SereniBase, a waiting email is not lost
func TestWaitingEmailSurvivesARestart(t *testing.T) {
	o := newOutbox(t)
	before := o.service("http://127.0.0.1:1", "")
	before.Start(2)
	require.NoError(t, before.Enqueue(email.EmailJob{To: "a@b.co", Subject: "Hi", Body: "link"}))
	r := o.waitFor("a@b.co", row.failed)
	before.Stop()
	assert.Equal(t, "queued", r.status)
	assert.Equal(t, "link", r.body)
	assert.InDelta(t, 60, r.waitSeconds, 10)

	srv := newServer(t, 200)
	o.exec(`next_attempt_at = now()`)
	start(t, o.service(srv.URL, ""))
	o.waitFor("a@b.co", func(r row) bool { return r.status == "sent" })
}

func TestRetriesThenFails(t *testing.T) {
	o, srv := newOutbox(t), newServer(t, 500)
	require.NoError(t, o.service(srv.URL, "").Enqueue(email.EmailJob{To: "a@b.co", Subject: "Hi", Body: "link"}))
	for i, wait := range []float64{60, 300, 900, 3600, 0} {
		o.exec(`next_attempt_at = now(), last_error = ''`)
		s := o.service(srv.URL, "")
		s.Start(1)
		r := o.waitFor("a@b.co", row.failed)
		s.Stop()
		assert.Equal(t, i+1, r.attempts)
		assert.Contains(t, r.lastError.String, "500")
		if wait > 0 {
			assert.Equal(t, "queued", r.status)
			assert.InDelta(t, wait, r.waitSeconds, 10)
			continue
		}
		assert.Equal(t, "failed", r.status)
		assert.Empty(t, r.body)
	}
	assert.Len(t, srv.received(), 5)
}

func TestNotRetriedWhenItCannotHelp(t *testing.T) {
	failed := func(r row) bool { return r.status == "failed" && r.body == "" }
	for name, tc := range map[string]struct {
		status, requests int
		expires          time.Duration
	}{
		"email-service refuses the email": {400, 1, time.Hour},
		"already expired":                 {200, 0, -time.Second},
		"would expire before the retry":   {500, 1, 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			o, srv := newOutbox(t), newServer(t, tc.status)
			s := o.service(srv.URL, "")
			start(t, s)
			require.NoError(t, s.Enqueue(email.EmailJob{To: "a@b.co", Subject: "Hi", Body: "code", ExpiresAt: time.Now().Add(tc.expires)}))
			o.waitFor("a@b.co", failed)
			assert.Len(t, srv.received(), tc.requests)
		})
	}
}

// Several servers share the table: every email goes out once
func TestTwoServersSendEachEmailOnce(t *testing.T) {
	o, srv := newOutbox(t), newServer(t, 200)
	one, two := o.service(srv.URL, ""), o.service(srv.URL, "")
	start(t, one)
	start(t, two)
	const n = 60
	for i := 0; i < n; i++ {
		require.NoError(t, []email.EmailService{one, two}[i%2].Enqueue(email.EmailJob{To: "a@b.co", Subject: strconv.Itoa(i), Body: "x"}))
	}
	require.Eventually(t, func() bool {
		var sent int
		_ = o.db.DB.QueryRow(fmt.Sprintf(`SELECT count(*) FROM %q.email_outbox WHERE status = 'sent'`, o.schema)).Scan(&sent)
		return sent == n
	}, 10*time.Second, 20*time.Millisecond)
	seen := map[any]bool{}
	for _, m := range srv.received() {
		seen[m["subject"]] = true
	}
	assert.Len(t, seen, n)
	assert.Len(t, srv.received(), n)
}

func TestNewEmailReplacesAWaitingOneWithADeadLink(t *testing.T) {
	o := newOutbox(t)
	s := o.service("http://127.0.0.1:1", "") // not started: everything stays queued
	for _, j := range []email.EmailJob{
		{To: "old", Kind: "invite", UserID: "u1", Body: "1"}, {To: "reset", Kind: "reset_password", UserID: "u1", Body: "2"},
		{To: "other", Kind: "invite", UserID: "u2", Body: "3"}, {To: "nobody", Kind: "invite", Body: "4"},
		{To: "nobody", Kind: "invite", Body: "5"}, {To: "new", Kind: "invite", UserID: "u1", Body: "6"},
	} {
		require.NoError(t, s.Enqueue(j))
	}
	var queued string
	require.NoError(t, o.db.DB.QueryRow(fmt.Sprintf(
		`SELECT string_agg(body, '' ORDER BY body) FROM %q.email_outbox WHERE status = 'queued'`, o.schema)).Scan(&queued))
	assert.Equal(t, "23456", queued)
	last, _, err := s.Latest(context.Background(), "u1")
	require.NoError(t, err)
	assert.Equal(t, "queued", last.Status)
}

func TestOldEmailsAreDeleted(t *testing.T) {
	o := newOutbox(t)
	s := o.service("http://127.0.0.1:1", "")
	for _, to := range []string{"sent 8", "sent 6", "failed 31", "failed 29"} {
		require.NoError(t, s.Enqueue(email.EmailJob{To: to}))
	}
	o.exec(`status = split_part(recipient, ' ', 1),
		created_at = now() - split_part(recipient, ' ', 2)::int * interval '1 day',
		finished_at = now() - split_part(recipient, ' ', 2)::int * interval '1 day'`)
	start(t, s)
	var left string
	require.Eventually(t, func() bool {
		_ = o.db.DB.QueryRow(fmt.Sprintf(`SELECT string_agg(recipient, ',' ORDER BY recipient) FROM %q.email_outbox`, o.schema)).Scan(&left)
		return left == "failed 29,sent 6"
	}, 5*time.Second, 20*time.Millisecond, left)
}

func TestNoDatabase(t *testing.T) {
	s := email.NewService(config.EmailConfig{URL: "http://127.0.0.1:1"}, nil, "public")
	s.Start(1)
	assert.ErrorIs(t, s.Enqueue(email.EmailJob{To: "a@b.co"}), email.ErrNoOutbox)
	_, found, err := s.Latest(context.Background(), "u1")
	assert.NoError(t, err)
	assert.False(t, found)
	s.Stop()
	s.Stop()
}
