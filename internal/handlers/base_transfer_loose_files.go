// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package handlers

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path"
	"strings"

	csvformat "github.com/aptlogica/sereni-base/internal/services/transfer/adapter/csv"
	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/jsonfmt"
)

// looseSniffBytes is how much of a file is read to tell a text file from a renamed binary one
const looseSniffBytes = 8192

// errLooseFilesTooLarge is the problem bundleLooseFiles reports when the files together are over the limit
const errLooseFilesTooLarge = "the files are too large"

// looseKind describes a kind of file that an import takes several of at once, instead of one zip: the extension, how it
// is named in a message, the name of the base made from several of them, and whether one file alone is also collected in
// a zip (a csv import reads a single file as a zip of one; a json import reads a single file directly).
type looseKind struct {
	ext        string
	label      string
	importName string
	bundleOne  bool
}

var (
	csvFiles  = looseKind{ext: ".csv", label: "CSV", importName: "Imported CSV", bundleOne: true}
	jsonFiles = looseKind{ext: ".json", label: "JSON", importName: "Imported JSON"}
)

// looseKindOf is the kind of loose files a format takes, and false for a format that takes one file
func looseKindOf(format string) (looseKind, bool) {
	switch format {
	case csvformat.Name:
		return csvFiles, true
	case jsonfmt.Name:
		return jsonFiles, true
	}
	return looseKind{}, false
}

// fileBaseName is the name of an uploaded file without the folders of its path
func fileBaseName(name string) string {
	return path.Base(strings.ReplaceAll(name, "\\", "/"))
}

// fileProblem says why an uploaded file is not a usable file of this kind, or "" when it is. The same rules are applied
// by the import dialog before it uploads anything; this is the check that is trusted.
func (k looseKind) fileProblem(name string, size int64, head []byte) string {
	base := fileBaseName(name)
	lower := strings.ToLower(base)
	if !strings.HasSuffix(lower, k.ext) {
		return fmt.Sprintf("%s is not a %s file. Only %s files or a .zip are supported.", base, k.label, k.ext)
	}
	if size == 0 {
		return fmt.Sprintf("%s is empty.", base)
	}
	// a name starting with a dot is skipped when the files are read, so it would be silently left out
	if strings.HasPrefix(base, ".") {
		return fmt.Sprintf("%s is not a valid %s file name.", base, k.label)
	}
	if bytes.HasPrefix(head, []byte("PK")) || bytes.IndexByte(head, 0) >= 0 {
		return fmt.Sprintf("%s is not a valid %s file.", base, k.label)
	}
	if k.ext == jsonfmt.Extension {
		if strings.HasSuffix(lower, ".sbase.json") {
			return fmt.Sprintf("%s is a Sereni Base file: import it with the sbase format.", base)
		}
		// a table is an array of rows or one object, so the text starts with [ or {
		text := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
		if len(text) == 0 || (text[0] != '[' && text[0] != '{') {
			return fmt.Sprintf("%s is not a valid JSON file.", base)
		}
	}
	return ""
}

// uploadKind sorts the files of an import: zips are a zip import, files of this kind are loose files. It returns the
// problem when the choice is not allowed: a mix, or more than one zip. A choice of one file counts as loose (to be
// collected in a zip) only for a kind that bundles one file; otherwise it is read as it is.
func (k looseKind) uploadKind(files []*multipart.FileHeader) (loose bool, problem string) {
	zips, others := 0, 0
	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f.Filename), ".zip") {
			zips++
		} else {
			others++
		}
	}
	switch {
	case zips > 1:
		return false, "Choose only one .zip."
	case zips == 1 && others > 0:
		return false, fmt.Sprintf("Choose either %s files or one .zip, not both.", k.label)
	}
	return zips == 0 && (k.bundleOne || len(files) > 1), ""
}

// bundleLooseFiles checks every loose file and collects them in one temporary file in the container the adapter reads,
// so a set of files goes through exactly the flow of a zip of files. It returns the open file (the caller closes and
// removes it), its size and the name to import it under: the name of the file for one file, the kind's own name (for
// example "Imported CSV") for several. A problem is returned for the first file that is not usable, and nothing is
// imported then.
func (k looseKind) bundleLooseFiles(files []*multipart.FileHeader, limit int64) (tmp *os.File, size int64, name, problem string, err error) {
	var total int64
	seen := map[string]bool{}
	for _, f := range files {
		total += f.Size
		base := fileBaseName(f.Filename)
		key := strings.ToLower(base)
		if seen[key] {
			return nil, 0, "", fmt.Sprintf("%s was added twice.", base), nil
		}
		seen[key] = true
	}
	if total > limit {
		return nil, 0, "", errLooseFilesTooLarge, nil
	}

	tmp, err = os.CreateTemp("", "sbase-import-files-*.zip")
	if err != nil {
		return nil, 0, "", "", err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	zw := zip.NewWriter(tmp)
	for _, f := range files {
		src, openErr := f.Open()
		if openErr != nil {
			cleanup()
			return nil, 0, "", "", openErr
		}
		head := make([]byte, looseSniffBytes)
		n, _ := io.ReadFull(src, head)
		head = head[:n]
		if p := k.fileProblem(f.Filename, f.Size, head); p != "" {
			_ = src.Close()
			cleanup()
			return nil, 0, "", p, nil
		}
		w, createErr := zw.Create(fileBaseName(f.Filename))
		if createErr == nil {
			if _, createErr = w.Write(head); createErr == nil {
				_, createErr = io.Copy(w, src)
			}
		}
		_ = src.Close()
		if createErr != nil {
			cleanup()
			return nil, 0, "", "", createErr
		}
	}
	if err = zw.Close(); err != nil {
		cleanup()
		return nil, 0, "", "", err
	}
	info, err := tmp.Stat()
	if err != nil {
		cleanup()
		return nil, 0, "", "", err
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, 0, "", "", err
	}

	name = k.importName + ".zip"
	if len(files) == 1 {
		one := fileBaseName(files[0].Filename)
		name = one[:len(one)-len(k.ext)] + ".zip"
	}
	return tmp, info.Size(), name, "", nil
}
