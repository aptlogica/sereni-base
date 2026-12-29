//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// answer is what the API sent back
type answer struct {
	call   string // method and path, for messages; never the key or token
	who    string
	status int
	header http.Header
	raw    []byte
	Data   json.RawMessage `json:"data"`
	Error  *struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	} `json:"error"`
	Meta struct {
		RequestID  string `json:"request_id"`
		NextCursor string `json:"next_cursor"`
		HasMore    bool   `json:"has_more"`
		Total      *int   `json:"total"`
	} `json:"meta"`
	RequestID string `json:"request_id"` // of the owner's API
}

func (a answer) code() string {
	if a.Error == nil {
		return ""
	}
	return a.Error.Code
}

// String describes a failed check: who called what, and what came back
func (a answer) String() string {
	id := a.Meta.RequestID
	if id == "" {
		id = a.RequestID
	}
	s := fmt.Sprintf("%s as %s: %d", a.call, a.who, a.status)
	if a.Error != nil {
		s += fmt.Sprintf(" %s: %s %s", a.Error.Code, a.Error.Message, a.Error.Details)
	}
	return s + " (request " + id + ")"
}

func (a answer) into(t testing.TB, out any) {
	t.Helper()
	if err := json.Unmarshal(a.Data, out); err != nil {
		t.Fatalf("%s: read the answer: %v", a, err)
	}
}

// want checks the status and, when given, the error code
func (a answer) want(t testing.TB, status int, code ...string) answer {
	t.Helper()
	if a.status != status || (len(code) > 0 && a.code() != code[0]) {
		t.Errorf("%s\n    want %d %s", a, status, strings.Join(code, ""))
	}
	return a
}

// must is want for a step the rest of the test needs
func (a answer) must(t testing.TB, status int) answer {
	t.Helper()
	if a.status != status {
		t.Fatalf("%s\n    want %d", a, status)
	}
	return a
}

// caller is who sends a request to the base API
type caller struct {
	name   string
	key    string
	token  string
	header map[string]string
}

func (c caller) with(header, value string) caller {
	h := map[string]string{header: value}
	for k, v := range c.header {
		if _, set := h[k]; !set {
			h[k] = v
		}
	}
	c.header = h
	return c
}

var web = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// send makes one request. body: nil, []byte for a file, or anything else as JSON.
func send(t testing.TB, who, method, address string, header map[string]string, body any) answer {
	t.Helper()
	var content io.Reader
	jsonBody := false
	switch b := body.(type) {
	case nil:
	case []byte:
		content = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		content, jsonBody = bytes.NewReader(raw), true
	}
	req, err := http.NewRequest(method, address, content)
	if err != nil {
		t.Fatal(err)
	}
	if jsonBody {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	call := method + " " + strings.TrimPrefix(address, server)
	res, err := web.Do(req)
	if err != nil {
		t.Fatalf("%s as %s: %v", call, who, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("%s as %s: %v", call, who, err)
	}
	a := answer{call: call, who: who, status: res.StatusCode, header: res.Header, raw: raw}
	if strings.Contains(res.Header.Get("Content-Type"), "json") {
		_ = json.Unmarshal(raw, &a)
	}
	return a
}

// api calls the base API of the test base; path starts after the base's ID
func (c caller) api(t testing.TB, method, path string, body any) answer {
	t.Helper()
	return c.on(t, w.app, method, path, body)
}

func (c caller) on(t testing.TB, app *app, method, path string, body any) answer {
	t.Helper()
	header := map[string]string{}
	if c.key != "" {
		header["X-Api-Key"] = c.key
	}
	if c.token != "" {
		header["Authorization"] = "Bearer " + c.token
	}
	for k, v := range c.header {
		header[k] = v
	}
	called.note(method, path)
	return send(t, c.name, method, server+"/api/v1/"+app.publicID+path, header, body)
}

// owner calls SereniBase's own API as the workspace's owner
func owner(t testing.TB, method, path string, body any) answer {
	t.Helper()
	return send(t, "owner", method, server+"/api/v1"+path, map[string]string{"Authorization": "Bearer " + ownerToken}, body)
}

// ---- Which endpoints were called ----

type callLog struct {
	sync.Mutex
	calls map[string]bool
}

var called = callLog{calls: map[string]bool{}}

func (l *callLog) note(method, path string) {
	path, _, _ = strings.Cut(path, "?")
	l.Lock()
	defer l.Unlock()
	l.calls[method+" "+path] = true
}

// made says whether an endpoint of the contract, like GET /tables/{table}, was called
func (l *callLog) made(method, template string) bool {
	parts := regexp.MustCompile(`\{[^}]+\}`).Split(template, -1)
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	pattern := strings.Join(parts, `[^/]+`)
	if strings.HasSuffix(template, "/{path}") {
		pattern = strings.TrimSuffix(pattern, `[^/]+`) + `.+` // a file's path can have slashes
	}
	re := regexp.MustCompile("^" + method + " " + pattern + "$")
	l.Lock()
	defer l.Unlock()
	for call := range l.calls {
		if re.MatchString(call) {
			return true
		}
	}
	return false
}

// ---- Login ----

// login signs an app user in. Logins are limited per minute, so it waits when the limit is reached.
func login(t testing.TB, app *app, email, password string) (access, refresh string) {
	t.Helper()
	a := tryLogin(t, app, email, password).must(t, http.StatusOK)
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	a.into(t, &out)
	return out.AccessToken, out.RefreshToken
}

func tryLogin(t testing.TB, app *app, email, password string) answer {
	t.Helper()
	return patiently(t, func() answer {
		return visitor(app).on(t, app, "POST", "/auth/login", object{"email": email, "password": password})
	})
}

// patiently repeats a call that reached the limit on logins, once its Retry-After has passed
func patiently(t testing.TB, call func() answer) answer {
	t.Helper()
	for try := 0; ; try++ {
		a := call()
		if a.status != http.StatusTooManyRequests || try == 3 {
			return a
		}
		wait, _ := strconv.Atoi(a.header.Get("Retry-After"))
		time.Sleep(time.Duration(min(max(wait, 1), 60)) * time.Second)
	}
}

// ---- Emails ----

// linkIn waits for the newest email to an address after a time, and returns the link to the app in it
func linkIn(t testing.TB, to string, after time.Time, subject string) *url.URL {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		found := send(t, "mailbox", "GET", mailbox+"/api/v1/search?query="+url.QueryEscape(`to:"`+to+`"`), nil, nil)
		var list struct {
			Messages []struct {
				ID, Subject string
				Created     time.Time
			} `json:"messages"`
		}
		_ = json.Unmarshal(found.raw, &list)
		for _, m := range list.Messages {
			if m.Created.Before(after) || !strings.Contains(strings.ToLower(m.Subject), subject) {
				continue
			}
			var mail struct{ HTML, Text string }
			_ = json.Unmarshal(send(t, "mailbox", "GET", mailbox+"/api/v1/message/"+m.ID, nil, nil).raw, &mail)
			for _, link := range regexp.MustCompile(`https?://[^\s"'<>]+token=[^\s"'<>]+`).FindAllString(mail.HTML+" "+mail.Text, -1) {
				if u, err := url.Parse(strings.ReplaceAll(link, "&amp;", "&")); err == nil {
					return u
				}
			}
			t.Fatalf("the email %q to %s has no link", m.Subject, to)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("no email %q for %s", subject, to)
	return nil
}
