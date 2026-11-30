package constant_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/stretchr/testify/assert"
)

// TestLookupDataFunctionDefined checks the read function for lookups is registered for startup creation
// and matches link cells to target rows by their primary-key values.
func TestLookupDataFunctionDefined(t *testing.T) {
	var fn *constant.Function
	for i := range constant.DefinedFunctions {
		if constant.DefinedFunctions[i].FunctionName == "get_table_data_with_lookups" {
			fn = &constant.DefinedFunctions[i]
		}
	}
	if !assert.NotNil(t, fn, "get_table_data_with_lookups must be in DefinedFunctions") {
		return
	}

	assert.Equal(t, "schema_name TEXT, source_table_name TEXT, relation_data JSON[]", fn.FunctionParams)
	for _, part := range []string{"RETURNS JSON", "'targets'", "'alias'", "'is_array'", "jsonb_array_elements(s.%I) WITH ORDINALITY", "jsonb_populate_record", "public.link_key_join", "ORDER BY s.created_time"} {
		assert.True(t, strings.Contains(fn.FunctionSQL, part), "function SQL should contain %q", part)
	}
}

var linkFunctionNames = []string{
	"link_row_key", "link_lock_row", "link_apply_change", "link_rows_holding",
	"link_cycle_parent", "link_cycle_children", "link_rows", "get_table_data_with_lookups",
	"link_key_sync", "link_install_key_sync", "link_ids_to_keys",
}

// linkKeyHelperNames are the SQL-language key helpers; Postgres checks their bodies when they are created
var linkKeyHelperNames = []string{"link_key_columns", "link_key_expr", "link_key_join", "link_row_where", "link_row_key_expr"}

func definedFunction(name string) (constant.Function, bool) {
	for _, fn := range constant.DefinedFunctions {
		if fn.FunctionName == name {
			return fn, true
		}
	}
	return constant.Function{}, false
}

func paramCount(params string) int {
	if strings.TrimSpace(params) == "" {
		return 0
	}
	return len(strings.Split(params, ","))
}

// callArgCount counts top-level arguments of the call whose "(" is at open.
func callArgCount(sql string, open int) int {
	depth, count, empty := 0, 1, true
	for i := open; i < len(sql); i++ {
		switch sql[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if empty {
					return 0
				}
				return count
			}
		case ',':
			if depth == 1 {
				count++
			}
		case ' ', '\t', '\n', '\r':
		default:
			empty = false
		}
	}
	return -1
}

// TestLinkFunctionsDefined checks every link function is registered for startup creation.
func TestLinkFunctionsDefined(t *testing.T) {
	for _, name := range linkFunctionNames {
		fn, ok := definedFunction(name)
		if assert.True(t, ok, "%s must be in DefinedFunctions", name) {
			assert.Contains(t, fn.FunctionSQL, "LANGUAGE plpgsql", name)
		}
	}
}

// TestLinkFunctionCallsMatchSignatures checks that every public.<fn>(...) call inside the link
// functions refers to a defined function and passes the number of arguments it declares.
func TestLinkFunctionCallsMatchSignatures(t *testing.T) {
	callPattern := regexp.MustCompile(`public\.([a-z_]+)\(`)
	for _, name := range linkFunctionNames {
		fn, _ := definedFunction(name)
		for _, match := range callPattern.FindAllStringSubmatchIndex(fn.FunctionSQL, -1) {
			called := fn.FunctionSQL[match[2]:match[3]]
			target, ok := definedFunction(called)
			if !assert.True(t, ok, "%s calls undefined function %s", name, called) {
				continue
			}
			got := callArgCount(fn.FunctionSQL, match[1]-1)
			assert.Equal(t, paramCount(target.FunctionParams), got, "%s calls %s with the wrong number of arguments", name, called)
		}
	}
}

// TestLinkRowsFunctionContract checks the parts of link_rows the Go side relies on.
func TestLinkRowsFunctionContract(t *testing.T) {
	fn, _ := definedFunction("link_rows")
	assert.Contains(t, fn.FunctionSQL, "RETURNS TEXT")
	for _, status := range []string{"'ok'", "'source_not_found'", "'target_not_found'", "'cycle'"} {
		assert.Contains(t, fn.FunctionSQL, "RETURN "+status)
	}
	// Rows are locked in a fixed order before anything is written.
	assert.Contains(t, fn.FunctionSQL, `COLLATE "C"`)
	assert.Less(t, strings.Index(fn.FunctionSQL, "public.link_lock_row"), strings.Index(fn.FunctionSQL, "public.link_apply_change"))
	// Loop checks run before existing partners are released.
	assert.Less(t, strings.Index(fn.FunctionSQL, "public.link_cycle_children"), strings.Index(fn.FunctionSQL, "public.link_rows_holding"))
	assert.Contains(t, fn.FunctionSQL, "public.link_cycle_parent")
}

// TestLinkHelperFunctionsSQL checks the row-level helpers lock rows and update key arrays in place.
func TestLinkHelperFunctionsSQL(t *testing.T) {
	lock, _ := definedFunction("link_lock_row")
	assert.Contains(t, lock.FunctionSQL, "FOR UPDATE")

	holding, _ := definedFunction("link_rows_holding")
	assert.Equal(t, "p_table TEXT, p_column TEXT, p_key JSONB", holding.FunctionParams)
	assert.Contains(t, holding.FunctionSQL, "FOR UPDATE")
	assert.Contains(t, holding.FunctionSQL, "@> jsonb_build_array($1)")

	apply, _ := definedFunction("link_apply_change")
	assert.Contains(t, apply.FunctionParams, "p_key JSONB")
	for _, part := range []string{"@> jsonb_build_array($1)", "|| jsonb_build_array($1)", "x.e <> $1", "last_modified_time", "last_modified_by"} {
		assert.Contains(t, apply.FunctionSQL, part)
	}

	for _, name := range []string{"link_cycle_parent", "link_cycle_children"} {
		cycle, _ := definedFunction(name)
		assert.Contains(t, cycle.FunctionSQL, "WITH RECURSIVE")
		// rows are compared by key, never by a column named id
		assert.Contains(t, cycle.FunctionSQL, "IF public.link_row_key(p_table, p_parent) = public.link_row_key(p_table, p_child) THEN")
		assert.NotContains(t, cycle.FunctionSQL, "t.id")
	}

	// link_rows stores keys, not row ids
	rows, _ := definedFunction("link_rows")
	assert.Contains(t, rows.FunctionSQL, "source_key := public.link_row_key(p_source_table, p_source_row)")
	assert.Contains(t, rows.FunctionSQL, "target_key := public.link_row_key(p_target_table, p_target_row)")
}

// TestLinkKeyHelpersSQL checks the key helpers read the primary key constraint and fail, never fall back to id,
// when a table has no key.
func TestLinkKeyHelpersSQL(t *testing.T) {
	for _, name := range linkKeyHelperNames {
		fn, ok := definedFunction(name)
		if assert.True(t, ok, "%s must be in DefinedFunctions", name) {
			assert.Contains(t, fn.FunctionSQL, "STABLE", name)
		}
	}
	columns, _ := definedFunction("link_key_columns")
	assert.Contains(t, columns.FunctionSQL, "contype = 'p'")
	assert.NotContains(t, columns.FunctionSQL, "ARRAY['id']")
	assert.Contains(t, columns.FunctionSQL, "RAISE EXCEPTION 'table % has no primary key'")
}

// TestLinkRowsAreLocatedByKey checks no link function finds a row through a column named id: rows are
// named by their row key and located with the table's key columns.
func TestLinkRowsAreLocatedByKey(t *testing.T) {
	where, ok := definedFunction("link_row_where")
	if assert.True(t, ok) {
		assert.Equal(t, "p_table TEXT, p_row TEXT, p_alias TEXT", where.FunctionParams)
		for _, part := range []string{"public.link_key_columns(p_table)", "'k1.'", "translate(substr(btrim(p_row), 4), '-_', '+/')", "decode(b64, 'base64')", "convert_from(", "'UTF8')::jsonb", "invalid row key"} {
			assert.Contains(t, where.FunctionSQL, part)
		}
	}
	expr, ok := definedFunction("link_row_key_expr")
	if assert.True(t, ok) {
		assert.Contains(t, expr.FunctionSQL, "'k1.'")
	}
	for _, name := range []string{"link_row_key", "link_lock_row", "link_apply_change"} {
		fn, _ := definedFunction(name)
		assert.Contains(t, fn.FunctionSQL, "public.link_row_where(", name)
		assert.NotContains(t, fn.FunctionSQL, "id = %L", name)
		assert.NotContains(t, fn.FunctionSQL, "SELECT id::text", name)
	}
	for _, name := range []string{"bulk_update", "bulk_update_by_columns"} {
		fn, _ := definedFunction(name)
		assert.Contains(t, fn.FunctionSQL, "public.link_row_where(", name)
		assert.NotContains(t, fn.FunctionSQL, "WHERE id =", name)
		assert.NotContains(t, fn.FunctionSQL, "t.id = u.id", name)
	}
	holding, _ := definedFunction("link_rows_holding")
	assert.Contains(t, holding.FunctionSQL, "public.link_row_key_expr(")
}

// TestKeyHelpersDefinedBeforeUse checks SQL-language helpers are created after the helpers they call,
// since Postgres validates their bodies at creation time.
func TestKeyHelpersDefinedBeforeUse(t *testing.T) {
	position := map[string]int{}
	for i, fn := range constant.DefinedFunctions {
		position[fn.FunctionName] = i
	}
	callPattern := regexp.MustCompile(`public\.([a-z_]+)\(`)
	for _, name := range linkKeyHelperNames {
		fn, _ := definedFunction(name)
		for _, match := range callPattern.FindAllStringSubmatch(fn.FunctionSQL, -1) {
			assert.Less(t, position[match[1]], position[name], "%s must be defined after %s", name, match[1])
		}
	}
}

// TestLinkKeySyncTrigger checks the trigger rewrites keys on UPDATE (row by row, since a changed key cannot
// pair old and new rows) and drops them on DELETE for every link field whose relation points at the changed table.
func TestLinkKeySyncTrigger(t *testing.T) {
	sync, _ := definedFunction("link_key_sync")
	assert.Contains(t, sync.FunctionSQL, "RETURNS TRIGGER")
	for _, part := range []string{"link_old_rows", "TG_LEVEL = 'ROW'", "c.meta->''relation''->>''with''", "IS NOT DISTINCT FROM", "ch ? ''new''"} {
		assert.Contains(t, sync.FunctionSQL, part)
	}
	install, _ := definedFunction("link_install_key_sync")
	for _, part := range []string{"AFTER UPDATE", "AFTER DELETE", "REFERENCING OLD TABLE AS link_old_rows", "FOR EACH STATEMENT", "FOR EACH ROW"} {
		assert.Contains(t, install.FunctionSQL, part)
	}
	assert.NotContains(t, sync.FunctionSQL, "n.id = o.id")
}

// TestDroppedFunctions checks superseded signatures are dropped and no longer defined.
func TestDroppedFunctions(t *testing.T) {
	assert.Contains(t, constant.DroppedFunctions, "remove_link_back_references(JSON[], BIGINT[], TEXT)")
	// Placeholder key values are no longer generated; CASCADE also removes the triggers that used it
	assert.Contains(t, constant.DroppedFunctions, "key_fill_defaults() CASCADE")
	_, defined := definedFunction("key_fill_defaults")
	assert.False(t, defined)
	_, ok := definedFunction("remove_link_back_references")
	assert.False(t, ok)
}

// TestLinkFunctionsTakeTextRowIds checks row ids are TEXT (uuid on new tables, number on older ones) and the old BIGINT overloads are dropped.
func TestLinkFunctionsTakeTextRowIds(t *testing.T) {
	for _, name := range []string{"link_row_key", "link_lock_row", "link_apply_change", "link_cycle_parent", "link_cycle_children", "link_rows"} {
		fn, ok := definedFunction(name)
		assert.True(t, ok, name)
		assert.NotContains(t, fn.FunctionParams, "BIGINT", name)
		assert.NotContains(t, fn.FunctionSQL, "::bigint", name)
	}
	holding, _ := definedFunction("link_rows_holding")
	assert.Contains(t, holding.FunctionSQL, "RETURNS SETOF TEXT")
	for _, old := range []string{
		"link_row_key(TEXT, BIGINT)",
		"link_lock_row(TEXT, BIGINT)",
		"link_apply_change(TEXT, TEXT, BOOLEAN, BIGINT, JSONB, BOOLEAN, TEXT)",
		"link_cycle_parent(TEXT, TEXT, BIGINT, BIGINT)",
		"link_cycle_children(TEXT, TEXT, BIGINT, BIGINT)",
	} {
		assert.Contains(t, constant.DroppedFunctions, old)
	}
}
