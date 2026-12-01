package handlers_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
)

// uploadManyWithConfig posts files as a csv import with the config of the review
func uploadManyWithConfig(t *testing.T, jobs *fakeJobs, svc *capturingTransfer, format, config string, files []upFile) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var payload bytes.Buffer
	mw := multipart.NewWriter(&payload)
	_ = mw.WriteField("format", format)
	if config != "" {
		_ = mw.WriteField("config", config)
	}
	for _, f := range files {
		part, _ := mw.CreateFormFile("file", f.name)
		_, _ = part.Write(f.content)
	}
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

const reviewConfig = `{"tables":{"sources.csv":{"columns":[
  {"column_name":"id","title":"id (1)","uidt":"text"},
  {"column_name":"instructions","title":"instructions","uidt":"number","meta":{"defaultValue":"0"}}
]}}}`

func TestImportCSVConfigReachesTheJob(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	w := uploadManyWithConfig(t, jobs, svc, "csv", reviewConfig, []upFile{{"sources.csv", []byte("id,instructions,method\ns1,232,wide\n")}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	cfg := jobs.imported.opts.Config
	if cfg == nil || len(cfg.Tables["sources.csv"].Columns) != 2 {
		t.Fatalf("config of the job: %+v", cfg)
	}
	col := cfg.Tables["sources.csv"].Columns[1]
	if col.ColumnName != "instructions" || col.UIDT != "number" || col.Meta["defaultValue"] != "0" {
		t.Fatalf("column: %+v", col)
	}
}

func TestImportCSVWithoutConfigHasNone(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	uploadManyWithConfig(t, jobs, svc, "csv", "", []upFile{{"sources.csv", []byte("id\ns1\n")}})
	if jobs.imported.opts.Config != nil {
		t.Fatalf("config: %+v", jobs.imported.opts.Config)
	}
}

func TestImportCSVRefusesAConfigItCannotUse(t *testing.T) {
	file := upFile{"sources.csv", []byte("id,instructions\ns1,232\n")}
	cases := []struct {
		name, format, config, want string
	}{
		{"not json", "csv", "{nope", "settings are not valid"},
		{"another format", "sbase", reviewConfig, "only supported for a csv, an xlsx or a json import"},
		{"a file that is not uploaded", "csv", `{"tables":{"other.csv":{"columns":[{"column_name":"id","uidt":"text"}]}}}`, "other.csv"},
		{"a column that is not in the file", "csv", `{"tables":{"sources.csv":{"columns":[{"column_name":"zzz","uidt":"text"}]}}}`, "has no column"},
		{"no column", "csv", `{"tables":{"sources.csv":{"columns":[]}}}`, "choose at least one column"},
		{"a type that is not supported", "csv", `{"tables":{"sources.csv":{"columns":[{"column_name":"id","uidt":"nope"}]}}}`, "not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobs, svc := &fakeJobs{}, &capturingTransfer{}
			f := file
			if tc.format == "sbase" {
				f = upFile{"a.zip", []byte("PK")}
			}
			w := uploadManyWithConfig(t, jobs, svc, tc.format, tc.config, []upFile{f})
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d, body %s", w.Code, w.Body.String())
			}
			if jobs.imported.filename != "" {
				t.Fatal("no job may start")
			}
		})
	}
}

func TestImportXLSXConfigReachesTheJob(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	cfg := `{"tables":{"Students":{"columns":[{"column_name":"name","uidt":"text"}],"settings":{"remove_duplicate_records":true,"trim_extra_spaces":false,"remove_empty_rows":false}}}}`
	w := uploadManyWithConfig(t, jobs, svc, "xlsx", cfg, []upFile{{"book.xlsx", workbookBytes(t)}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	got := jobs.imported.opts.Config
	if got == nil || got.Tables["Students"].Settings == nil || !got.Tables["Students"].Settings.RemoveDuplicateRecords {
		t.Fatalf("config of the job: %+v", got)
	}
}

// workbookBytes is a small real workbook: the handler checks that an upload is one before it starts the job
func workbookBytes(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	if err := f.SetSheetName("Sheet1", "Students"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSheetRow("Students", "A1", &[]interface{}{"name"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
