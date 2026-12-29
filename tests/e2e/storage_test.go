//go:build e2e

package e2e

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The standard test file of antivirus programs, in two parts so that no scanner stops at this source file
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$` + `EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

func file(folder, path string) string { return "/storage/" + folder + "/" + path }

func newFolder(t testing.TB, a *app, name string) {
	t.Helper()
	made := owner(t, "POST", "/base/"+a.id+"/app-storage/folders", object{"name": name})
	if made.status/100 != 2 {
		t.Fatal(made)
	}
}

func storageSettings(t testing.TB, a *app, settings object) {
	t.Helper()
	owner(t, "PATCH", "/base/"+a.id+"/app-storage", settings).must(t, 200)
}

// content is the file's content as the secret key downloads it; "" when there is no file
func content(t testing.TB, a *app, folder, path string) string {
	t.Helper()
	got := fullSecret(a).on(t, a, "GET", file(folder, path), nil)
	if got.status == http.StatusNotFound {
		return ""
	}
	return string(got.must(t, 200).raw)
}

// Reading: the same as records. Writing by hand: a new file, the caller's own one, one of somebody else
var fileWrites = map[string]struct{ create, replaceOwn, replaceOther, deleteOwn, deleteOther int }{
	none: {403, 403, 403, 403, 403},
	own:  {201, 200, 403, 200, 404},
	all:  {201, 200, 200, 200, 200},
}

func TestStorageRules(t *testing.T) {
	storageSettings(t, w.app, object{"enabled": true, "allow_upload": true, "allow_download": true, "allow_delete": true})
	secret := fullSecret(w.app)
	scopes := []string{none, own, all}
	var setup []rule
	for _, read := range scopes {
		for _, write := range scopes {
			folder := "f-" + read + "-" + write
			newFolder(t, w.app, folder)
			setup = append(setup, rule{"tester", folder, all, own}) // so that A and B can put files of their own there
		}
	}
	saveRules(t, w.app, "folder", setup...).must(t, 200)
	for _, r := range setup {
		w.a.api(t, "PUT", file(r.table, "ana.txt"), []byte("of ana")).must(t, 201)
		w.b.api(t, "PUT", file(r.table, "ben.txt"), []byte("of ben")).must(t, 201)
		secret.api(t, "PUT", file(r.table, "nobody.txt"), []byte("of nobody")).must(t, 201)
	}
	var rules []rule
	for _, read := range scopes {
		for _, write := range scopes {
			rules = append(rules, rule{"tester", "f-" + read + "-" + write, read, write})
		}
	}
	saveRules(t, w.app, "folder", rules...).must(t, 200)

	for _, r := range rules {
		t.Run(r.table, func(t *testing.T) {
			read, write := reads[r.read], fileWrites[r.write]
			sees := map[string]string{none: "", own: "ana.txt", all: "ana.txt ben.txt nobody.txt"}[r.read]
			got := w.a.api(t, "GET", "/storage/"+r.table, nil).want(t, read.list)
			if got.status == 200 {
				var files []struct{ Path string }
				got.into(t, &files)
				paths := []string{}
				for _, f := range files {
					paths = append(paths, f.Path)
				}
				if s := strings.Join(paths, " "); s != sees {
					t.Errorf("%s: %q, want %q", got, s, sees)
				}
			}
			w.a.api(t, "GET", file(r.table, "ana.txt"), nil).want(t, read.ownRow)
			w.a.api(t, "GET", file(r.table, "ben.txt"), nil).want(t, read.otherRow)
			w.a.api(t, "GET", file(r.table, "nobody.txt"), nil).want(t, read.otherRow)
			visitor(w.app).api(t, "GET", file(r.table, "ana.txt"), nil).want(t, 403)
			visitor(w.app).api(t, "PUT", file(r.table, "visitor.txt"), []byte("x")).want(t, 403)

			w.a.api(t, "PUT", file(r.table, "new/file.txt"), []byte("new")).want(t, write.create)
			if done := content(t, w.app, r.table, "new/file.txt") == "new"; done != (write.create == 201) {
				t.Errorf("a new file is there: %v", done)
			}
			w.a.api(t, "PUT", file(r.table, "ana.txt"), []byte("changed")).want(t, write.replaceOwn)
			w.a.api(t, "PUT", file(r.table, "ben.txt"), []byte("changed")).want(t, write.replaceOther)
			for name, status := range map[string]int{"ana": write.replaceOwn, "ben": write.replaceOther} {
				want := "of " + name
				if status == 200 {
					want = "changed"
				}
				if got := content(t, w.app, r.table, name+".txt"); got != want {
					t.Errorf("%s.txt holds %q, want %q", name, got, want)
				}
			}
			w.a.api(t, "DELETE", file(r.table, "ana.txt"), nil).want(t, write.deleteOwn)
			w.a.api(t, "DELETE", file(r.table, "ben.txt"), nil).want(t, write.deleteOther)
			for name, status := range map[string]int{"ana": write.deleteOwn, "ben": write.deleteOther} {
				if gone := content(t, w.app, r.table, name+".txt") == ""; gone != (status == 200) {
					t.Errorf("%s.txt is gone: %v", name, gone)
				}
			}
		})
	}
}

func TestStorageSettings(t *testing.T) {
	a := w.other
	secret := fullSecret(a)
	do := func(method, path string, body any) answer { t.Helper(); return secret.on(t, a, method, path, body) }
	storageSettings(t, a, object{"enabled": true, "allow_upload": true, "allow_download": true, "allow_delete": true, "max_file_mb": 1})
	newFolder(t, a, "docs")
	do("PUT", file("docs", "a.txt"), []byte("hello")).want(t, 201)
	do("PUT", file("missing", "a.txt"), []byte("hello")).want(t, 404)

	do("PUT", file("docs", "big.txt"), bytes.Repeat([]byte("a"), 1<<20+1)).want(t, 413, "payload_too_large")
	do("PUT", file("docs", "virus.txt"), []byte(eicar)).want(t, 422)
	if content(t, a, "docs", "virus.txt") != "" {
		t.Error("the infected file was stored")
	}
	storageSettings(t, a, object{"allowed_types": list{"image/png"}})
	do("PUT", file("docs", "b.txt"), []byte("hello")).want(t, 422)
	storageSettings(t, a, object{"allowed_types": list{}})

	for name, call := range map[string]func() answer{
		"allow_upload":   func() answer { return do("PUT", file("docs", "b.txt"), []byte("x")) },
		"allow_download": func() answer { return do("GET", file("docs", "a.txt"), nil) },
		"allow_delete":   func() answer { return do("DELETE", file("docs", "a.txt"), nil) },
		"enabled":        func() answer { return do("GET", "/storage/docs", nil) },
	} {
		storageSettings(t, a, object{name: false})
		call().want(t, 403, "feature_disabled")
		storageSettings(t, a, object{name: true})
	}

	// Links without a key
	var linked struct{ URL string }
	do("GET", file("docs", "a.txt")+"?link=true", nil).must(t, 200).into(t, &linked)
	opened := send(t, "anyone with the link", "GET", linked.URL, nil, nil).want(t, 200)
	if string(opened.raw) != "hello" {
		t.Errorf("the link gave %q", opened.raw)
	}
	nobody := caller{name: "no key"}
	nobody.on(t, a, "GET", "/files/docs/a.txt", nil).want(t, 403)
	send(t, "a changed link", "GET", strings.Replace(linked.URL, "sig=", "sig=x", 1), nil, nil).want(t, 403)
	owner(t, "PATCH", "/base/"+a.id+"/app-storage/folders/docs", object{"public": true}).must(t, 200)
	nobody.on(t, a, "GET", "/files/docs/a.txt", nil).want(t, 200)
	owner(t, "PATCH", "/base/"+a.id+"/app-storage/folders/docs", object{"public": false}).must(t, 200)
	nobody.on(t, a, "GET", "/files/docs/a.txt", nil).want(t, 403)

	// Pages
	for i := range 5 {
		do("PUT", file("docs", fmt.Sprintf("pages/%d.txt", i)), []byte("x")).must(t, 201)
	}
	seen, cursor := 0, ""
	for {
		page := do("GET", "/storage/docs?prefix=pages/&limit=2&cursor="+cursor, nil).must(t, 200)
		var files []struct{ Path string }
		page.into(t, &files)
		seen += len(files)
		if cursor = page.Meta.NextCursor; cursor == "" {
			break
		}
	}
	if seen != 5 {
		t.Errorf("the pages hold %d files, want 5", seen)
	}
}
