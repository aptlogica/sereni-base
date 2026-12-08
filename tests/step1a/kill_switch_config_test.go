package step1a_test

// Order 43 (S13): the kill switch is read from PUBLIC_API_SCHEMA_WRITES_DISABLED. No database.

import (
	"testing"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKillSwitch_ReadFromEnvironment(t *testing.T) {
	t.Setenv("PUBLIC_API_SCHEMA_WRITES_DISABLED", "true")
	cfg, err := config.Load()
	require.NoError(t, err)
	assert.True(t, cfg.PublicAPI.SchemaWritesDisabled)

	t.Setenv("PUBLIC_API_SCHEMA_WRITES_DISABLED", "false")
	cfg, err = config.Load()
	require.NoError(t, err)
	assert.False(t, cfg.PublicAPI.SchemaWritesDisabled)
}
