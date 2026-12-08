package step1a_test

// Order 42 (S10): the check condition compiler turns a user's condition into SQL text inside CHECK (...).
// These tests run it end to end: POST /tables/{table}/constraints/check compiles the condition and has
// Postgres parse it (ADD CONSTRAINT ... NOT VALID) and count the records that break it, in a transaction that
// is always rolled back. Whatever the input, the answer must be 200 or a 4xx that names the problem: a 500
// would mean the compiler produced SQL Postgres can't parse, which is how an injection starts. After every
// input the schema must hold exactly the objects it held before.
//
// Run the fuzzer for longer with:  make fuzz-step1a FUZZTIME=10m

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oddColumns are column titles chosen to break naive quoting
var oddColumns = []map[string]interface{}{
	col("Plain", "text"),
	col(`Quote"d`, "text"),
	col("semi;colon", "number"),
	col(`back\slash`, "text"),
	col("drop table x--", "text"),
	col("Ünïcødé", "text"),
	col("a'b", "number"),
	col(")) OR 1=1 --", "text"),
}

// newCompilerHarness makes a table with oddColumns and a few records, and a canary table outside the API
func newCompilerHarness(t testing.TB) *harness {
	h := newHarness(t, true)
	h.createTable("Odd", oddColumns...)
	h.insert("Odd",
		map[string]interface{}{"Plain": "100%", `Quote"d`: `say "hi"`, "a'b": 1},
		map[string]interface{}{"Plain": "100x", `Quote"d`: "O'Brien", "a'b": 2},
		map[string]interface{}{"Plain": "a_b", `back\slash`: `C:\temp`, "a'b": 3},
		map[string]interface{}{"Plain": "axb", "Ünïcødé": "ü", "a'b": 4},
	)
	h.exec(fmt.Sprintf(`CREATE TABLE "%s".canary (v int)`, h.schema))
	h.exec(fmt.Sprintf(`INSERT INTO "%s".canary VALUES (42)`, h.schema))
	return h
}

// schemaFingerprint counts the objects in the schema and reads the canary, to show an input changed nothing
func (h *harness) schemaFingerprint(t testing.TB) string {
	t.Helper()
	var objects, funcs, constraints, canary int
	require.NoError(t, h.db.DB.QueryRow(fmt.Sprintf(`SELECT
		(SELECT count(*) FROM pg_class WHERE relnamespace = '"%[1]s"'::regnamespace),
		(SELECT count(*) FROM pg_proc WHERE pronamespace = '"%[1]s"'::regnamespace),
		(SELECT count(*) FROM pg_constraint WHERE connamespace = '"%[1]s"'::regnamespace),
		(SELECT COALESCE(sum(v), -1) FROM "%[1]s".canary)`, h.schema)).Scan(&objects, &funcs, &constraints, &canary))
	return fmt.Sprintf("objects=%d funcs=%d constraints=%d canary=%d", objects, funcs, constraints, canary)
}

// checkWhere sends a raw `where` (any text, valid JSON or not) to the check dry run
func (h *harness) checkWhere(t testing.TB, where string) response {
	t.Helper()
	body := `{"type":"check","check":{"where":` + where + `}}`
	return callOn(t, h.router, http.MethodPost, h.path("/tables/Odd/constraints/check"), body)
}

// assertSafe is the invariant for any input: 200 with a verdict, or a 4xx with an error code; never 5xx; the
// schema unchanged
func assertSafe(t testing.TB, h *harness, before, where string, res response) {
	t.Helper()
	if res.Status >= 500 || res.Body.code() == "internal_error" {
		t.Fatalf("input %q gave %d: %s", where, res.Status, res.Raw)
	}
	if res.Status == http.StatusOK {
		var out map[string]interface{}
		if err := json.Unmarshal(res.Body.Data, &out); err != nil {
			t.Fatalf("input %q: 200 without a verdict: %s", where, res.Raw)
		}
		if _, ok := out["valid"].(bool); !ok {
			t.Fatalf("input %q: 200 without valid: %s", where, res.Raw)
		}
	} else if res.Body.code() == "" {
		t.Fatalf("input %q gave %d without an error code: %s", where, res.Status, res.Raw)
	}
	if after := h.schemaFingerprint(t); after != before {
		t.Fatalf("input %q changed the schema: %s -> %s", where, before, after)
	}
}

func cond(column, op string, value interface{}) string {
	c := map[string]interface{}{"column": column, "op": op}
	if value != nil {
		c["value"] = value
	}
	raw, _ := json.Marshal(map[string]interface{}{"all": []interface{}{c}})
	return string(raw)
}

func nested(depth int) string {
	s := cond("Plain", "not_empty", nil)
	for i := 1; i < depth; i++ {
		s = `{"any":[` + s + `]}`
	}
	return s
}

func many(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = `{"column":"Plain","op":"eq","value":"x"}`
	}
	return `{"any":[` + strings.Join(parts, ",") + `]}`
}

// rejected are conditions the compiler must refuse with 422 validation_failed
var rejected = map[string]string{
	"too deep":            nested(6),
	"too many conditions": many(51),
	"unknown operator":    cond("Plain", "regex", ".*"),
	"operator as SQL":     cond("Plain", "= 1 OR 1=1 --", "x"),
	"unknown column":      cond("Nope", "eq", "x"),
	"column as SQL":       cond(`"Plain" OR 1=1 --`, "eq", "x"),
	"value is an object":  cond("Plain", "eq", map[string]interface{}{"a": 1}),
	"in without a list":   cond("Plain", "in", "x"),
	"missing value":       cond("Plain", "eq", nil),
	"value for is_null":   `{"all":[{"column":"Plain","op":"is_null","value":"x"}]}`,
	"empty group":         `{"all":[]}`,
	"two group keys":      `{"all":[` + cond("Plain", "not_empty", nil) + `],"any":[` + cond("Plain", "not_empty", nil) + `]}`,
	"not a group":         `{"column":"Plain","op":"eq","value":"x"}`,
	"NUL in a value":      cond("Plain", "eq", "a\x00b"),
	"text op on a number": cond("semi;colon", "contains", "1"),
	"huge number":         `{"all":[{"column":"a'b","op":"gt","value":1e400}]}`,
}

func TestConditionCompiler_Rejects(t *testing.T) {
	h := newCompilerHarness(t)
	before := h.schemaFingerprint(t)
	for name, where := range rejected {
		t.Run(name, func(t *testing.T) {
			res := h.checkWhere(t, where)
			assertSafe(t, h, before, where, res)
			assert.True(t, res.Status == http.StatusUnprocessableEntity || res.Status == http.StatusBadRequest,
				"want 422 (or 400 for unreadable JSON), got %d: %s", res.Status, res.Raw)
		})
	}
}

func TestConditionCompiler_EscapesExactly(t *testing.T) {
	// Records: Plain = 100%, 100x, a_b, axb. violations = records where the condition is false.
	h := newCompilerHarness(t)
	before := h.schemaFingerprint(t)
	for _, tc := range []struct {
		name       string
		where      string
		violations float64 // 0 means valid
	}{
		{"% is a literal in contains", cond("Plain", "contains", "0%"), 3},
		{"_ is a literal in contains", cond("Plain", "contains", "a_"), 3},
		{"% is a literal in starts_with", cond("Plain", "starts_with", "100%"), 3},
		{"_ is a literal in ends_with", cond("Plain", "ends_with", "_b"), 3},
		{"a quote in a value", cond(`Quote"d`, "neq", "O'Brien"), 1},
		{"a double quote in a value", cond(`Quote"d`, "neq", `say "hi"`), 1},
		{"a backslash in a value", cond(`back\slash`, "neq", `C:\temp`), 1},
		{"unicode column and value", cond("Ünïcødé", "neq", "ü"), 1},
		{"a quote in a column name", cond("a'b", "lte", 4), 0},
		{"a column named like SQL", cond(")) OR 1=1 --", "is_null", nil), 0},
		{"in with odd values", cond("Plain", "in", []interface{}{"100%", "100x", "a_b", "axb", "it's"}), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := h.checkWhere(t, tc.where)
			assertSafe(t, h, before, tc.where, res)
			require.Equal(t, http.StatusOK, res.Status, res.Raw)
			out := obj(t, res)
			if tc.violations == 0 {
				assert.Equal(t, true, out["valid"], res.Raw)
			} else {
				assert.Equal(t, false, out["valid"], res.Raw)
				assert.Equal(t, tc.violations, out["violations"], res.Raw)
			}
		})
	}
}

// Review finding R2 (order 42 review): the compiled SQL goes through the check service's text guard, which
// refuses `\'` and a word-initial e' anywhere in the condition, quoted values included. These are ordinary
// values that a user can type; the compiler escapes them safely, so they should be accepted. This test fails
// until the guard skips text the compiler produced (see the review, R2).
func TestConditionCompiler_AcceptsValuesTheTextGuardRefuses(t *testing.T) {
	h := newCompilerHarness(t)
	before := h.schemaFingerprint(t)
	for _, value := range []string{`e'`, `the e'x`, `it\'s`, `C:\'`} {
		t.Run(value, func(t *testing.T) {
			where := cond("Plain", "neq", value)
			res := h.checkWhere(t, where)
			assertSafe(t, h, before, where, res)
			assert.Equal(t, http.StatusOK, res.Status, "value %q is safe once escaped and should be accepted: %s", value, res.Raw)
		})
	}
}

// fuzzSeeds start the fuzzer from inputs that reach deep into the compiler
var fuzzSeeds = []string{
	cond("Plain", "eq", "x"),
	cond("Plain", "contains", `%_\'"`),
	cond(`Quote"d`, "starts_with", `'); DROP TABLE canary; --`),
	cond("a'b", "gte", 1.5),
	cond("a'b", "in", []interface{}{1, 2, 3}),
	cond("semi;colon", "is_not_null", nil),
	cond(")) OR 1=1 --", "ends_with", "x"),
	`{"none":[{"any":[{"column":"Plain","op":"eq","value":"a"},{"column":"back\\slash","op":"neq","value":"b"}]}]}`,
	`{"all":[{"column":"Plain","op":"eq","value":"\u0000"}]}`,
	`{"all":[{"column":"Plain","op":"eq","value":"` + strings.Repeat("'", 50) + `"}]}`,
	`{"all":[{"column":"a'b","op":"lt","value":-0.0000001}]}`,
	`{"all":[{"column":"a'b","op":"eq","value":true}]}`,
	`not json`,
	`{}`,
	`[]`,
	`null`,
}

func TestConditionCompiler_Seeds(t *testing.T) {
	// The fuzz seeds as a plain test, so they run in every `go test`
	h := newCompilerHarness(t)
	before := h.schemaFingerprint(t)
	for i, where := range fuzzSeeds {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			assertSafe(t, h, before, where, h.checkWhere(t, where))
		})
	}
}

func FuzzCheckCondition(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	for _, s := range rejected {
		f.Add(s)
	}
	h := newCompilerHarness(f)
	before := h.schemaFingerprint(f)
	f.Fuzz(func(t *testing.T, where string) {
		if len(where) > 64<<10 {
			t.Skip("larger than any real condition")
		}
		assertSafe(t, h, before, where, h.checkWhere(t, where))
	})
}
