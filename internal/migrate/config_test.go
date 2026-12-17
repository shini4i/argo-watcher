package migrate

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parseDSN reads the connection string back the way the driver does.
func parseDSN(t *testing.T, cfg *MigrationConfig) *pgconn.Config {
	t.Helper()
	parsed, err := pgconn.ParseConfig(cfg.DSN)
	require.NoError(t, err)
	return parsed
}

func TestNewMigrationConfig_Success(t *testing.T) {
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "testuser")
	t.Setenv("DB_PASSWORD", "testpassword!@#")
	t.Setenv("DB_NAME", "testdb")
	t.Setenv("DB_SSL_MODE", "require")
	// Unset the custom path to ensure the default is used.
	t.Setenv("DB_MIGRATIONS_PATH", "")

	cfg, err := NewMigrationConfig()

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "/app/db/migrations", cfg.MigrationsPath)

	parsed := parseDSN(t, cfg)
	assert.Equal(t, "localhost", parsed.Host)
	assert.Equal(t, uint16(5432), parsed.Port)
	assert.Equal(t, "testdb", parsed.Database)
	assert.Equal(t, 10*time.Second, parsed.ConnectTimeout)
	assert.NotNil(t, parsed.TLSConfig)
	assert.Empty(t, parsed.Fallbacks, "require allows no cleartext fallback")
}

func TestNewMigrationConfig_ConnectTimeoutOverride(t *testing.T) {
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "testuser")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("DB_NAME", "testdb")
	t.Setenv("DB_SSL_MODE", "require")
	t.Setenv("DB_CONNECT_TIMEOUT", "3")

	cfg, err := NewMigrationConfig()

	require.NoError(t, err)
	assert.Equal(t, 3*time.Second, parseDSN(t, cfg).ConnectTimeout)
}

// DB_DSN replaces the individual settings for the migrator as it does for the server, in
// both forms PostgreSQL accepts.
func TestNewMigrationConfig_CustomDSN(t *testing.T) {
	for name, dsn := range map[string]string{
		"keyword/value": "host=127.0.0.1 port=6432 user=u password=pa$word dbname=aw",
		"URI":           "postgres://u:pa$word@127.0.0.1:6432/aw",
	} {
		t.Run(name, func(t *testing.T) {
			for _, unused := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
				t.Setenv(unused, "")
			}
			t.Setenv("DB_DSN", dsn)
			// Inert behind DB_DSN, so a stale typo must not block the migration.
			t.Setenv("DB_SSL_MODE", "requires")

			cfg, err := NewMigrationConfig()
			require.NoError(t, err)

			parsed := parseDSN(t, cfg)
			assert.Equal(t, "127.0.0.1", parsed.Host)
			assert.Equal(t, uint16(6432), parsed.Port)
			assert.Equal(t, "u", parsed.User)
			assert.Equal(t, "pa$word", parsed.Password)
			assert.Equal(t, "aw", parsed.Database)
			assert.Equal(t, 10*time.Second, parsed.ConnectTimeout)
		})
	}
}

func TestNewMigrationConfig_CustomPath(t *testing.T) {
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "testuser")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("DB_NAME", "testdb")
	t.Setenv("DB_MIGRATIONS_PATH", "/my/custom/path")

	cfg, err := NewMigrationConfig()

	require.NoError(t, err)
	assert.Equal(t, "/my/custom/path", cfg.MigrationsPath)
}

// TestNewMigrationConfig_ConnectTimeoutRejectsNonPositive verifies that a
// non-positive DB_CONNECT_TIMEOUT is rejected: 0 disables the dial timeout, which
// defeats the fail-fast guard, and a negative value is rejected by pgx's own DSN
// parsing. Both are turned into one early configuration error naming the variable.
func TestNewMigrationConfig_ConnectTimeoutRejectsNonPositive(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("DB_DSN", "")
			t.Setenv("DB_HOST", "localhost")
			t.Setenv("DB_PORT", "5432")
			t.Setenv("DB_USER", "testuser")
			t.Setenv("DB_PASSWORD", "testpassword")
			t.Setenv("DB_NAME", "testdb")
			t.Setenv("DB_CONNECT_TIMEOUT", value)

			cfg, err := NewMigrationConfig()

			assert.Nil(t, cfg)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "DB_CONNECT_TIMEOUT")
			assert.Contains(t, err.Error(), "must be at least 1 second")
		})
	}
}

// restoreEnvAfter puts the process environment back once the test finishes.
// os.Clearenv wipes it for the whole test binary, which would otherwise strip
// POSTGRES_DSN from every later test in this package and silently skip them.
func restoreEnvAfter(t *testing.T) {
	t.Helper()
	saved := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, entry := range saved {
			if key, value, found := strings.Cut(entry, "="); found {
				_ = os.Setenv(key, value)
			}
		}
	})
}

func TestNewMigrationConfig_ValidationError(t *testing.T) {
	restoreEnvAfter(t)
	os.Clearenv() // Ensure no conflicting variables are set.

	cfg, err := NewMigrationConfig()

	require.Error(t, err)
	assert.Nil(t, cfg)
	for _, name := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		assert.Contains(t, err.Error(), name)
	}
}

// TestNewMigrationConfig_EmptyRequiredRejected covers every connection setting, not just
// one. pgx drops an empty username outright and falls back
// to PGUSER or the OS user, so a blank DB_USER would connect as somebody else instead of
// failing — a malformed DSN that goes wrong silently rather than at connect time.
func TestNewMigrationConfig_EmptyRequiredRejected(t *testing.T) {
	t.Setenv("DB_DSN", "")
	required := []string{"DB_USER", "DB_PASSWORD", "DB_HOST", "DB_PORT", "DB_NAME"}

	for _, blanked := range required {
		t.Run(blanked, func(t *testing.T) {
			for _, name := range required {
				t.Setenv(name, "value")
			}
			t.Setenv(blanked, "") // set, but empty

			cfg, err := NewMigrationConfig()

			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), blanked)
			assert.Contains(t, err.Error(), "must be set")
		})
	}
}

// TestNewMigrationConfig_CredentialsSurviveTheDSN pins that the credentials the
// database receives are the ones configured, whatever characters they carry.
func TestNewMigrationConfig_CredentialsSurviveTheDSN(t *testing.T) {
	const (
		user     = "test user"
		password = `p@ss word+x/y?z#w&k=v%s'$HOME\`
	)

	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", user)
	t.Setenv("DB_PASSWORD", password)
	t.Setenv("DB_NAME", "testdb")
	t.Setenv("DB_SSL_MODE", "")

	cfg, err := NewMigrationConfig()
	require.NoError(t, err)

	parsed := parseDSN(t, cfg)
	assert.Equal(t, user, parsed.User)
	assert.Equal(t, password, parsed.Password)
	assert.Equal(t, "localhost", parsed.Host)
	assert.Equal(t, "testdb", parsed.Database)
}

// TestNewMigrationConfig_SSLMode pins that the migrator follows the server: the term is
// emitted only when the operator chose one, so `argo-watcher --migrate` is not pinned to
// cleartext and PGSSLMODE applies to it too.
func TestNewMigrationConfig_SSLMode(t *testing.T) {
	setEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("DB_DSN", "")
		t.Setenv("DB_HOST", "localhost")
		t.Setenv("DB_PORT", "5432")
		t.Setenv("DB_USER", "testuser")
		t.Setenv("DB_PASSWORD", "testpassword")
		t.Setenv("DB_NAME", "testdb")
		// Cleared, not merely unset: DB_SSL_MODE is the variable under test and a
		// developer shell or a sourced compose env carries it.
		t.Setenv("DB_SSL_MODE", "")
	}

	t.Run("omittedWhenUnset", func(t *testing.T) {
		setEnv(t)

		cfg, err := NewMigrationConfig()
		require.NoError(t, err)

		assert.NotContains(t, cfg.DSN, "sslmode")
	})

	// The migrator runs before the server in a deployment — a pre-upgrade hook Job or an
	// init container — so a typo surfaces here first and the server's own check is never
	// reached. Without this the operator sees golang-migrate's "sslmode is invalid".
	t.Run("rejectsAMisspelling", func(t *testing.T) {
		setEnv(t)
		t.Setenv("DB_SSL_MODE", "requires")

		cfg, err := NewMigrationConfig()

		assert.Nil(t, cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DB_SSL_MODE")
	})

	t.Run("emittedWhenSet", func(t *testing.T) {
		setEnv(t)
		t.Setenv("DB_SSL_MODE", "verify-full")

		cfg, err := NewMigrationConfig()
		require.NoError(t, err)

		assert.Contains(t, cfg.DSN, "sslmode='verify-full'")
	})
}
