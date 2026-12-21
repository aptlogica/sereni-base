// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package services

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/aptlogica/sereni-base/internal/services/transfer/adapter/datetext"
)

// The type of a field can be changed in the review of a Sereni Base import. This file holds what a change means for the
// values: which types are offered, the meta a type starts with, and how a value of the file is written for the new type.
// The same rules are in the browser (importFieldConfig.ts, sbaseFieldType.ts); the cases in
// services/base-ui/src/components/modals/importer/__tests__/sbase_field_types.json are run by both.

// importFieldTypes are the types the other reviews offer; a field may become any of them (or keep the type of the file)
var importFieldTypes = []string{"text", "longText", "number", "decimal", "boolean", "currency", "percent", "year", "email", "phoneNumber", "url", "rating", "json", "date", "datetime", "time"}

// plainTextSeparator joins the values of a cell that held several (the rows of a link, the files of an attachment)
const plainTextSeparator = ", "

func isImportFieldType(uidt string) bool {
	for _, t := range importFieldTypes {
		if t == uidt {
			return true
		}
	}
	return false
}

func isTextType(uidt string) bool { return uidt == "text" || uidt == "longText" }

// hasNoDefault reports whether a type has no column default (it is not a plain value)
func hasNoDefault(uidt string) bool {
	switch uidt {
	case uidtLinks, uidtLookup, uidtRollup, "formula", uidtAttachment:
		return true
	}
	return false
}

// metaKeptOnChange are the keys of a meta that mean the same for every type
var metaKeptOnChange = []string{"description", "required"}

// typeMeta is the meta a field of a type starts with (the same as getImportFieldMeta in the browser)
func typeMeta(uidt string) map[string]interface{} {
	switch uidt {
	case "longText":
		return map[string]interface{}{"richText": false}
	case "number":
		return map[string]interface{}{"showThousands": false}
	case "decimal":
		return map[string]interface{}{"precision": "1.0", "showThousands": false}
	case "boolean":
		return map[string]interface{}{"color": "green", "icon": "check"}
	case "currency":
		return map[string]interface{}{"currencyLocale": "en-US", "currencyType": "USD", "precision": "1.0"}
	case "percent":
		return map[string]interface{}{"displayAsProgress": false, "progressColor": "blue"}
	case "email":
		return map[string]interface{}{"emailValid": false}
	case "phoneNumber":
		return map[string]interface{}{"phoneValid": false}
	case "url":
		return map[string]interface{}{"urlValid": false}
	case "rating":
		return map[string]interface{}{"ratingColor": "yellow", "ratingDescription": "", "ratingIcon": "star", "ratingMax": 5}
	}
	return map[string]interface{}{}
}

// metaForType is the meta of a field that changed its type: what means the same for every type is kept, the rest starts
// as the other reviews start it
func metaForType(old map[string]interface{}, uidt string) map[string]interface{} {
	out := typeMeta(uidt)
	for _, k := range metaKeptOnChange {
		if v, ok := old[k]; ok {
			out[k] = v
		}
	}
	return out
}

// withDefault puts the default value of the review in a meta, as buildFieldMeta does in the browser; a type with no
// default, or an empty value, leaves the meta as it is
func withDefault(meta map[string]interface{}, uidt, value string) map[string]interface{} {
	if value == "" || hasNoDefault(uidt) {
		return meta
	}
	out := make(map[string]interface{}, len(meta)+2)
	for k, v := range meta {
		out[k] = v
	}
	switch uidt {
	case "boolean":
		out["defaultValue"] = value == "true"
	case "rating":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 0 {
			n = 0
		}
		if n > 5 {
			n = 5
		}
		// 0 is no default: nothing is stored
		if n > 0 {
			out["ratingDefault"] = n
			out["defaultValue"] = n
		}
	default:
		out["defaultValue"] = value
	}
	return out
}

var (
	emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	phonePattern = regexp.MustCompile(`^[0-9+\-().\s]{3,}$`)
)

// typeLabel names a type in a message for the user
func typeLabel(uidt string) string {
	switch uidt {
	case "text":
		return "Single line text"
	case "longText":
		return "Long text"
	case "phoneNumber":
		return "Phone number"
	case "boolean":
		return "Checkbox"
	case "url":
		return "URL"
	case "json":
		return "JSON"
	case "datetime":
		return "Date time"
	}
	if uidt == "" {
		return ""
	}
	return strings.ToUpper(uidt[:1]) + uidt[1:]
}

// cellText is the text of a value: a list is its values joined, an object or array of JSON is written as JSON
func cellText(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64, float32, json.Number, int, int64:
		return cellKey(x)
	case []interface{}:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if text := cellText(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, plainTextSeparator)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// asNumber reads a value as a number: a number, a text that holds one, a checkbox as 1 or 0
func asNumber(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		text := strings.TrimSpace(strings.ReplaceAll(x, ",", ""))
		if text == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(text, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

// convertCell writes a value of a field for the type the review gave it. A value that does not fit is an error that says
// why; a nil value stays nil. Links, lookups and attachments are turned into text before (see selection_types.go), so
// the value here is a plain one.
func convertCell(to string, v interface{}) (interface{}, error) {
	if v == nil {
		return nil, nil
	}
	// an empty text is an empty cell, whatever the type
	if text, isText := v.(string); isText && strings.TrimSpace(text) == "" && !isTextType(to) {
		return nil, nil
	}
	switch to {
	case "text", "longText":
		return cellText(v), nil
	case "number", "year", "rating":
		return convertInteger(to, v)
	case "decimal", "currency", "percent":
		f, ok := asNumber(v)
		if !ok {
			return nil, fmt.Errorf("the value %q cannot be read as %s", cellText(v), typeLabel(to))
		}
		return f, nil
	case "boolean":
		return convertBoolean(v)
	case "email", "phoneNumber", "url":
		return convertPattern(to, v)
	case "json":
		return convertJSON(v)
	case "date", "datetime", "time":
		return convertDateText(to, v)
	}
	return v, nil
}

// convertInteger reads a whole number, a year or a rating
func convertInteger(to string, v interface{}) (interface{}, error) {
	f, ok := asNumber(v)
	if !ok || f != math.Trunc(f) {
		return nil, fmt.Errorf("the value %q cannot be read as %s", cellText(v), typeLabel(to))
	}
	if to == "year" && (f < 1 || f > 9999) {
		return nil, fmt.Errorf("the value %q is not a year", cellText(v))
	}
	if to == "rating" && (f < 0 || f > 5) {
		return nil, fmt.Errorf("the value %q is not a rating from 0 to 5", cellText(v))
	}
	return int64(f), nil
}

// convertBoolean reads a checkbox from a bool, a yes/no text or 0 and 1
func convertBoolean(v interface{}) (interface{}, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "yes", "y", "1":
			return true, nil
		case "false", "no", "n", "0":
			return false, nil
		}
	default:
		if f, ok := asNumber(v); ok && (f == 0 || f == 1) {
			return f == 1, nil
		}
	}
	return nil, fmt.Errorf("the value %q cannot be read as Checkbox", cellText(v))
}

// convertPattern reads an email, a phone number or a url
func convertPattern(to string, v interface{}) (interface{}, error) {
	text := strings.TrimSpace(cellText(v))
	ok := text != ""
	switch to {
	case "email":
		ok = emailPattern.MatchString(text)
	case "phoneNumber":
		ok = phonePattern.MatchString(text)
	case "url":
		ok = text != "" && !strings.ContainsAny(text, " \t\r\n")
	}
	if !ok {
		return nil, fmt.Errorf("the value %q is not a valid %s", cellText(v), typeLabel(to))
	}
	return text, nil
}

// convertDateText reads a date, a date and time, or a time of day from a text, and writes it the way the field stores it
func convertDateText(to string, v interface{}) (interface{}, error) {
	text, isText := v.(string)
	if isText {
		var out string
		var ok bool
		switch to {
		case "date":
			out, ok = datetext.Date(text)
		case "datetime":
			out, ok = datetext.DateTime(text)
		default:
			out, ok = datetext.Time(text)
		}
		if ok {
			return out, nil
		}
	}
	return nil, fmt.Errorf("the value %q cannot be read as %s", cellText(v), typeLabel(to))
}

// convertJSON parses a text as JSON; any other value stays as it is
func convertJSON(v interface{}) (interface{}, error) {
	text, isText := v.(string)
	if !isText {
		return v, nil
	}
	var parsed interface{}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("the value %q is not valid JSON", text)
	}
	return parsed, nil
}
