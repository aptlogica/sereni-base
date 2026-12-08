package step1a_test

// Order 3 (S12): the guards in front of every schema write, in the documented order: kill switch, per-base
// switch, per-base lock; and the actor a write is made in the name of.
// Order 43 (S13, S18, S20): the kill switch, one schema write per base across server instances, and the time
// limits of key-rebuilding changes.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callWithin sends a request that gives up after d, as a client with a timeout would. A schema write that is
// still waiting for the lock when d runs out answers 503 at once, instead of after the full 30 seconds.
func callWithin(t *testing.T, r http.Handler, d time.Duration, method, fullPath string, body interface{}) response {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	req := httptest.NewRequest(method, fullPath, bytes.NewReader(raw)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	out := response{Status: w.Code, Header: w.Header(), Raw: w.Body.String()}
	if w.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out.Body), w.Body.String())
	}
	return out
}

// holdSchemaLock takes the base's schema lock in Postgres from outside the API, the way another server
// instance in the middle of a schema write holds it. The returned func releases it.
func (h *harness) holdSchemaLock() func() {
	h.t.Helper()
	tx, err := h.db.DB.Begin()
	require.NoError(h.t, err)
	var got bool
	require.NoError(h.t, tx.QueryRow(`SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))`,
		"sereni:schema-write:"+h.baseID).Scan(&got))
	require.True(h.t, got, "the lock should be free")
	released := false
	release := func() {
		if !released {
			released = true
			_ = tx.Rollback()
		}
	}
	h.t.Cleanup(release)
	return release
}

func TestSchemaGuards_BaseManagementOff(t *testing.T) {
	h := newHarness(t, false)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/tables"},
		{http.MethodPatch, "/tables/Any"},
		{http.MethodDelete, "/tables/Any"},
		{http.MethodPost, "/tables/Any/columns"},
		{http.MethodPatch, "/tables/Any/columns/X"},
		{http.MethodDelete, "/tables/Any/columns/X"},
		{http.MethodPost, "/tables/Any/columns/reorder"},
		{http.MethodGet, "/tables/Any/constraints"},
		{http.MethodPost, "/tables/Any/constraints"},
		{http.MethodPost, "/tables/Any/constraints/check"},
		{http.MethodPut, "/tables/Any/constraints/C"},
		{http.MethodDelete, "/tables/Any/constraints/C"},
		{http.MethodGet, "/tables/Any/primary-key"},
		{http.MethodPut, "/tables/Any/primary-key"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			res := h.call(tc.method, tc.path, map[string]interface{}{"name": "X"})
			assert.Equal(t, http.StatusForbidden, res.Status, res.Raw)
			assert.Equal(t, "feature_disabled", res.Body.code())
		})
	}

	t.Run("reads that don't need the feature still work", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables", nil).Status)
	})

	t.Run("turning it on takes effect on a fresh server", func(t *testing.T) {
		h.setBaseManagement(true, h.enablerID)
		_, r := h.newServer()
		res := callOn(t, r, http.MethodPost, h.path("/tables"), map[string]interface{}{"name": "Now on"})
		assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
	})
}

func TestSchemaGuards_KillSwitch(t *testing.T) {
	h := newHarness(t, true)
	h.createTable("Before", col("Name", "text"))

	h.api.WithSchemaWritesDisabled(true)
	t.Run("every schema write answers 403 feature_disabled", func(t *testing.T) {
		for _, tc := range []struct {
			method, path string
			body         interface{}
		}{
			{http.MethodPost, "/tables", map[string]interface{}{"name": "Blocked"}},
			{http.MethodPatch, "/tables/Before", map[string]interface{}{"name": "Renamed"}},
			{http.MethodDelete, "/tables/Before", nil},
			{http.MethodPost, "/tables/Before/columns", col("Extra", "text")},
			{http.MethodPut, "/tables/Before/primary-key", map[string]interface{}{"columns": []string{"Name"}}},
		} {
			res := h.call(tc.method, tc.path, tc.body)
			assert.Equal(t, http.StatusForbidden, res.Status, "%s %s: %s", tc.method, tc.path, res.Raw)
			assert.Equal(t, "feature_disabled", res.Body.code())
			assert.Contains(t, res.Body.Error.Message, "turned off on this server")
		}
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables/Before", nil).Status, "nothing changed")
	})

	t.Run("reads and record writes keep working", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables", nil).Status)
		assert.Equal(t, http.StatusOK, h.call(http.MethodGet, "/tables/Before/constraints", nil).Status)
		h.insert("Before", map[string]interface{}{"Name": "still writable"})
	})

	t.Run("turned off again, writes work at once", func(t *testing.T) {
		h.api.WithSchemaWritesDisabled(false)
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{"name": "After"})
		assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
	})

	t.Run("it is per server: another instance without the switch still writes", func(t *testing.T) {
		h.api.WithSchemaWritesDisabled(true)
		defer h.api.WithSchemaWritesDisabled(false)
		_, other := h.newServer()
		res := callOn(t, other, http.MethodPost, h.path("/tables"), map[string]interface{}{"name": "Other server"})
		assert.Equal(t, http.StatusCreated, res.Status, "each server reads its own config: %s", res.Raw)
	})
}

func TestSchemaGuards_ActorFallback(t *testing.T) {
	h := newHarness(t, true)

	h.createTable("By enabler")
	assert.Equal(t, h.enablerID, h.modelCreatedBy("By enabler"), "writes are made in the name of the user who turned base management on")

	// That user leaves: writes fall back to the base owner
	h.exec(fmt.Sprintf(`UPDATE "%s".users SET is_deleted = true WHERE id = $1`, h.schema), h.enablerID)
	h.createTable("By owner (user deleted)")
	assert.Equal(t, h.ownerID, h.modelCreatedBy("By owner (user deleted)"))

	// Back, but no longer a member of the workspace: still the owner
	h.exec(fmt.Sprintf(`UPDATE "%s".users SET is_deleted = false WHERE id = $1`, h.schema), h.enablerID)
	h.exec(fmt.Sprintf(`DELETE FROM "%s".workspace_members WHERE user_id = $1`, h.schema), h.enablerID)
	h.createTable("By owner (left workspace)")
	assert.Equal(t, h.ownerID, h.modelCreatedBy("By owner (left workspace)"))
}

func TestSchemaLock_AcrossServerInstances(t *testing.T) {
	h := newHarness(t, true)
	_, serverB := h.newServer()

	t.Run("while another instance holds the base's lock, a write waits and then answers 503 with Retry-After", func(t *testing.T) {
		release := h.holdSchemaLock()
		defer release()
		for name, r := range map[string]http.Handler{"server A": h.router, "server B": serverB} {
			res := callWithin(t, r, time.Second, http.MethodPost, h.path("/tables"), map[string]interface{}{"name": "Blocked " + name})
			assert.Equal(t, http.StatusServiceUnavailable, res.Status, "%s: %s", name, res.Raw)
			assert.Equal(t, "unavailable", res.Body.code())
			assert.Equal(t, "5", res.Header.Get("Retry-After"))
		}
		release()
		assert.Equal(t, http.StatusNotFound, h.call(http.MethodGet, "/tables/"+url.PathEscape("Blocked server A"), nil).Status, "nothing was created")
	})

	t.Run("a waiting write goes ahead as soon as the lock is free", func(t *testing.T) {
		release := h.holdSchemaLock()
		done := make(chan response, 1)
		start := time.Now()
		go func() {
			done <- callOn(t, serverB, http.MethodPost, h.path("/tables"), map[string]interface{}{"name": "Waited"})
		}()
		time.Sleep(700 * time.Millisecond)
		release()
		select {
		case res := <-done:
			assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
			assert.GreaterOrEqual(t, time.Since(start), 700*time.Millisecond, "it waited for the lock")
		case <-time.After(20 * time.Second):
			t.Fatal("the waiting write never finished")
		}
	})

	t.Run("two instances writing to the same base at once: both succeed, one after the other", func(t *testing.T) {
		results := make(chan response, 2)
		for i, r := range []http.Handler{h.router, serverB} {
			go func(i int, r http.Handler) {
				results <- callOn(t, r, http.MethodPost, h.path("/tables"), map[string]interface{}{
					"name": fmt.Sprintf("Parallel %d", i), "columns": []interface{}{col("A", "text"), col("B", "number")},
				})
			}(i, r)
		}
		for i := 0; i < 2; i++ {
			res := <-results
			assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
		}
	})

	t.Run("the lock is per base: another base is not blocked", func(t *testing.T) {
		other := newHarness(t, true)
		release := h.holdSchemaLock()
		defer release()
		res := callWithin(t, other.router, 5*time.Second, http.MethodPost, other.path("/tables"), map[string]interface{}{"name": "Free"})
		assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
	})

	t.Run("record writes don't take the schema lock", func(t *testing.T) {
		h.createTable("Rows", col("Name", "text"))
		release := h.holdSchemaLock()
		defer release()
		res := callWithin(t, h.router, 5*time.Second, http.MethodPost, h.path("/tables/Rows/records"),
			map[string]interface{}{"fields": map[string]interface{}{"Name": "x"}})
		assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
	})

	t.Run("a finished write leaves no lock behind", func(t *testing.T) {
		// The lock is free right after a write, also after a failed one
		res := h.call(http.MethodPost, "/tables", map[string]interface{}{"name": "Waited"})
		require.Equal(t, http.StatusConflict, res.Status, res.Raw)
		release := h.holdSchemaLock()
		release()
	})
}

func TestSchemaChange_TimeLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 10-second lock limit")
	}
	h := newHarness(t, true)
	h.createTable("Busy", col("Code", "text"), col("Region", "text"))
	h.insert("Busy", map[string]interface{}{"Code": "A", "Region": "IN"})
	table := h.recordsTable("Busy")

	// holdTable keeps a long-running reader on the table: a key change needs a stronger lock and must wait
	holdTable := func() func() {
		tx, err := h.db.DB.Begin()
		require.NoError(t, err)
		_, err = tx.Exec(fmt.Sprintf(`LOCK TABLE %s IN ACCESS SHARE MODE`, table))
		require.NoError(t, err)
		return func() { _ = tx.Rollback() }
	}

	t.Run("adding a unique key gives up after the lock limit with 503, and changes nothing", func(t *testing.T) {
		release := holdTable()
		defer release()
		start := time.Now()
		res := h.call(http.MethodPost, "/tables/Busy/constraints", map[string]interface{}{
			"title": "Code unique", "type": "unique", "columns": []string{"Code"},
		})
		took := time.Since(start)
		assert.Equal(t, http.StatusServiceUnavailable, res.Status, res.Raw)
		assert.Equal(t, "unavailable", res.Body.code())
		assert.Equal(t, "5", res.Header.Get("Retry-After"))
		assert.Contains(t, res.Body.Error.Message, "Nothing was changed")
		assert.Less(t, took, 25*time.Second, "lock_timeout is 10s, not the 30s statement limit")
		release()
		assert.Len(t, list(t, h.call(http.MethodGet, "/tables/Busy/constraints?type=unique", nil)), 0)
	})

	t.Run("changing the primary key gives up the same way", func(t *testing.T) {
		release := holdTable()
		defer release()
		res := h.call(http.MethodPut, "/tables/Busy/primary-key", map[string]interface{}{"columns": []string{"Code"}})
		assert.Equal(t, http.StatusServiceUnavailable, res.Status, res.Raw)
		assert.Equal(t, "unavailable", res.Body.code())
	})

	t.Run("without the reader, the same changes work", func(t *testing.T) {
		res := h.call(http.MethodPost, "/tables/Busy/constraints", map[string]interface{}{
			"title": "Code unique", "type": "unique", "columns": []string{"Code"},
		})
		assert.Equal(t, http.StatusCreated, res.Status, res.Raw)
		res = h.call(http.MethodPut, "/tables/Busy/primary-key", map[string]interface{}{"columns": []string{"Code", "Region"}})
		assert.Equal(t, http.StatusOK, res.Status, res.Raw)
	})

	t.Run("the limits don't leak into the connection pool", func(t *testing.T) {
		// SET LOCAL ends with its transaction: a plain query on the pool sees the server defaults
		for i := 0; i < 10; i++ {
			var lockTimeout string
			require.NoError(t, h.db.DB.QueryRow(`SHOW lock_timeout`).Scan(&lockTimeout))
			assert.NotEqual(t, "10s", lockTimeout)
		}
	})
}
