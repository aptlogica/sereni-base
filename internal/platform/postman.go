// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

// GET /postman.json: the base's spec (openapi.json) as a Postman collection (v2.1), to import in Postman. One
// folder per tag; each request has its path, query and header parameters and an example body. The address is
// the {{baseUrl}} variable, the API key {{apiKey}}, and the token of an app user {{accessToken}}.
func (a *API) postmanCollection(c *gin.Context) {
	base := currentBase(c)
	spec, err := a.spec(c, base)
	if err != nil {
		respondError(c, err)
		return
	}
	var doc schemaObject
	if err := json.Unmarshal(spec.body, &doc); err != nil {
		respondError(c, err)
		return
	}
	body, err := json.MarshalIndent(postmanFromSpec(doc, requestOrigin(c)+"/api/v1/"+base.PublicID), "", "  ")
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Header("Content-Disposition", `attachment; filename="`+base.PublicID+`.postman_collection.json"`)
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// requestOrigin is the scheme and host the caller used, behind a proxy too
func requestOrigin(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if p := c.GetHeader("X-Forwarded-Proto"); p != "" {
		scheme = strings.TrimSpace(strings.Split(p, ",")[0])
	}
	host := c.Request.Host
	if h := c.GetHeader("X-Forwarded-Host"); h != "" {
		host = strings.TrimSpace(strings.Split(h, ",")[0])
	}
	return scheme + "://" + host
}

// postmanSchema is the format Postman reads
const postmanSchema = "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"

var postmanMethods = []string{"get", "post", "put", "patch", "delete"}

// postmanFromSpec builds the collection from an OpenAPI 3 document
func postmanFromSpec(doc schemaObject, baseURL string) schemaObject {
	p := postman{doc: doc}
	info, _ := doc["info"].(schemaObject)
	title, _ := info["title"].(string)
	description, _ := info["description"].(string)

	folders := map[string][]any{}
	var order []string
	paths, _ := doc["paths"].(schemaObject)
	for _, path := range sortedKeys(paths) {
		item, _ := paths[path].(schemaObject)
		shared := asList(item["parameters"])
		for _, method := range postmanMethods {
			op, ok := item[method].(schemaObject)
			if !ok {
				continue
			}
			tag := "Other"
			if tags := asList(op["tags"]); len(tags) > 0 {
				if t, ok := tags[0].(string); ok {
					tag = t
				}
			}
			if _, seen := folders[tag]; !seen {
				order = append(order, tag)
			}
			folders[tag] = append(folders[tag], p.request(path, method, op, shared))
		}
	}

	// Folders in the spec's tag order, then any others
	var items []any
	done := map[string]bool{}
	for _, t := range asList(doc["tags"]) {
		tag, _ := t.(schemaObject)
		name, _ := tag["name"].(string)
		if reqs, ok := folders[name]; ok && !done[name] {
			folder := schemaObject{"name": name, "item": reqs}
			if d, ok := tag["description"].(string); ok && d != "" {
				folder["description"] = d
			}
			items = append(items, folder)
			done[name] = true
		}
	}
	for _, name := range order {
		if !done[name] {
			items = append(items, schemaObject{"name": name, "item": folders[name]})
		}
	}

	return schemaObject{
		"info": schemaObject{"name": title, "description": description, "schema": postmanSchema},
		// Every request sends the API key; one that needs no key says so itself
		"auth": schemaObject{"type": "apikey", "apikey": []any{
			schemaObject{"key": "key", "value": "X-Api-Key", "type": "string"},
			schemaObject{"key": "value", "value": "{{apiKey}}", "type": "string"},
			schemaObject{"key": "in", "value": "header", "type": "string"},
		}},
		"variable": []any{
			schemaObject{"key": "baseUrl", "value": baseURL, "type": "string"},
			schemaObject{"key": "apiKey", "value": "", "type": "string", "description": "A public key (pk_live_...) or, from a server, a secret key (sk_live_...) of the base"},
			schemaObject{"key": "accessToken", "value": "", "type": "string", "description": "The access_token of Log in, to act as that app user"},
		},
		"item": items,
	}
}

type postman struct{ doc schemaObject }

// request is one operation as a Postman request
func (p postman) request(path, method string, op schemaObject, shared []any) schemaObject {
	name, _ := op["summary"].(string)
	if name == "" {
		name, _ = op["operationId"].(string)
	}
	if name == "" {
		name = strings.ToUpper(method) + " " + path
	}

	var pathVars, query, headers []any
	for _, raw := range append(append([]any{}, shared...), asList(op["parameters"])...) {
		param := p.resolve(raw)
		pname, _ := param["name"].(string)
		if pname == "" {
			continue
		}
		desc, _ := param["description"].(string)
		value := ""
		if ex := p.example(param["schema"], 0); ex != nil {
			if s, ok := ex.(string); ok {
				value = s
			} else if b, err := json.Marshal(ex); err == nil {
				value = string(b)
			}
		}
		if ex, ok := param["example"]; ok {
			value = toText(ex)
		}
		required, _ := param["required"].(bool)
		entry := schemaObject{"key": pname, "value": value, "description": desc}
		switch param["in"] {
		case "path":
			pathVars = append(pathVars, entry)
		case "query":
			// Optional ones are there to switch on
			entry["disabled"] = !required
			query = append(query, entry)
		case "header":
			entry["disabled"] = !required
			headers = append(headers, entry)
		}
	}

	// Path: {record} -> :record, as Postman writes path variables
	segments := []string{}
	for _, s := range strings.Split(strings.Trim(path, "/"), "/") {
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			s = ":" + strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
		}
		segments = append(segments, s)
	}
	raw := "{{baseUrl}}/" + strings.Join(segments, "/")
	if len(query) > 0 {
		var parts []string
		for _, q := range query {
			if entry := q.(schemaObject); entry["disabled"] != true {
				parts = append(parts, entry["key"].(string)+"="+entry["value"].(string))
			}
		}
		if len(parts) > 0 {
			raw += "?" + strings.Join(parts, "&")
		}
	}
	url := schemaObject{"raw": raw, "host": []any{"{{baseUrl}}"}, "path": toAny(segments)}
	if len(query) > 0 {
		url["query"] = query
	}
	if len(pathVars) > 0 {
		url["variable"] = pathVars
	}

	req := schemaObject{"method": strings.ToUpper(method), "url": url}
	desc, _ := op["description"].(string)
	if desc != "" {
		req["description"] = desc
	}

	// Security: none, the key alone, or the key with an app user's token
	security, hasOwn := op["security"]
	if hasOwn && len(asList(security)) == 0 {
		req["auth"] = schemaObject{"type": "noauth"}
	} else {
		reqs := asList(security)
		if !hasOwn {
			reqs = asList(p.doc["security"])
		}
		if usesScheme(reqs, "UserToken") {
			// Switch it on to act as an app user
			headers = append(headers, schemaObject{"key": "Authorization", "value": "Bearer {{accessToken}}", "disabled": true,
				"description": "The access_token of Log in, to act as that app user"})
		}
	}

	if body := p.body(op["requestBody"]); body != nil {
		if ct, ok := body["_contentType"].(string); ok {
			delete(body, "_contentType")
			if ct != "" {
				headers = append(headers, schemaObject{"key": "Content-Type", "value": ct})
			}
		}
		req["body"] = body
	}
	if len(headers) > 0 {
		req["header"] = headers
	}
	return schemaObject{"name": name, "request": req}
}

// body is the example body of a request: JSON, form data, or a file
func (p postman) body(raw any) schemaObject {
	rb := p.resolve(raw)
	content, _ := rb["content"].(schemaObject)
	if len(content) == 0 {
		return nil
	}
	if media, ok := content["application/json"].(schemaObject); ok {
		var ex any
		if v, ok := media["example"]; ok {
			ex = v
		} else if exs, ok := media["examples"].(schemaObject); ok {
			for _, k := range sortedKeys(exs) {
				if e, ok := p.resolve(exs[k])["value"]; ok {
					ex = e
					break
				}
			}
		}
		if ex == nil {
			ex = p.example(media["schema"], 0)
		}
		text, _ := json.MarshalIndent(ex, "", "  ")
		return schemaObject{"mode": "raw", "raw": string(text), "options": schemaObject{"raw": schemaObject{"language": "json"}},
			"_contentType": "application/json"}
	}
	if media, ok := content["multipart/form-data"].(schemaObject); ok {
		schema := p.resolve(media["schema"])
		props, _ := schema["properties"].(schemaObject)
		var fields []any
		for _, k := range sortedKeys(props) {
			prop := p.resolve(props[k])
			if prop["format"] == "binary" {
				fields = append(fields, schemaObject{"key": k, "type": "file", "src": ""})
			} else {
				fields = append(fields, schemaObject{"key": k, "type": "text", "value": toText(p.example(prop, 0))})
			}
		}
		return schemaObject{"mode": "formdata", "formdata": fields, "_contentType": ""}
	}
	// Anything else (a file's bytes): send a file
	for _, ct := range sortedKeys(content) {
		return schemaObject{"mode": "file", "file": schemaObject{"src": ""}, "_contentType": ct}
	}
	return nil
}

// resolve follows a local $ref
func (p postman) resolve(raw any) schemaObject {
	obj, _ := raw.(schemaObject)
	for i := 0; i < 10 && obj != nil; i++ {
		ref, ok := obj["$ref"].(string)
		if !ok || !strings.HasPrefix(ref, "#/") {
			return obj
		}
		var cur any = p.doc
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			m, _ := cur.(schemaObject)
			cur = m[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]
		}
		obj, _ = cur.(schemaObject)
	}
	return obj
}

// example makes a value of the schema: its example, default or first enum value, else one built from its type
func (p postman) example(raw any, depth int) any {
	s := p.resolve(raw)
	if s == nil || depth > 6 {
		return nil
	}
	if v, ok := s["example"]; ok {
		return v
	}
	if v, ok := s["default"]; ok {
		return v
	}
	if enum := asList(s["enum"]); len(enum) > 0 {
		return enum[0]
	}
	if all := asList(s["allOf"]); len(all) > 0 {
		merged := schemaObject{}
		for _, part := range all {
			if m, ok := p.example(part, depth+1).(schemaObject); ok {
				for k, v := range m {
					merged[k] = v
				}
			}
		}
		return merged
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if alts := asList(s[key]); len(alts) > 0 {
			return p.example(alts[0], depth+1)
		}
	}
	typ, _ := s["type"].(string)
	if list, ok := s["type"].([]any); ok && len(list) > 0 {
		typ, _ = list[0].(string)
	}
	switch {
	case typ == "object" || (typ == "" && s["properties"] != nil):
		props, _ := s["properties"].(schemaObject)
		keys := sortedKeys(props)
		// Large objects: the required fields only
		if req := asList(s["required"]); len(req) > 0 && len(keys) > 8 {
			keys = nil
			for _, r := range req {
				if k, ok := r.(string); ok {
					keys = append(keys, k)
				}
			}
		}
		out := schemaObject{}
		for _, k := range keys {
			prop := p.resolve(props[k])
			if ro, _ := prop["readOnly"].(bool); ro {
				continue
			}
			out[k] = p.example(prop, depth+1)
		}
		return out
	case typ == "array":
		if item := p.example(s["items"], depth+1); item != nil {
			return []any{item}
		}
		return []any{}
	case typ == "integer", typ == "number":
		return 0
	case typ == "boolean":
		return false
	case typ == "string":
		switch s["format"] {
		case "date-time":
			return "2026-01-01T00:00:00Z"
		case "date":
			return "2026-01-01"
		case "email":
			return "user@example.com"
		case "uuid":
			return "00000000-0000-0000-0000-000000000000"
		case "uri", "url":
			return "https://example.com"
		}
		return "string"
	}
	return nil
}

func usesScheme(reqs []any, name string) bool {
	for _, r := range reqs {
		if m, ok := r.(schemaObject); ok {
			if _, ok := m[name]; ok {
				return true
			}
		}
	}
	return false
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func sortedKeys(m schemaObject) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func toText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	}
	b, _ := json.Marshal(v)
	return string(b)
}
