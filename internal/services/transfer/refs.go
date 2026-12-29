// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
)

var (
	refPattern     = regexp.MustCompile(`^@[a-z][a-z0-9_]{0,62}$`)
	keyPattern     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	nonKeyChars    = regexp.MustCompile(`[^a-z0-9]+`)
	maxKeyBodySize = 50
)

// keyAllocator hands out readable file keys (t_orders, f_name, ...) that are unique in one file.
type keyAllocator struct {
	used map[string]int
}

func newKeyAllocator() *keyAllocator {
	return &keyAllocator{used: map[string]int{}}
}

// next returns prefix + slug(title); a repeat gets a numeric suffix.
func (k *keyAllocator) next(prefix, title string) string {
	body := strings.Trim(nonKeyChars.ReplaceAllString(strings.ToLower(title), "_"), "_")
	if body == "" {
		body = "item"
	}
	if len(body) > maxKeyBodySize {
		body = strings.TrimRight(body[:maxKeyBodySize], "_")
	}
	base := prefix + body
	// A suffixed key can equal the key of another title (titles "Links", "Links" and "Links 2"
	// would all want f_links_2), so count up until the key is really unused.
	key := base
	for n := 2; k.used[key] > 0; n++ {
		key = base + "_" + strconv.Itoa(n)
	}
	k.used[key]++
	return key
}

// normalizeMap copies a map through JSON so it holds only maps, slices, strings and numbers
// (database values such as uuid.UUID become plain strings).
func normalizeMap(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	out := map[string]interface{}{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return in
	}
	return out
}

// rewriteRefs returns a copy of v in which every string (and map key) found in mapping is replaced by its value.
// Export uses it to turn ids into "@key", import to turn "@key" into the new ids.
func rewriteRefs(v interface{}, mapping map[string]string) interface{} {
	switch x := v.(type) {
	case string:
		if to, ok := mapping[x]; ok {
			return to
		}
		return x
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, val := range x {
			if to, ok := mapping[k]; ok {
				k = to
			}
			out[k] = rewriteRefs(val, mapping)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, val := range x {
			out[i] = rewriteRefs(val, mapping)
		}
		return out
	default:
		return v
	}
}

func rewriteMap(in map[string]interface{}, mapping map[string]string) map[string]interface{} {
	if in == nil {
		return map[string]interface{}{}
	}
	out, _ := rewriteRefs(normalizeMap(in), mapping).(map[string]interface{})
	return out
}

// collectRefs adds every "@key" string (values and map keys) found in v to out.
func collectRefs(v interface{}, out map[string]struct{}) {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, dto.BaseExportRefPrefix) && refPattern.MatchString(x) {
			out[x] = struct{}{}
		}
	case map[string]interface{}:
		for k, val := range x {
			collectRefs(k, out)
			collectRefs(val, out)
		}
	case []interface{}:
		for _, val := range x {
			collectRefs(val, out)
		}
	}
}

// containsString reports whether v holds a string (or map key) that is in set.
func containsString(v interface{}, set map[string]struct{}) bool {
	switch x := v.(type) {
	case string:
		_, ok := set[x]
		return ok
	case map[string]interface{}:
		for k, val := range x {
			if _, ok := set[k]; ok || containsString(val, set) {
				return true
			}
		}
	case []interface{}:
		for _, val := range x {
			if containsString(val, set) {
				return true
			}
		}
	}
	return false
}

// idString reads an id that may be a string or a uuid.UUID.
func idString(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return ""
	}
}

// nestedString reads meta[outer][inner] as an id string.
func nestedString(meta map[string]interface{}, outer, inner string) string {
	obj, ok := meta[outer].(map[string]interface{})
	if !ok {
		return ""
	}
	return idString(obj[inner])
}

// cellKey turns a primary-key value (number or text, as read from the database or a file) into a map key.
func cellKey(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// recordKey names a record as the table service does: by its row_key, or by its id when it carries none.
func recordKey(rec map[string]interface{}) string {
	if key := cellKey(rec["row_key"]); key != "" {
		return key
	}
	return cellKey(rec["id"])
}

// linkKey turns one item of a link cell into a map key. The app stores the key of the linked row as an object of its
// primary key columns ({"id": "..."}, or the columns of a custom key); an older cell holds the plain value.
func linkKey(item interface{}) string {
	obj, ok := item.(map[string]interface{})
	if !ok {
		return cellKey(item)
	}
	if len(obj) == 1 {
		for _, v := range obj {
			return cellKey(v)
		}
	}
	parts := make(map[string]string, len(obj))
	for col, v := range obj {
		parts[col] = cellKey(v)
	}
	key, _ := json.Marshal(parts) // object keys are written in sorted order
	return string(key)
}

// recordLinkKey is the linkKey of a record, from its primary key columns.
func recordLinkKey(rec map[string]interface{}, keyColumns []string) string {
	key := make(map[string]interface{}, len(keyColumns))
	for _, col := range keyColumns {
		key[col] = rec[col]
	}
	return linkKey(key)
}

// linkedValue finds what byKey holds for one item of a link cell: by the key of the linked row, or by its id when the
// item is a whole record.
func linkedValue(item interface{}, byKey map[string]string) (string, bool) {
	if v, ok := byKey[linkKey(item)]; ok {
		return v, true
	}
	if obj, ok := item.(map[string]interface{}); ok && obj["id"] != nil {
		v, ok := byKey[cellKey(obj["id"])]
		return v, ok
	}
	return "", false
}

// toList reads a link cell: a JSON array, a JSON text of an array, or one value.
func toList(v interface{}) []interface{} {
	switch x := v.(type) {
	case nil:
		return nil
	case []interface{}:
		return x
	case []map[string]interface{}:
		out := make([]interface{}, len(x))
		for i, m := range x {
			out[i] = m
		}
		return out
	case []string:
		out := make([]interface{}, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []byte:
		return toList(string(x))
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.HasPrefix(trimmed, "[") {
			var out []interface{}
			if err := json.Unmarshal([]byte(trimmed), &out); err == nil {
				return out
			}
		}
		if trimmed == "" {
			return nil
		}
		return []interface{}{x}
	default:
		return []interface{}{x}
	}
}

var conditionToken = regexp.MustCompile(`\{(f_[a-z0-9_]{1,62})\}`)

// tokenizeCondition writes the column names of a check condition as {field_key}. The longest names are matched
// first, and only whole words, so "age" does not match inside "average".
func tokenizeCondition(condition string, names map[string]string) string {
	if condition == "" || len(names) == 0 {
		return condition
	}
	list := make([]string, 0, len(names))
	for name := range names {
		if name != "" {
			list = append(list, name)
		}
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	quoted := make([]string, len(list))
	for i, name := range list {
		quoted[i] = regexp.QuoteMeta(name)
	}
	re := regexp.MustCompile(`\b(?:` + strings.Join(quoted, "|") + `)\b`)
	return re.ReplaceAllStringFunc(condition, func(name string) string { return "{" + names[name] + "}" })
}

// detokenizeCondition turns {field_key} back into the column name of the new field.
func detokenizeCondition(condition string, names map[string]string) string {
	return conditionToken.ReplaceAllStringFunc(condition, func(token string) string {
		if name, ok := names[token[1:len(token)-1]]; ok {
			return name
		}
		return token
	})
}

// conditionKeys lists the {field_key} tokens of a condition.
func conditionKeys(condition string) []string {
	var keys []string
	for _, m := range conditionToken.FindAllStringSubmatch(condition, -1) {
		keys = append(keys, m[1])
	}
	return keys
}

// viewColumnLists are the lists of a view's meta whose items name a column in "column". The app saves the column_name there
// (not the id), so the export turns it into the field's "@key" and the import turns it into the name the new column got.
var viewColumnLists = map[string]struct{}{"filters": {}, "sorts": {}, "groups": {}, "groupBy": {}}

// mapViewColumns returns a copy of meta in which the "column" of the items of filters, sorts and groups is changed by conv
// (which says whether it knew the value)
func mapViewColumns(meta map[string]interface{}, conv func(string) (string, bool)) map[string]interface{} {
	if meta == nil {
		return meta
	}
	out := normalizeMap(meta)
	for k := range viewColumnLists {
		if list, ok := out[k].([]interface{}); ok {
			convertColumnItems(list, conv)
		}
	}
	return out
}

// convertColumnItems changes the "column" of each item of a list of filters, sorts or groups by conv
func convertColumnItems(list []interface{}, conv func(string) (string, bool)) {
	for _, item := range list {
		m, isMap := item.(map[string]interface{})
		if !isMap {
			continue
		}
		if name, isStr := m["column"].(string); isStr {
			if to, known := conv(name); known {
				m["column"] = to
			}
		}
	}
}

// mapColumnWidths returns a copy of meta in which each key of columnWidths is replaced by the keys that expand gives for it
// (a key it gives none for is kept). The app saves a width under the column's id or its column_name.
func mapColumnWidths(meta map[string]interface{}, expand func(string) []string) map[string]interface{} {
	if meta == nil {
		return meta
	}
	out := normalizeMap(meta)
	widths, ok := out["columnWidths"].(map[string]interface{})
	if !ok {
		return out
	}
	next := make(map[string]interface{}, len(widths))
	for k, w := range widths {
		keys := expand(k)
		if len(keys) == 0 {
			next[k] = w
			continue
		}
		for _, nk := range keys {
			next[nk] = w
		}
	}
	out["columnWidths"] = next
	return out
}

// mapCardOrder returns a copy of meta in which every id of cardOrder (the cards of each stack of a kanban view, by record id)
// is changed by conv; an id conv does not know is left out
func mapCardOrder(meta map[string]interface{}, conv func(string) (string, bool)) map[string]interface{} {
	if meta == nil {
		return meta
	}
	out := normalizeMap(meta)
	stacks, ok := out["cardOrder"].(map[string]interface{})
	if !ok {
		return out
	}
	next := make(map[string]interface{}, len(stacks))
	for stack, v := range stacks {
		list, isList := v.([]interface{})
		if !isList {
			continue
		}
		kept := make([]interface{}, 0, len(list))
		for _, id := range list {
			if to, known := conv(cellKey(id)); known {
				kept = append(kept, to)
			}
		}
		next[stack] = kept
	}
	out["cardOrder"] = next
	return out
}
