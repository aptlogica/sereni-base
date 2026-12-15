package handlers_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestImportSeveralJSONFilesStartsOneJobNamedImportedJSON(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	w := uploadMany(t, jobs, svc, "json", []upFile{{"students.json", []byte(`[{"name":"Ana"}]`)}, {"classes.json", []byte(` {"title":"Maths"}`)}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	if jobs.imported.filename != "Imported JSON.zip" || jobs.imported.opts.Format != "json" {
		t.Fatalf("job: %+v", jobs.imported)
	}
	names := zipNames(t, jobs.imported.data)
	if len(names) != 2 || names[0] != "students.json" || names[1] != "classes.json" {
		t.Fatalf("files in the import: %v", names)
	}
}

// One .json file is read as it is, with its own name, and is not collected in a zip.
func TestImportOneJSONFileIsNotBundled(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	w := uploadMany(t, jobs, svc, "json", []upFile{{"students.json", []byte(`[{"name":"Ana"}]`)}})
	if w.Code != http.StatusAccepted || jobs.imported.filename != "students.json" {
		t.Fatalf("status %d, filename %q, body %s", w.Code, jobs.imported.filename, w.Body.String())
	}
}

func TestImportJSONRefusesBadFiles(t *testing.T) {
	good := upFile{"good.json", []byte(`[{"a":1}]`)}
	zipBytes := []byte("PK\x03\x04")
	cases := []struct {
		name  string
		files []upFile
		want  string
	}{
		{"not a json", []upFile{good, {"report.csv", []byte("x")}}, "report.csv is not a JSON file"},
		{"empty", []upFile{good, {"empty.json", nil}}, "empty.json is empty"},
		{"zip renamed json", []upFile{good, {"fake.json", zipBytes}}, "fake.json is not a valid JSON file"},
		{"text that is not json", []upFile{good, {"words.json", []byte("hello")}}, "words.json is not a valid JSON file"},
		{"a number", []upFile{good, {"n.json", []byte("12")}}, "n.json is not a valid JSON file"},
		{"same name twice", []upFile{good, {"GOOD.json", []byte(`[{"a":1}]`)}}, "was added twice"},
		{"json and zip", []upFile{good, {"all.zip", zipBytes}}, "either JSON files or one .zip"},
		{"two zips", []upFile{{"a.zip", zipBytes}, {"b.zip", zipBytes}}, "only one .zip"},
		{"hidden name", []upFile{good, {".hidden.json", []byte(`[{"a":1}]`)}}, "not a valid JSON file name"},
		{"an sbase file", []upFile{good, {"x.sbase.json", []byte(`{"a":1}`)}}, "Sereni Base file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobs, svc := &fakeJobs{}, &capturingTransfer{}
			w := uploadMany(t, jobs, svc, "json", tc.files)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d, body %s", w.Code, w.Body.String())
			}
			if jobs.imported.filename != "" {
				t.Fatal("no job may start")
			}
		})
	}
}

func TestImportJSONConfigReachesTheJob(t *testing.T) {
	jobs, svc := &fakeJobs{}, &capturingTransfer{}
	cfg := `{"tables":{"students":{"columns":[{"column_name":"name","uidt":"text"}],"settings":{"remove_duplicate_records":true,"trim_extra_spaces":false,"remove_empty_rows":false}}}}`
	w := uploadManyWithConfig(t, jobs, svc, "json", cfg, []upFile{{"students.json", []byte(`[{"name":"Ana"}]`)}, {"classes.json", []byte(`[{"t":"x"}]`)}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	got := jobs.imported.opts.Config
	if got == nil || got.Tables["students"].Settings == nil || !got.Tables["students"].Settings.RemoveDuplicateRecords {
		t.Fatalf("config of the job: %+v", got)
	}
}
