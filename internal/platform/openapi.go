// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	apiplatform "github.com/aptlogica/sereni-base/docs/api-platform"
	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
)

// openAPIBaseYAML is docs/api-platform/openapi.yaml, embedded by that package. Its components and schema
// paths are reused as they are; its generic records paths are the templates of every table's paths.
var openAPIBaseYAML = apiplatform.OpenAPIYAML

var (
	openAPIBaseOnce sync.Once
	openAPIBaseJSON []byte
	openAPIBaseErr  error
)

// openAPIBase returns a fresh copy of the generic spec
func openAPIBase() (schemaObject, error) {
	openAPIBaseOnce.Do(func() {
		var doc schemaObject
		if openAPIBaseErr = yaml.Unmarshal(openAPIBaseYAML, &doc); openAPIBaseErr == nil {
			openAPIBaseJSON, openAPIBaseErr = json.Marshal(doc)
		}
	})
	if openAPIBaseErr != nil {
		return nil, openAPIBaseErr
	}
	var doc schemaObject
	err := json.Unmarshal(openAPIBaseJSON, &doc)
	return doc, err
}

const (
	genericTablePath = "/tables/{table}"
	schemasPrefix    = "#/components/schemas/"
	loginTag         = "App login"
)

// The generic records paths, by what follows the table in the path
var recordsPathSuffixes = []string{"/records", "/records/query", "/records/aggregate", "/records/{record}", "/records/delete"}

// cachedSpec is a built spec and its ETag
type cachedSpec struct {
	body []byte
	etag string
}

// GET /openapi.json: the base's spec, with typed paths and records for every table.
// It is the spec itself, not wrapped in the envelope, so tools can read it directly.
func (a *API) openAPISpec(c *gin.Context) {
	spec, err := a.spec(c, currentBase(c))
	if err != nil {
		respondError(c, err)
		return
	}
	c.Header("ETag", spec.etag)
	c.Header("Cache-Control", "no-cache")
	if c.GetHeader("If-None-Match") == spec.etag {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", spec.body)
}

// spec returns the built spec, cached with the rest of the schema until schema_version changes
func (a *API) spec(ctx context.Context, base baseRef) (cachedSpec, error) {
	snap := a.schemas.snapshot(base)
	snap.mu.Lock()
	cached := snap.spec
	snap.mu.Unlock()
	if cached != nil {
		return *cached, nil
	}

	body, err := a.buildSpec(ctx, base)
	if err != nil {
		return cachedSpec{}, err
	}
	sum := sha256.Sum256(body)
	built := cachedSpec{body: body, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	snap.mu.Lock()
	snap.spec = &built
	snap.mu.Unlock()
	return built, nil
}

// specBuilder adds the tables of a base to a copy of the generic spec
type specBuilder struct {
	a         *API
	base      baseRef
	doc       schemaObject
	paths     schemaObject
	schemas   schemaObject
	templates map[string]schemaObject
	tags      []any
	tagNames  map[string]bool
}

func (a *API) buildSpec(ctx context.Context, base baseRef) ([]byte, error) {
	doc, err := openAPIBase()
	if err != nil {
		return nil, err
	}
	info := child(doc, "info")
	info["title"] = "SereniBase Base API: " + base.PublicID
	doc["servers"] = []any{schemaObject{"url": "/api/v1/" + base.PublicID}}

	b := &specBuilder{
		a: a, base: base, doc: doc,
		paths:     child(doc, "paths"),
		schemas:   child(child(doc, "components"), "schemas"),
		templates: map[string]schemaObject{},
		tagNames:  map[string]bool{},
	}
	for _, suffix := range recordsPathSuffixes {
		b.templates[suffix] = child(b.paths, genericTablePath+suffix)
		delete(b.paths, genericTablePath+suffix)
	}
	// Keep the App login, User management and Storage tags; the generic Records tag gives way to one tag per table
	if tags, ok := doc["tags"].([]any); ok {
		for _, t := range tags {
			if tag, ok := t.(schemaObject); ok && (tag["name"] == loginTag || tag["name"] == userManagementTag || tag["name"] == storageTag) {
				b.tags = append(b.tags, tag)
			}
		}
	}

	tables, err := a.tables(ctx, base)
	if err != nil {
		return nil, err
	}
	tableNames := nameCounts(tables, func(x *tableInfo) string { return x.Title })
	for _, table := range tables {
		tablePath := "/tables/" + pathSegment(table.Title, table.ID, PrefixTable, tableNames)
		if err := b.addTable(ctx, table, tablePath); err != nil {
			return nil, err
		}
	}
	doc["tags"] = b.tags
	if !base.Settings.BaseManagement.Enabled {
		stripFeature(doc, "x-base-management", baseManagementTag)
	}
	if !base.Settings.UserManagement.Enabled {
		stripFeature(doc, "x-user-management", userManagementTag)
	}
	return json.Marshal(doc)
}

func nameCounts[T any](items []T, name func(T) string) map[string]int {
	counts := map[string]int{}
	for _, item := range items {
		counts[name(item)]++
	}
	return counts
}

// pathSegment is the name, URL-encoded, or the ID when the name is shared (it would be ambiguous), empty,
// or looks like an ID
func pathSegment(name, id, prefix string, counts map[string]int) string {
	if name == "" || counts[name] > 1 || strings.HasPrefix(name, prefix) {
		return EncodeUUID(prefix, id)
	}
	return url.PathEscape(name)
}

// addTable adds the table's record types and its records paths
func (b *specBuilder) addTable(ctx context.Context, table *tableInfo, tablePath string) error {
	fields, err := b.a.fields(ctx, b.base, table)
	if err != nil {
		return err
	}
	tid := EncodeUUID(PrefixTable, table.ID)
	keys := fieldKeys(fields, false)

	read, write, bulkWrite := schemaObject{}, schemaObject{}, schemaObject{}
	// id, created_at and updated_at are always returned; select accepts them too
	selectable := []string{refID, refCreatedAt, refUpdatedAt}
	var sortable, filterable, aggregatable []string
	for _, f := range fields {
		key := keys[f]
		selectable = append(selectable, key)
		if f.Type == typeLookup {
			// No key of its own (its values are inside the link field's objects), but it filters and groups
			filterable = append(filterable, fmt.Sprintf("- `%s` (lookup): the operators of the looked-up field; matches records with a linked record where it holds", key))
			aggregatable = append(aggregatable, fmt.Sprintf("- `%s` (lookup): group_by, by the looked-up value, when that field can be grouped (a record counts in each group it belongs to)", key))
			continue
		}
		var s schemaObject
		if f.Type == typeLinks {
			linkRef, err := b.addLinkRef(ctx, tid, fields, f)
			if err != nil {
				return err
			}
			s = schemaObject{"type": "array", "items": schemaRef(linkRef)}
		} else {
			s = fieldSchema(f)
		}
		about := fmt.Sprintf("%s field, %s.", f.APIType(), f.PublicID())
		if extra, ok := s["description"].(string); ok {
			about += " " + extra
		}
		s["description"] = about
		if f.ReadOnly {
			s["readOnly"] = true
		} else if f.Type == typeLinks {
			ls := linkWriteSchema(f)
			ls["description"] = about + " Record IDs, or objects with an id. Only when writing one record."
			write[key] = ls
		} else {
			write[key] = s
			bulkWrite[key] = s
		}
		read[key] = s

		if !unsortable(f) {
			sortable = append(sortable, "`"+key+"`")
		}
		if ops := filterOperators(f); len(ops) > 0 {
			filterable = append(filterable, fmt.Sprintf("- `%s`: %s", key, strings.Join(ops, ", ")))
		}
		if uses := aggregateUses(aggregateKind(f)); uses != "" {
			aggregatable = append(aggregatable, fmt.Sprintf("- `%s`: %s", key, uses))
		}
	}

	title := table.Title
	b.schemas["Fields_"+tid] = schemaObject{"type": "object", "title": title + " fields", "properties": read,
		"description": "Values of " + title + " by field name. Fields that share a name are keyed by their ID."}
	b.schemas["FieldsWrite_"+tid] = schemaObject{"type": "object", "title": title + " fields (write)", "properties": write}
	b.schemas["FieldsBulkWrite_"+tid] = schemaObject{"type": "object", "title": title + " fields (bulk write)", "properties": bulkWrite,
		"description": "Link fields can't be set in bulk writes."}
	b.schemas["FieldsInput_"+tid] = fieldsInput("FieldsWrite_" + tid)
	b.schemas["FieldsBulkInput_"+tid] = fieldsInput("FieldsBulkWrite_" + tid)
	b.schemas["Record_"+tid] = schemaObject{
		"type": "object", "title": title + " record",
		"required": []string{"id", "fields", "created_at", "updated_at"},
		"properties": schemaObject{
			"id":         schemaRef(recordIDRef),
			"key":        schemaRef(schemasPrefix + "RecordKey"),
			"fields":     schemaRef(schemasPrefix + "Fields_" + tid),
			"created_at": schemaObject{"type": "string", "format": "date-time"},
			"updated_at": schemaObject{"type": "string", "format": "date-time"},
		},
	}

	tag := table.Title
	if b.tagNames[tag] {
		tag += " (" + tid + ")"
	}
	b.tagNames[tag] = true
	b.tags = append(b.tags, schemaObject{"name": tag, "description": "Records of table " + tid})

	refs := map[string]string{
		schemasPrefix + "Record":      schemasPrefix + "Record_" + tid,
		schemasPrefix + "FieldsInput": schemasPrefix + "FieldsInput_" + tid,
		schemasPrefix + "Fields":      schemasPrefix + "FieldsBulkWrite_" + tid, // only the bulk update uses it
	}
	for _, suffix := range recordsPathSuffixes {
		item := copyObject(b.templates[suffix])
		replaceRefs(item, refs)
		item["parameters"] = withoutTableParams(item["parameters"])
		for _, method := range []string{"get", "post", "patch", "delete"} {
			op := child(item, method)
			if op == nil {
				continue
			}
			op["operationId"] = fmt.Sprintf("%s_%s", op["operationId"], tid)
			op["tags"] = []any{tag}
			if body := child(child(child(op, "requestBody"), "content"), "application/json"); body != nil {
				delete(body, "examples") // the generic examples use made-up fields
			}
		}
		if suffix == "/records" {
			// Bulk creates can't set links
			if oneOf, ok := child(child(child(child(child(item, "post"), "requestBody"), "content"), "application/json"), "schema")["oneOf"].([]any); ok && len(oneOf) == 2 {
				child(child(oneOf[1].(schemaObject), "properties"), "records")["items"] = schemaRef(schemasPrefix + "FieldsBulkInput_" + tid)
			}
			describeListParams(child(item, "get"), selectable, sortable, filterable)
		}
		if suffix == "/records/query" {
			describeQuery(child(item, "post"), sortable, filterable)
		}
		if suffix == "/records/aggregate" {
			describeAggregate(child(item, "post"), aggregatable)
		}
		b.paths[tablePath+suffix] = item
	}
	return nil
}

// addLinkRef adds the schema of a link field's objects: the linked record's id and the lookups through the link
func (b *specBuilder) addLinkRef(ctx context.Context, tid string, fields []*field, link *field) (string, error) {
	targets, keys, err := b.a.linkObjectKeys(ctx, b.base, fields, link)
	if err != nil {
		return "", err
	}
	props := schemaObject{"id": schemaRef(recordIDRef)}
	for _, tf := range targets {
		s := fieldSchema(tf)
		s["description"] = fmt.Sprintf("Lookup of %q (%s field, %s) in the linked record.", tf.Name, tf.APIType(), tf.PublicID())
		props[keys[tf]] = s
	}
	name := "LinkRef_" + tid + "_" + link.PublicID()
	b.schemas[name] = schemaObject{"type": "object", "title": link.Name + " link", "required": []string{"id"}, "properties": props}
	return schemasPrefix + name, nil
}

func fieldsInput(fieldsSchema string) schemaObject {
	return schemaObject{
		"type": "object", "additionalProperties": false, "required": []string{"fields"},
		"properties": schemaObject{"fields": schemaRef(schemasPrefix + fieldsSchema)},
	}
}

// describeListParams fills the list operation's select, sort and filter parameters with the table's fields
func describeListParams(op schemaObject, selectable, sortable, filterable []string) {
	params, _ := op["parameters"].([]any)
	for _, p := range params {
		param, ok := p.(schemaObject)
		if !ok {
			continue
		}
		switch param["name"] {
		case "select":
			items := schemaObject{"type": "string"}
			if len(selectable) > 0 {
				items["enum"] = selectable
			}
			param["schema"] = schemaObject{"type": "array", "items": items}
			param["style"] = "form"
			param["explode"] = false
			delete(param, "example")
		case "sort":
			param["description"] = fmt.Sprintf("%s\n\nSortable: `id`, `created_at`, `updated_at`", param["description"])
			if len(sortable) > 0 {
				param["description"] = fmt.Sprintf("%s, %s", param["description"], strings.Join(sortable, ", "))
			}
			param["description"] = fmt.Sprintf("%s.", param["description"])
		case "filter":
			text := "`filter[Field]=value` (equals) or `filter[Field][operator]=value`. `id`, `created_at` and `updated_at` " +
				"take eq, neq, gt, gte, lt, lte, in and is_null."
			if len(filterable) > 0 {
				text += " Operators by field:\n\n" + strings.Join(filterable, "\n")
			}
			param["description"] = text
			delete(param, "example")
		case "where":
			param["description"] = fmt.Sprintf("%s\n\nFields take the same operators as in `filter`.", param["description"])
		}
	}
}

// describeQuery adds the table's filterable and sortable fields to POST /records/query
func describeQuery(op schemaObject, sortable, filterable []string) {
	if op == nil {
		return
	}
	text := fmt.Sprint(op["description"])
	if len(filterable) > 0 {
		text += "\n\nOperators by field (`id`, `created_at` and `updated_at` take eq, neq, gt, gte, lt, lte, in and is_null):\n\n" +
			strings.Join(filterable, "\n")
	}
	text += "\n\nSortable: `id`, `created_at`, `updated_at`"
	if len(sortable) > 0 {
		text += ", " + strings.Join(sortable, ", ")
	}
	op["description"] = text + "."
}

// describeAggregate adds what each field of the table can be used for to POST /records/aggregate
func describeAggregate(op schemaObject, aggregatable []string) {
	if op == nil {
		return
	}
	text := fmt.Sprint(op["description"]) + "\n\nFields of this table (`count` needs none; `created_at` and `updated_at`: " +
		aggregateUses(kindDateTime) + "):"
	if len(aggregatable) == 0 {
		text += " none of the fields can be grouped or aggregated."
	} else {
		text += "\n\n" + strings.Join(aggregatable, "\n")
	}
	op["description"] = text
}

// withoutTableParams drops the base and table path parameters: a table's paths name them
func withoutTableParams(raw any) []any {
	params, _ := raw.([]any)
	out := []any{}
	for _, p := range params {
		if param, ok := p.(schemaObject); ok {
			if r := param["$ref"]; r == "#/components/parameters/Base" || r == "#/components/parameters/Table" {
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// replaceRefs rewrites the $ref values found in the map, at any depth
func replaceRefs(v any, refs map[string]string) {
	switch x := v.(type) {
	case schemaObject:
		if r, ok := x["$ref"].(string); ok {
			if to, ok := refs[r]; ok {
				x["$ref"] = to
			}
		}
		for _, item := range x {
			replaceRefs(item, refs)
		}
	case []any:
		for _, item := range x {
			replaceRefs(item, refs)
		}
	}
}

// child returns the object under key, or nil
func child(m schemaObject, key string) schemaObject {
	c, _ := m[key].(schemaObject)
	return c
}

// copyObject deep-copies an object decoded from JSON
func copyObject(m schemaObject) schemaObject {
	out := make(schemaObject, len(m))
	for k, v := range m {
		out[k] = copyValue(v)
	}
	return out
}

func copyValue(v any) any {
	switch x := v.(type) {
	case schemaObject:
		return copyObject(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = copyValue(item)
		}
		return out
	}
	return v
}

// The tags of the paths in the generic spec that a base lists only while the feature is on for it
const (
	baseManagementTag = "Base management"
	userManagementTag = "User management"
)

const storageTag = "Storage"

// stripFeature removes the operations marked with marker from the spec, and the paths and the tag left empty
func stripFeature(doc schemaObject, marker, featureTag string) {
	paths := child(doc, "paths")
	for path, rawItem := range paths {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		operations := 0
		for method, rawOp := range item {
			op, isOp := rawOp.(map[string]any)
			if !isOp || method == "parameters" {
				continue
			}
			if marked, _ := op[marker].(bool); marked {
				delete(item, method)
				continue
			}
			operations++
		}
		if operations == 0 {
			delete(paths, path)
		}
	}
	if tags, ok := doc["tags"].([]any); ok {
		kept := make([]any, 0, len(tags))
		for _, t := range tags {
			if tag, ok := t.(map[string]any); ok && tag["name"] == featureTag {
				continue
			}
			kept = append(kept, t)
		}
		doc["tags"] = kept
	}
}
