package handlers_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/gin-gonic/gin"
)

// namingTransfer is a transfer service that also says which base names the workspace already has
type namingTransfer struct {
	interfaces.BaseTransferService
	taken map[string]bool
	err   error
	asked []string
}

func (n *namingTransfer) BaseTitleTaken(_ context.Context, _, _, title string) (bool, error) {
	n.asked = append(n.asked, title)
	return n.taken[strings.ToLower(title)], n.err
}

// importNamed posts one file with a typed name (empty for none) as an import of the format, and answers with the status and body
func importNamed(t *testing.T, jobs *fakeJobs, svc interfaces.BaseTransferService, format, fileName string, content []byte, title string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var payload bytes.Buffer
	mw := multipart.NewWriter(&payload)
	_ = mw.WriteField("format", format)
	if title != "" {
		_ = mw.WriteField("title", title)
	}
	part, _ := mw.CreateFormFile("file", fileName)
	_, _ = part.Write(content)
	_ = mw.Close()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", &payload)
	c.Request.Header.Set("Content-Type", mw.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: "ws-1"}}
	c.Set("schema", "s")
	c.Set("user_id", "user-1")
	handlers.NewBaseTransferHandlerWithJobs(svc, jobs).ImportBase(c)
	return w
}

func TestImportRefusesATypedNameThatIsTooShortOrTooLong(t *testing.T) {
	csv := []byte("id\ns1\n")
	cases := []struct{ name, title, want string }{
		{"too short", "ab", "Base name must be at least 3 characters"},
		{"too short once the spaces are gone", "  a  ", "Base name must be at least 3 characters"},
		{"too long", strings.Repeat("x", 51), "Base name must be less than 50 characters"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobs := &fakeJobs{}
			w := importNamed(t, jobs, &namingTransfer{}, "csv", "students.csv", csv, tc.title)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d, body %s", w.Code, w.Body.String())
			}
			if jobs.imported.filename != "" {
				t.Fatal("no job may start")
			}
		})
	}
}

func TestImportAcceptsANameOfThreeToFiftyCharacters(t *testing.T) {
	for _, title := range []string{"abc", strings.Repeat("x", 50), "  Sales 2026  ", "名前テスト"} {
		jobs := &fakeJobs{}
		w := importNamed(t, jobs, &namingTransfer{}, "csv", "students.csv", []byte("id\ns1\n"), title)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%q: status %d, body %s", title, w.Code, w.Body.String())
		}
	}
}

func TestImportRefusesANameThatIsTakenIgnoringCase(t *testing.T) {
	svc := &namingTransfer{taken: map[string]bool{"sales crm": true}}
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, svc, "csv", "students.csv", []byte("id\ns1\n"), "Sales CRM")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Base name already exists") {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	if jobs.imported.filename != "" {
		t.Fatal("no job may start")
	}
}

func TestImportChecksOnlyTheLengthOfTheNameOfTheFileWhenNoNameIsTyped(t *testing.T) {
	csv := []byte("id\ns1\n")

	// a file name of one character is too short to be the name of a base
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, &namingTransfer{}, "csv", "a.csv", csv, "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "at least 3 characters") {
		t.Fatalf("short: status %d, body %s", w.Code, w.Body.String())
	}
	if jobs.imported.filename != "" {
		t.Fatal("no job may start")
	}

	// the name of the file is already the name of a base: not an error, the base is numbered when it is created, and the
	// workspace is not asked about it
	svc := &namingTransfer{taken: map[string]bool{"students": true}}
	jobs = &fakeJobs{}
	w = importNamed(t, jobs, svc, "csv", "Students.csv", csv, "")
	if w.Code != http.StatusAccepted || len(svc.asked) != 0 {
		t.Fatalf("taken: status %d, asked %v, body %s", w.Code, svc.asked, w.Body.String())
	}
}

func TestImportOfASereniBaseFileWithNoNameIsNotChecked(t *testing.T) {
	// the name stored in a Sereni Base file is kept (and numbered when it is taken), so it is not checked: here it is
	// one character long and the workspace already has a base with it
	svc := &namingTransfer{taken: map[string]bool{"x": true}}
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, svc, "sbase", "x.sbase.zip", sbaseZipWithTitle(t, "x"), "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	if len(svc.asked) != 0 {
		t.Fatalf("asked about %v", svc.asked)
	}
}

func TestImportOfASereniBaseFileWithATypedNameIsChecked(t *testing.T) {
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, &namingTransfer{}, "sbase", "x.sbase.zip", sbaseZipWithTitle(t, "Sales"), "ab")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "at least 3 characters") {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
}

func TestImportWithAServiceThatCannotCheckNamesStillChecksTheLength(t *testing.T) {
	svc := &capturingTransfer{}
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, svc, "csv", "students.csv", []byte("id\ns1\n"), "ab")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	w = importNamed(t, &fakeJobs{}, svc, "csv", "students.csv", []byte("id\ns1\n"), "Sales")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
}

func TestImportReportsAFailureToLookUpTheBases(t *testing.T) {
	jobs := &fakeJobs{}
	w := importNamed(t, jobs, &namingTransfer{err: context.DeadlineExceeded}, "csv", "students.csv", []byte("id\ns1\n"), "Sales")
	if w.Code != http.StatusInternalServerError || jobs.imported.filename != "" {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
}

// sbaseZipWithTitle is a Sereni Base file (a .sbase.zip) of a base with no tables, called title
func sbaseZipWithTitle(t *testing.T, title string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("base.sbase.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(entry, `{"base":{"title":"`+title+`"},"schema":{"tables":[]},"data":null}`)
	_ = zw.Close()
	return buf.Bytes()
}
