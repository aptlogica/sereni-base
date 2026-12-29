// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package middleware

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/gin-gonic/gin"
)

// FileLinks signs the links to stored files in every JSON response, and turns signed links in JSON requests
// back into the form that is stored. Links appear in many places (attachment cells, avatars, base covers, form
// images, rich text), so this is done once for all of them instead of in each handler.
func FileLinks(signer *filelink.Signer) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := stripRequestLinks(c.Request); err != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.Writer = &linkWriter{ResponseWriter: c.Writer, signer: signer, base: requestAddress(c.Request)}
		c.Next()
	}
}

func isJSON(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json")
}

func stripRequestLinks(r *http.Request) error {
	if r.Body == nil || r.Body == http.NoBody || !isJSON(r.Header.Get("Content-Type")) {
		return nil
	}
	body, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		return err
	}
	if filelink.Mentions(body) {
		body = []byte(filelink.Strip(string(body)))
		r.ContentLength = int64(len(body))
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return nil
}

// requestAddress is the address the client used, for servers without FILE_PUBLIC_URL
func requestAddress(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// linkWriter signs the links of JSON bodies. Gin writes a JSON response in one call, so a link is never split
// over two. Downloads (Content-Disposition) are files of the user and are left as they are.
type linkWriter struct {
	gin.ResponseWriter
	signer *filelink.Signer
	base   string
}

func (w *linkWriter) Write(p []byte) (int, error) {
	if !filelink.Mentions(p) || !isJSON(w.Header().Get("Content-Type")) || w.Header().Get("Content-Disposition") != "" {
		return w.ResponseWriter.Write(p)
	}
	w.Header().Del("Content-Length")
	if _, err := w.ResponseWriter.Write([]byte(w.signer.SignAll(string(p), w.base))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *linkWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

// Unwrap lets http.ResponseController reach the connection, e.g. to lift the write deadline of a download
func (w *linkWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
