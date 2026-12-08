// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package csvutil reads delimited text files (.csv) whose fields are separated by a comma, semicolon, tab or pipe.
package csvutil

import (
	"bufio"
	"bytes"
	stdcsv "encoding/csv"
	"io"
)

// headerPeekBytes is how much of a file is looked at to find its delimiter.
const headerPeekBytes = 4096

var bom = []byte{0xEF, 0xBB, 0xBF}

// candidates are the delimiters a file can use, in the order a tie is settled (the first one wins; the comma is first).
var candidates = []rune{',', ';', '\t', '|'}

// DetectDelimiter finds the delimiter of a file from its first line: the candidate that appears most outside double
// quotes. A tie, or a line with none of them (a single column), gives the comma.
func DetectDelimiter(header []byte) rune {
	header = bytes.TrimPrefix(header, bom)
	if i := bytes.IndexAny(header, "\r\n"); i >= 0 {
		header = header[:i]
	}
	counts := map[rune]int{}
	inQuotes := false
	for _, b := range header {
		if b == '"' {
			inQuotes = !inQuotes
			continue
		}
		if inQuotes {
			continue
		}
		counts[rune(b)]++
	}
	best, bestCount := ',', 0
	for _, c := range candidates {
		if n := counts[c]; n > bestCount {
			best, bestCount = c, n
		}
	}
	return best
}

// OpenReader returns a CSV reader for r. A byte-order mark is dropped and the delimiter is detected from the first
// line. A ragged row is allowed (a short row is padded later) and a bare quote inside a value is tolerated.
func OpenReader(r io.Reader) (*stdcsv.Reader, error) {
	br := bufio.NewReader(r)
	if b, err := br.Peek(len(bom)); err == nil && bytes.Equal(b, bom) {
		_, _ = br.Discard(len(bom))
	}
	first, err := br.Peek(headerPeekBytes)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return nil, err
	}
	cr := stdcsv.NewReader(br)
	cr.Comma = DetectDelimiter(first)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	return cr, nil
}
