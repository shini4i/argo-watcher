package logging

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInit(t *testing.T) {
	origLogger := slog.Default()
	origLevel := levelVar.Level()
	t.Cleanup(func() {
		slog.SetDefault(origLogger)
		levelVar.Set(origLevel)
	})

	Init("debug")
	assert.Equal(t, slog.LevelDebug, levelVar.Level())

	Init("warn")
	assert.Equal(t, slog.LevelWarn, levelVar.Level())

	// An unparseable level is a no-op on the level: it logs a warning and
	// leaves the previously configured level (warn) untouched.
	Init("invalid-level")
	assert.Equal(t, slog.LevelWarn, levelVar.Level())
}

// TestInitLogsLevelUnderOwnKey guards against the configured-level attribute
// reusing slog's built-in "level" key, which emits a JSON object with a
// duplicate key.
func TestInitLogsLevelUnderOwnKey(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	origStderr := os.Stderr
	origLogger := slog.Default()
	origLevel := levelVar.Level()
	os.Stderr = w
	t.Cleanup(func() {
		os.Stderr = origStderr
		slog.SetDefault(origLogger)
		levelVar.Set(origLevel)
	})

	Init("debug")
	os.Stderr = origStderr
	require.NoError(t, w.Close())

	out, err := io.ReadAll(r)
	require.NoError(t, err)
	line := string(out)
	assert.Contains(t, line, `"msg":"configured log level"`)
	assert.Equal(t, 1, strings.Count(line, `"level":`), line)
	assert.Contains(t, line, `"log_level":"DEBUG"`)
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		input     string
		want      slog.Level
		expectErr bool
	}{
		{"trace", slog.LevelDebug, false},
		{"debug", slog.LevelDebug, false},
		{"info", slog.LevelInfo, false},
		{"", slog.LevelInfo, false},
		{"WARN", slog.LevelWarn, false},
		{"warning", slog.LevelWarn, false},
		{"error", slog.LevelError, false},
		{"fatal", slog.LevelError, false},
		{"panic", slog.LevelError, false},
		{" Info ", slog.LevelInfo, false},
		{"bogus", slog.LevelInfo, true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parseLevel(tt.input)
			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
