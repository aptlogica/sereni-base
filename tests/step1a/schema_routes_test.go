package step1a_test

// Order 3 (1.2, M1, M2): every base management route run against Postgres, with the real app services.
// Each route: the happy path, then the errors the docs promise (validation, conflict, in_use,
// type_not_supported, system_column, idempotent replay).

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaRoutes_Tables(t *testing.T) {
	h := newHarness(t, true)

	t.Run("POST /tables creates a table with only the columns sent", func(t *testing.T) {
		out := h.createTable("Products", col("SKU", "text"), col("Qty", "number"))
		assert.Regexp(t, `^tbl_`, out["id"])
		assert.Equal(t, "Products", out["name"])
		names := []string{}
		for _, c := range out["columns"].([]interface{}) {
			names = append(names, c.(map[string]interface{})["name"].(string))
		}
		assert.ElementsMatch(t, []string{"SKU", "Qty"}, names, "no default Title column")

		res := h.call(http.MethodGet, "/tables/Products", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Contains(t, res.Raw, `"name":"SKU"`)
	})

	t.Run("POST /tables validation errors come back together", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{
			"columns": []interface{}{map[string]interface{}{"uidt": "text"}, "not an object"},
		})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Equal(t, "validation_failed", res.Body.code())
		fields := []string{}
		for _, d := range res.Body.Error.Details {
			fields = append(fields, d.Field)
		}
		assert.Contains(t, fields, "name")
		assert.Contains(t, fields, "columns[1]")
		assert.Contains(t, strings.Join(fields, ","), "columns[0]", "the column without a title is reported too")
	})

	t.Run("POST /tables unknown key is a bad request", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{"name": "X", "colour": "red"})
		assert.Equal(t, http.StatusBadRequest, res.Status, res.Raw)
		assert.Equal(t, "bad_request", res.Body.code())
	})

	t.Run("POST /tables with a taken name is 409 conflict", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{"name": "Products"})
		assert.Equal(t, http.StatusConflict, res.Status, res.Raw)
		assert.Equal(t, "conflict", res.Body.code())
	})

	t.Run("POST /tables with an unsupported type is 422 type_not_supported and leaves nothing behind", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{
			"name": "Broken", "columns": []interface{}{col("F", "formula")},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Equal(t, "type_not_supported", res.Body.code())
		assert.Equal(t, http.StatusNotFound, h.call(http.MethodGet, "/tables/Broken", nil).Status)
	})

	t.Run("POST /tables with Idempotency-Key replays the first answer", func(t *testing.T) {
		body := map[string]interface{}{"name": "Once"}
		first := h.call(http.MethodPost, "/tables", body, "Idempotency-Key", "tbl-once")
		require.Equal(t, http.StatusCreated, first.Status, first.Raw)
		again := h.call(http.MethodPost, "/tables", body, "Idempotency-Key", "tbl-once")
		require.Equal(t, http.StatusCreated, again.Status, again.Raw)
		assert.Equal(t, "true", again.Header.Get("Idempotent-Replayed"))
		assert.Equal(t, obj(t, first)["id"], obj(t, again)["id"], "one table, replayed")

		other := h.call(http.MethodPost, "/tables", map[string]interface{}{"name": "Other"}, "Idempotency-Key", "tbl-once")
		assert.Equal(t, http.StatusConflict, other.Status, "same key, different body")
	})

	t.Run("PATCH /tables/{table} renames; the ID survives", func(t *testing.T) {
		before := obj(t, h.call(http.MethodGet, "/tables/Once", nil))
		res := h.call(http.MethodPatch, "/tables/Once", map[string]interface{}{"name": "Twice", "description": "renamed"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		after := obj(t, res)
		assert.Equal(t, "Twice", after["name"])
		assert.Equal(t, before["id"], after["id"])
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables/"+after["id"].(string), nil).Status, "addressable by ID")
	})

	t.Run("PATCH /tables/{table} errors", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Twice", map[string]interface{}{})
		assert.Equal(t, http.StatusBadRequest, res.Status, res.Raw)

		res = h.call(http.MethodPatch, "/tables/Twice", map[string]interface{}{"name": "Products"})
		assert.Equal(t, http.StatusConflict, res.Status, res.Raw)

		res = h.call(http.MethodPatch, "/tables/Twice", map[string]interface{}{"name": "  "})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)

		res = h.call(http.MethodPatch, "/tables/Nope", map[string]interface{}{"name": "X"})
		assert.Equal(t, http.StatusNotFound, res.Status, res.Raw)
	})

	t.Run("DELETE /tables/{table} is 409 in_use while another table links to it, and works with force", func(t *testing.T) {
		target := h.createTable("Suppliers", col("Name", "text"))
		h.createTable("Orders", col("Ref", "text"))
		res := h.call(http.MethodPost, "/tables/Orders/columns", map[string]interface{}{
			"title": "Supplier", "uidt": "links",
			"meta": map[string]interface{}{"relation": map[string]interface{}{"with": target["id"], "type": "has-many"}},
		})
		require.Equal(t, http.StatusCreated, res.Status, res.Raw)

		res = h.call(http.MethodDelete, "/tables/Suppliers", nil)
		require.Equal(t, http.StatusConflict, res.Status, res.Raw)
		assert.Equal(t, "in_use", res.Body.code())
		require.NotEmpty(t, res.Body.Error.Details)
		assert.Equal(t, "link_column", res.Body.Error.Details[0].Issue)
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables/Suppliers", nil).Status, "still there")

		res = h.call(http.MethodDelete, "/tables/Suppliers?force=true", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, true, obj(t, res)["deleted"])
		assert.Equal(t, http.StatusNotFound, h.call(http.MethodGet, "/tables/Suppliers", nil).Status)
	})

	t.Run("DELETE /tables/{table} without dependents", func(t *testing.T) {
		res := h.call(http.MethodDelete, "/tables/Twice", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, http.StatusNotFound, h.call(http.MethodDelete, "/tables/Twice", nil).Status)
	})
}

func TestSchemaRoutes_Columns(t *testing.T) {
	h := newHarness(t, true)
	h.createTable("Items", col("Name", "text"), col("Code", "text"), col("Count", "text"))

	t.Run("POST /tables/{table}/columns adds a column", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{"title": "Price", "uidt": "decimal"})
		require.Equal(t, http.StatusCreated, res.Status, res.Raw)
		out := obj(t, res)
		assert.Regexp(t, `^fld_`, out["id"])
		assert.Equal(t, "Price", out["name"])
		assert.Equal(t, "decimal", out["uidt"])
	})

	t.Run("POST columns: errors", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{"title": "Price", "uidt": "text"})
		assert.Equal(t, http.StatusConflict, res.Status, res.Raw)

		res = h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Len(t, res.Body.Error.Details, 2, "title and uidt reported together")

		res = h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{"title": "Total", "uidt": "formula"})
		assert.Equal(t, "type_not_supported", res.Body.code(), res.Raw)

		res = h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{"title": "When", "uidt": "CreatedTime"})
		assert.Equal(t, "type_not_supported", res.Body.code(), res.Raw)

		res = h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{"title": "X", "uidt": "nonsense"})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
	})

	t.Run("POST columns with a unique constraint; a failing constraint removes the column again", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{
			"title": "Serial", "uidt": "text", "constraints": map[string]interface{}{"unique": true},
		})
		require.Equal(t, http.StatusCreated, res.Status, res.Raw)
		cons := list(t, h.call(http.MethodGet, "/tables/Items/constraints?type=unique", nil))
		require.Len(t, cons, 1)
		assert.Equal(t, []interface{}{"Serial"}, cons[0]["columns"])

		// A check that uses another column is refused, and the new column is not left behind
		res = h.call(http.MethodPost, "/tables/Items/columns", map[string]interface{}{
			"title": "Bad", "uidt": "number",
			"constraints": map[string]interface{}{"check": map[string]interface{}{
				"where": map[string]interface{}{"all": []interface{}{map[string]interface{}{"column": "Name", "op": "not_empty"}}},
			}},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.NotContains(t, h.call(http.MethodGet, "/tables/Items", nil).Raw, `"name":"Bad"`)
	})

	t.Run("POST columns with Idempotency-Key replays", func(t *testing.T) {
		body := map[string]interface{}{"title": "Note", "uidt": "longText"}
		first := h.call(http.MethodPost, "/tables/Items/columns", body, "Idempotency-Key", "col-note")
		require.Equal(t, http.StatusCreated, first.Status, first.Raw)
		again := h.call(http.MethodPost, "/tables/Items/columns", body, "Idempotency-Key", "col-note")
		assert.Equal(t, http.StatusCreated, again.Status, again.Raw)
		assert.Equal(t, "true", again.Header.Get("Idempotent-Replayed"))
	})

	t.Run("PATCH /tables/{table}/columns/{column} renames and changes type", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Items/columns/Code", map[string]interface{}{"title": "SKU"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, "SKU", obj(t, res)["name"])

		h.insert("Items", map[string]interface{}{"Name": "a", "Count": "12"}, map[string]interface{}{"Name": "b", "Count": "x"})
		res = h.call(http.MethodPatch, "/tables/Items/columns/Count?dry_run=true", map[string]interface{}{"uidt": "number"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		preview := obj(t, res)
		assert.Equal(t, float64(2), preview["filled_values"])
		assert.Equal(t, float64(1), preview["values_lost"])
		assert.Equal(t, true, preview["exact"])
		assert.Contains(t, h.call(http.MethodGet, "/tables/Items", nil).Raw, `"name":"Count"`, "dry run changed nothing")

		res = h.call(http.MethodPatch, "/tables/Items/columns/Count", map[string]interface{}{"uidt": "number"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, "number", obj(t, res)["uidt"])
	})

	t.Run("PATCH columns: errors", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Items/columns/SKU", map[string]interface{}{"title": "Name"})
		assert.Equal(t, http.StatusConflict, res.Status, "title taken: %s", res.Raw)

		res = h.call(http.MethodPatch, "/tables/Items/columns/Name?dry_run=true", map[string]interface{}{"title": "N"})
		assert.Equal(t, http.StatusBadRequest, res.Status, "dry_run needs a type change: %s", res.Raw)

		res = h.call(http.MethodPatch, "/tables/Items/columns/Name", map[string]interface{}{"empty_first": true})
		assert.Equal(t, http.StatusBadRequest, res.Status, "empty_first needs a type change: %s", res.Raw)

		res = h.call(http.MethodPatch, "/tables/Items/columns/Nope", map[string]interface{}{"title": "X"})
		assert.Equal(t, http.StatusNotFound, res.Status, res.Raw)

		if sys := h.systemColumnTitle("Items"); sys != "" {
			res = h.call(http.MethodPatch, "/tables/Items/columns/"+sys, map[string]interface{}{"title": "X"})
			assert.Equal(t, http.StatusForbidden, res.Status, res.Raw)
			assert.Equal(t, "system_column", res.Body.code())
		}
	})

	t.Run("POST /tables/{table}/columns/reorder moves a column", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Items/columns/reorder", map[string]interface{}{"column": "Price", "before": "Name"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		cols := list(t, res)
		pos := map[string]int{}
		for i, c := range cols {
			pos[c["name"].(string)] = i
		}
		assert.Less(t, pos["Price"], pos["Name"])

		res = h.call(http.MethodPost, "/tables/Items/columns/reorder", map[string]interface{}{"column": "Price", "after": "Name"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		cols = list(t, res)
		for i, c := range cols {
			pos[c["name"].(string)] = i
		}
		assert.Greater(t, pos["Price"], pos["Name"])
	})

	t.Run("reorder: errors", func(t *testing.T) {
		for _, body := range []map[string]interface{}{
			{"column": "Price"},
			{"column": "Price", "before": "Name", "after": "SKU"},
			{"column": "Price", "before": "Price"},
		} {
			res := h.call(http.MethodPost, "/tables/Items/columns/reorder", body)
			assert.Equal(t, http.StatusBadRequest, res.Status, "%v: %s", body, res.Raw)
		}
		res := h.call(http.MethodPost, "/tables/Items/columns/reorder", map[string]interface{}{"column": "Price", "before": "Nope"})
		assert.Equal(t, http.StatusNotFound, res.Status, res.Raw)
	})

	t.Run("reorder: many moves into the same gap keep a strict order", func(t *testing.T) {
		// M6: each move halves the gap; check the order still holds after many moves
		for i := 0; i < 30; i++ {
			mover := "Note"
			if i%2 == 1 {
				mover = "Serial"
			}
			res := h.call(http.MethodPost, "/tables/Items/columns/reorder", map[string]interface{}{"column": mover, "after": "Name"})
			require.Equal(t, http.StatusOK, res.Status, "move %d: %s", i, res.Raw)
			cols := list(t, res)
			pos := map[string]int{}
			for j, c := range cols {
				pos[c["name"].(string)] = j
			}
			assert.Equal(t, pos["Name"]+1, pos[mover], "move %d: %s right after Name", i, mover)
		}
	})

	t.Run("DELETE /tables/{table}/columns/{column}: in_use, holds data, force", func(t *testing.T) {
		res := h.call(http.MethodDelete, "/tables/Items/columns/Serial", nil)
		require.Equal(t, http.StatusConflict, res.Status, res.Raw)
		assert.Equal(t, "in_use", res.Body.code())
		require.NotEmpty(t, res.Body.Error.Details)
		assert.Equal(t, "constraint", res.Body.Error.Details[0].Issue)

		res = h.call(http.MethodDelete, "/tables/Items/columns/Name", nil)
		require.Equal(t, http.StatusConflict, res.Status, "holds data: %s", res.Raw)
		assert.Equal(t, "conflict", res.Body.code())

		res = h.call(http.MethodDelete, "/tables/Items/columns/Name?force=true", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.NotContains(t, h.call(http.MethodGet, "/tables/Items", nil).Raw, `"name":"Name"`)

		res = h.call(http.MethodDelete, "/tables/Items/columns/Note", nil)
		assert.Equal(t, http.StatusOK, res.Status, "empty column, no dependents: %s", res.Raw)

		if sys := h.systemColumnTitle("Items"); sys != "" {
			res = h.call(http.MethodDelete, "/tables/Items/columns/"+sys, nil)
			assert.Equal(t, "system_column", res.Body.code(), res.Raw)
		}
	})
}

func TestSchemaRoutes_ConstraintsAndPrimaryKey(t *testing.T) {
	h := newHarness(t, true)
	h.createTable("Stock", col("SKU", "text"), col("Region", "text"), col("Qty", "number"))

	var uniqueID string
	t.Run("POST /tables/{table}/constraints adds a unique key", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Stock/constraints", map[string]interface{}{
			"title": "One SKU per region", "type": "unique", "columns": []string{"SKU", "Region"},
		})
		require.Equal(t, http.StatusCreated, res.Status, res.Raw)
		out := obj(t, res)
		uniqueID = out["id"].(string)
		assert.Regexp(t, `^con_`, uniqueID)
		assert.Equal(t, "ok", out["status"])
		assert.Equal(t, []interface{}{"SKU", "Region"}, out["columns"])

		// Postgres enforces it
		h.insert("Stock", map[string]interface{}{"SKU": "A", "Region": "IN", "Qty": 1})
		res = h.call(http.MethodPost, "/tables/Stock/records", map[string]interface{}{"fields": map[string]interface{}{"SKU": "A", "Region": "IN"}})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
	})

	t.Run("POST constraints: errors", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Stock/constraints", map[string]interface{}{"type": "nope"})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.GreaterOrEqual(t, len(res.Body.Error.Details), 2, "title and type reported together")

		res = h.call(http.MethodPost, "/tables/Stock/constraints", map[string]interface{}{
			"title": "Same again", "type": "unique", "columns": []string{"Region", "SKU"},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, "same columns in another order: %s", res.Raw)

		res = h.call(http.MethodPost, "/tables/Stock/constraints", map[string]interface{}{
			"title": "Ghost", "type": "unique", "columns": []string{"Nope"},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)

		h.insert("Stock", map[string]interface{}{"SKU": "B", "Region": "IN", "Qty": 2}, map[string]interface{}{"SKU": "C", "Region": "IN", "Qty": 2})
		res = h.call(http.MethodPost, "/tables/Stock/constraints", map[string]interface{}{
			"title": "Qty unique", "type": "unique", "columns": []string{"Qty"},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, "records repeat the value: %s", res.Raw)
	})

	t.Run("POST /tables/{table}/constraints/check is a dry run", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Stock/constraints/check", map[string]interface{}{
			"type": "check", "check": map[string]interface{}{"where": map[string]interface{}{
				"all": []interface{}{map[string]interface{}{"column": "Qty", "op": "gte", "value": 2}}}},
		})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		out := obj(t, res)
		assert.Equal(t, false, out["valid"])
		assert.Equal(t, float64(1), out["violations"], "the record with Qty 1")

		res = h.call(http.MethodPost, "/tables/Stock/constraints/check", map[string]interface{}{"type": "unique", "columns": []string{"Qty"}})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, false, obj(t, res)["valid"])

		assert.Len(t, list(t, h.call(http.MethodGet, "/tables/Stock/constraints?type=check", nil)), 0, "nothing saved")
	})

	var checkID string
	t.Run("POST a check constraint, with Idempotency-Key", func(t *testing.T) {
		body := map[string]interface{}{
			"title": "No negative stock", "type": "check",
			"check": map[string]interface{}{"category": "number_date", "where": map[string]interface{}{
				"all": []interface{}{map[string]interface{}{"column": "Qty", "op": "gte", "value": 0}}}},
		}
		res := h.call(http.MethodPost, "/tables/Stock/constraints", body, "Idempotency-Key", "con-check")
		require.Equal(t, http.StatusCreated, res.Status, res.Raw)
		checkID = obj(t, res)["id"].(string)
		again := h.call(http.MethodPost, "/tables/Stock/constraints", body, "Idempotency-Key", "con-check")
		assert.Equal(t, "true", again.Header.Get("Idempotent-Replayed"))

		res = h.call(http.MethodPost, "/tables/Stock/records", map[string]interface{}{"fields": map[string]interface{}{"SKU": "Z", "Region": "US", "Qty": -1}})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, "Postgres enforces the check: %s", res.Raw)
	})

	t.Run("GET /tables/{table}/constraints lists both kinds", func(t *testing.T) {
		res := h.call(http.MethodGet, "/tables/Stock/constraints", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		kinds := map[string]bool{}
		for _, c := range list(t, res) {
			kinds[c["type"].(string)] = true
		}
		assert.True(t, kinds["unique"] && kinds["check"], res.Raw)
		assert.Equal(t, http.StatusBadRequest, h.call(http.MethodGet, "/tables/Stock/constraints?type=x", nil).Status)
	})

	t.Run("PUT /tables/{table}/constraints/{constraint} changes title and columns; type can't change", func(t *testing.T) {
		res := h.call(http.MethodPut, "/tables/Stock/constraints/"+uniqueID, map[string]interface{}{"title": "SKU per region"})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, "SKU per region", obj(t, res)["title"])

		// A response can be sent back as it is
		echo := obj(t, res)
		echo["title"] = "SKU per region (echo)"
		res = h.call(http.MethodPut, "/tables/Stock/constraints/"+uniqueID, echo)
		assert.Equal(t, http.StatusOK, res.Status, res.Raw)

		res = h.call(http.MethodPut, "/tables/Stock/constraints/"+uniqueID, map[string]interface{}{"type": "check"})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)

		res = h.call(http.MethodPut, "/tables/Stock/constraints/con_nope", map[string]interface{}{"title": "x"})
		assert.Equal(t, http.StatusNotFound, res.Status, res.Raw)
	})

	t.Run("DELETE /tables/{table}/constraints/{constraint}", func(t *testing.T) {
		res := h.call(http.MethodDelete, "/tables/Stock/constraints/"+checkID, nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		res = h.call(http.MethodPost, "/tables/Stock/records", map[string]interface{}{"fields": map[string]interface{}{"SKU": "Y", "Region": "US", "Qty": -5}})
		assert.Equal(t, http.StatusCreated, res.Status, "the check is gone: %s", res.Raw)
		assert.Equal(t, http.StatusNotFound, h.call(http.MethodDelete, "/tables/Stock/constraints/"+checkID, nil).Status)
	})

	t.Run("GET and PUT /tables/{table}/primary-key", func(t *testing.T) {
		h.createTable("Parts", col("Code", "text"), col("Year", "number"))
		h.insert("Parts", map[string]interface{}{"Code": "P1", "Year": 2026}, map[string]interface{}{"Code": "P1", "Year": 2027})

		res := h.call(http.MethodGet, "/tables/Parts/primary-key", nil)
		require.Equal(t, http.StatusOK, res.Status, res.Raw)

		res = h.call(http.MethodPut, "/tables/Parts/primary-key", map[string]interface{}{"columns": []string{"Code"}})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, "Code repeats: %s", res.Raw)

		res = h.call(http.MethodPut, "/tables/Parts/primary-key", map[string]interface{}{"columns": []string{"Code", "Year"}})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		key := obj(t, res)["columns"].([]interface{})
		require.Len(t, key, 2)
		assert.Equal(t, "Code", key[0].(map[string]interface{})["name"])

		res = h.call(http.MethodPut, "/tables/Parts/primary-key", map[string]interface{}{"columns": []string{}})
		assert.Equal(t, http.StatusBadRequest, res.Status, res.Raw)
		res = h.call(http.MethodPut, "/tables/Parts/primary-key", map[string]interface{}{"columns": []string{"Nope"}})
		assert.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
	})
}

// systemColumnTitle is the title of a system column of the table (created_time), or "" when there is none
func (h *harness) systemColumnTitle(table string) string {
	h.t.Helper()
	var title string
	err := h.db.DB.QueryRow(fmt.Sprintf(
		`SELECT c.title FROM "%[1]s".columns c JOIN "%[1]s".models m ON m.id = c.model_id
		 WHERE m.base_id = $1 AND m.title = $2 AND COALESCE(c.system, false) = true
		   AND c.column_name IN ('created_time', 'last_modified_time') AND COALESCE(c.deleted, false) = false LIMIT 1`,
		h.schema), h.baseID, table).Scan(&title)
	if err != nil {
		return ""
	}
	return title
}
