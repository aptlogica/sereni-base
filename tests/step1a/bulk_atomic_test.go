package step1a_test

// Order 2 (1.3, D1): bulk create, update and delete are all-or-nothing. The docs promise "if one record
// fails, nothing is changed"; these tests make Postgres itself reject one record in the middle of a request
// (a CHECK constraint, a trigger), after the API's own validation has passed, and read the table back.

import (
	"fmt"
	"net/http"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// columnName is the Postgres column of a field
func (h *harness) columnName(table, field string) string {
	h.t.Helper()
	var name string
	require.NoError(h.t, h.db.DB.QueryRow(fmt.Sprintf(
		`SELECT c.column_name FROM "%[1]s".columns c JOIN "%[1]s".models m ON m.id = c.model_id
		 WHERE m.base_id = $1 AND m.title = $2 AND c.title = $3 AND COALESCE(c.deleted, false) = false`,
		h.schema), h.baseID, table, field).Scan(&name))
	return name
}

// quantities reads the Qty of every record of the table, sorted
func (h *harness) quantities(table string) []float64 {
	h.t.Helper()
	res := h.call(http.MethodGet, "/tables/"+table+"/records?limit=100", nil)
	require.Equal(h.t, http.StatusOK, res.Status, res.Raw)
	out := []float64{}
	for _, r := range list(h.t, res) {
		if q, ok := r["fields"].(map[string]interface{})["Qty"].(float64); ok {
			out = append(out, q)
		}
	}
	sort.Float64s(out)
	return out
}

func TestBulkWrites_AllOrNothing(t *testing.T) {
	h := newHarness(t, true)
	h.createTable("Ledger", col("Title", "text"), col("Qty", "number"))
	table := h.recordsTable("Ledger")
	qty := h.columnName("Ledger", "Qty")
	// Passes the API's validation; only Postgres rejects it
	h.exec(fmt.Sprintf(`ALTER TABLE %s ADD CONSTRAINT step1a_no_13 CHECK (%q IS DISTINCT FROM 13)`, table, qty))

	recs := h.insert("Ledger",
		map[string]interface{}{"Title": "one", "Qty": 1},
		map[string]interface{}{"Title": "two", "Qty": 2},
		map[string]interface{}{"Title": "three", "Qty": 3},
	)
	require.Len(t, recs, 3)
	ids := []string{recs[0]["id"].(string), recs[1]["id"].(string), recs[2]["id"].(string)}

	t.Run("create: the database rejects the 3rd record, none is written", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Ledger/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Title": "new a", "Qty": 4}},
			map[string]interface{}{"fields": map[string]interface{}{"Title": "new b", "Qty": 5}},
			map[string]interface{}{"fields": map[string]interface{}{"Title": "new c", "Qty": 13}},
		}})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		require.NotEmpty(t, res.Body.Error.Details)
		require.NotNil(t, res.Body.Error.Details[0].Index)
		assert.Equal(t, 2, *res.Body.Error.Details[0].Index, "the failing record is named")
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("create: a bad value in the 2nd record is caught before anything is written", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Ledger/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"fields": map[string]interface{}{"Title": "ok", "Qty": 6}},
			map[string]interface{}{"fields": map[string]interface{}{"Title": "bad", "Qty": "not a number"}},
		}})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("update: the database rejects the 3rd change, the first two are rolled back", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Ledger/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": ids[0], "fields": map[string]interface{}{"Qty": 10}},
			map[string]interface{}{"id": ids[1], "fields": map[string]interface{}{"Qty": 11}},
			map[string]interface{}{"id": ids[2], "fields": map[string]interface{}{"Qty": 13}},
		}})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("update: a missing record fails the whole request", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Ledger/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": ids[0], "fields": map[string]interface{}{"Qty": 20}},
			map[string]interface{}{"id": "rec_999999", "fields": map[string]interface{}{"Qty": 21}},
		}})
		require.Equal(t, http.StatusNotFound, res.Status, res.Raw)
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("delete: a trigger stops the delete of one record, none is deleted", func(t *testing.T) {
		h.exec(fmt.Sprintf(`CREATE FUNCTION "%s".step1a_keep_three() RETURNS trigger AS $$ BEGIN
			IF OLD.%q = 3 THEN RAISE EXCEPTION 'Record three can''t be deleted'; END IF;
			RETURN OLD;
		END $$ LANGUAGE plpgsql`, h.schema, qty))
		h.exec(fmt.Sprintf(`CREATE TRIGGER step1a_keep_three BEFORE DELETE ON %s FOR EACH ROW EXECUTE FUNCTION "%s".step1a_keep_three()`, table, h.schema))
		defer h.exec(fmt.Sprintf(`DROP TRIGGER step1a_keep_three ON %s`, table))

		res := h.call(http.MethodPost, "/tables/Ledger/records/delete", map[string]interface{}{"ids": ids})
		require.Equal(t, http.StatusUnprocessableEntity, res.Status, res.Raw)
		assert.Contains(t, res.Body.Error.Message, "Record three can't be deleted", "the trigger's own message")
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("delete: a missing ID deletes nothing", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Ledger/records/delete", map[string]interface{}{"ids": []string{ids[0], "rec_999999"}})
		require.Equal(t, http.StatusNotFound, res.Status, res.Raw)
		assert.Equal(t, []float64{1, 2, 3}, h.quantities("Ledger"))
	})

	t.Run("and the happy paths still change every record", func(t *testing.T) {
		res := h.call(http.MethodPatch, "/tables/Ledger/records", map[string]interface{}{"records": []interface{}{
			map[string]interface{}{"id": ids[0], "fields": map[string]interface{}{"Qty": 7}},
			map[string]interface{}{"id": ids[1], "fields": map[string]interface{}{"Qty": 8}},
		}})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, []float64{3, 7, 8}, h.quantities("Ledger"))

		res = h.call(http.MethodPost, "/tables/Ledger/records/delete", map[string]interface{}{"ids": ids})
		require.Equal(t, http.StatusOK, res.Status, res.Raw)
		assert.Equal(t, []float64{}, h.quantities("Ledger"))
	})
}
