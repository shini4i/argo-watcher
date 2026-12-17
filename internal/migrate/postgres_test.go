package migrate

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/models"
)

// These tests exercise the compatibility floor against a real PostgreSQL. As with
// the other Postgres-backed tests in this repository they are skipped unless
// POSTGRES_DSN is set. Each test runs in a database of its own, so the repository's
// migrations are applied from scratch rather than onto a shared schema.
func newTestDatabase(t *testing.T) string {
	t.Helper()

	adminDSN := os.Getenv("POSTGRES_DSN")
	if adminDSN == "" {
		t.Skip("POSTGRES_DSN environment variable not set. Skipping integration test.")
	}

	parsed, err := url.Parse(adminDSN)
	require.NoError(t, err)

	name := fmt.Sprintf("migrate_test_%s", strings.ToLower(strings.ReplaceAll(t.Name(), "/", "_")))
	if len(name) > 63 {
		name = name[:63]
	}

	admin, err := sql.Open("pgx", adminDSN)
	require.NoError(t, err)
	defer func() { _ = admin.Close() }()

	// Identifiers cannot be bound as parameters, and the name is derived from the
	// test's own name rather than from any external input.
	_, err = admin.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS %q", name))
	require.NoError(t, err)
	_, err = admin.Exec(fmt.Sprintf("CREATE DATABASE %q", name))
	require.NoError(t, err)

	t.Cleanup(func() {
		cleanup, err := sql.Open("pgx", adminDSN)
		if err != nil {
			return
		}
		defer func() { _ = cleanup.Close() }()
		_, _ = cleanup.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS %q WITH (FORCE)", name))
	})

	parsed.Path = "/" + name
	return parsed.String()
}

func applyRepositoryMigrations(t *testing.T, dsn string) *migrate.Migrate {
	t.Helper()

	m, err := migrate.New("file://../../db/migrations", strings.Replace(dsn, "postgres://", "pgx5://", 1))
	require.NoError(t, err)
	require.NoError(t, m.Up())
	return m
}

func TestSchemaCompatibilityMigration(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	floor, err := postgresCompat{dsn: dsn}.MinBundledVersion()

	require.NoError(t, err)
	assert.Equal(t, uint(0), floor, "a schema with no destructive migration records no floor")
}

func TestMinBundledVersion_ReadsRecordedFloor(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec("UPDATE schema_compatibility SET min_bundled_version = 11 WHERE id = 1")
	require.NoError(t, err)

	floor, err := postgresCompat{dsn: dsn}.MinBundledVersion()

	require.NoError(t, err)
	assert.Equal(t, uint(11), floor)
}

func TestMinBundledVersion_TableAbsent(t *testing.T) {
	dsn := newTestDatabase(t)

	floor, err := postgresCompat{dsn: dsn}.MinBundledVersion()

	require.NoError(t, err, "a database predating the table must not be an error")
	assert.Equal(t, uint(0), floor)
}

// A table with no row must not read as "no floor recorded": that would collapse
// the floor to the grandfathered minimum and admit a build the schema rejects.
func TestMinBundledVersion_TablePresentButEmpty(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec("DELETE FROM schema_compatibility")
	require.NoError(t, err)

	floor, err := postgresCompat{dsn: dsn}.MinBundledVersion()

	require.Error(t, err)
	assert.ErrorContains(t, err, "holds no row")
	assert.Equal(t, uint(0), floor)
}

// The forward path from the settings to a migrated database, which the mocked tests cannot
// cover. A driver or connection-string regression surfaces here.
func TestMigratorRun_AppliesMigrationsToAFreshDatabase(t *testing.T) {
	src, err := source.Open("file://../../db/migrations")
	require.NoError(t, err)
	head, err := highestVersion(src)
	require.NoError(t, err)
	require.NoError(t, src.Close())

	for name, setEnv := range map[string]func(t *testing.T, dsn string){
		"DB_DSN": func(t *testing.T, dsn string) {
			t.Setenv("DB_DSN", dsn)
		},
		"individual settings": func(t *testing.T, dsn string) {
			parsed, err := pgconn.ParseConfig(dsn)
			require.NoError(t, err)
			t.Setenv("DB_DSN", "")
			t.Setenv("DB_HOST", parsed.Host)
			t.Setenv("DB_PORT", strconv.Itoa(int(parsed.Port)))
			t.Setenv("DB_USER", parsed.User)
			t.Setenv("DB_PASSWORD", parsed.Password)
			t.Setenv("DB_NAME", parsed.Database)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dsn := newTestDatabase(t)
			setEnv(t, dsn)
			t.Setenv("DB_MIGRATIONS_PATH", "../../db/migrations")

			cfg, err := NewMigrationConfig()
			require.NoError(t, err)
			migrator, err := NewMigrator(cfg)
			require.NoError(t, err)
			assert.Equal(t, head, migrator.bundledVersion)

			require.NoError(t, migrator.Run())

			db, err := sql.Open("pgx", dsn)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()

			var version uint
			var dirty bool
			require.NoError(t, db.QueryRow("SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty))
			assert.Equal(t, head, version, "the schema must end at the repository head")
			assert.False(t, dirty)
		})
	}
}

// The migrate CLI locks on a key derived from its URL path, leading slash included. A
// different key here would let the two migrate one database at the same time.
func TestOpenDriver_SharesTheMigrateCLILock(t *testing.T) {
	dsn := newTestDatabase(t)
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)

	driver, err := openDriver(dsn)
	require.NoError(t, err)
	defer func() { _ = driver.Close() }()
	require.NoError(t, driver.Lock())

	key, err := database.GenerateAdvisoryLockId(parsed.Path, "public", "schema_migrations")
	require.NoError(t, err)
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var acquired bool
	require.NoError(t, db.QueryRow("SELECT pg_try_advisory_lock($1)", key).Scan(&acquired))
	assert.False(t, acquired, "the migrate CLI's key must already be held")
}

func TestMigratorRun_RefusesADirtyDatabase(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec("UPDATE schema_migrations SET dirty = true")
	require.NoError(t, err)

	err = NewMigratorWithDriver(m, postgresCompat{dsn: dsn}, 99).Run()

	require.Error(t, err)
	assert.ErrorContains(t, err, "marked dirty")
}

// The tasks indexes are asserted by definition rather than by name, so what is
// pinned is the access path each query relies on.
func TestTasksIndexes(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var idIndexes []string
	rows, err := db.Query(`SELECT indexname FROM pg_indexes WHERE tablename = 'tasks' AND indexdef LIKE '%(id)'`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		idIndexes = append(idIndexes, name)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"tasks_pkey"}, idIndexes, "the primary key is the only index id needs")

	// The hourly sweep deletes app-not-found tasks by age. Without this index the
	// status filter has nothing to seek on and the sweep reads the whole table.
	// Built from the constant the sweep filters on, so renaming the status fails here.
	predicate := fmt.Sprintf("%%WHERE ((status)::text = '%s'::text)", models.StatusAppNotFoundMessage)
	var appNotFound int
	require.NoError(t, db.QueryRow(`
		SELECT count(*) FROM pg_indexes
		WHERE tablename = 'tasks'
		  AND indexdef LIKE '%(created)%'
		  AND indexdef LIKE $1`, predicate).Scan(&appNotFound))
	assert.Equal(t, 1, appNotFound, "the app-not-found sweep needs a partial index on created")
}

func TestSchemaCompatibilitySingleRow(t *testing.T) {
	dsn := newTestDatabase(t)
	m := applyRepositoryMigrations(t, dsn)
	defer func() { _, _ = m.Close() }()

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.Exec("INSERT INTO schema_compatibility (id, min_bundled_version) VALUES (2, 5)")

	require.Error(t, err, "the CHECK constraint must keep the table to a single row")
	assert.ErrorContains(t, err, "schema_compatibility_id_check")
}

// An older build meeting the recorded floor starts against the newer schema; one
// below it refuses. Both run against a database migrated to the repository's head.
func TestMigratorRun_AgainstRealSchema(t *testing.T) {
	tests := []struct {
		name        string
		floor       int
		bundled     uint
		errContains string
	}{
		{name: "no floor recorded", floor: 0, bundled: 4},
		{name: "build meets the floor", floor: 4, bundled: 4},
		{name: "build below the floor", floor: 9, bundled: 4, errContains: "up to at least 9"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn := newTestDatabase(t)
			m := applyRepositoryMigrations(t, dsn)
			defer func() { _, _ = m.Close() }()

			db, err := sql.Open("pgx", dsn)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			_, err = db.Exec("UPDATE schema_compatibility SET min_bundled_version = $1 WHERE id = 1", tt.floor)
			require.NoError(t, err)

			migrator := NewMigratorWithDriver(m, postgresCompat{dsn: dsn}, tt.bundled)

			err = migrator.Run()

			if tt.errContains == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

// Rolling back 000014 must refuse while a token depends on app_prefixes: the old
// schema has no column for it, so dropping one would narrow or invalidate the token.
func TestAppTokenPrefixesRollback(t *testing.T) {
	refused := []struct {
		name     string
		apps     string
		prefixes string
	}{
		{name: "prefix_only", apps: `[]`, prefixes: `["whatever-"]`},
		{name: "mixed", apps: `["whatever"]`, prefixes: `["whatever-review-"]`},
	}

	for _, test := range refused {
		t.Run("refuses a "+test.name+" token", func(t *testing.T) {
			dsn := newTestDatabase(t)
			m := applyRepositoryMigrations(t, dsn)
			defer func() { _, _ = m.Close() }()

			db, err := sql.Open("pgx", dsn)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			insertAppToken(t, db, test.apps, test.prefixes)

			err = m.Migrate(13)

			require.ErrorContains(t, err, "prefix-scoped tokens")
			var prefixes string
			require.NoError(t, db.QueryRow("SELECT app_prefixes::text FROM app_tokens").Scan(&prefixes))
			assert.JSONEq(t, test.prefixes, prefixes, "a refused rollback must leave the token's scope intact")
		})
	}

	t.Run("rolls back once no token uses a prefix", func(t *testing.T) {
		dsn := newTestDatabase(t)
		m := applyRepositoryMigrations(t, dsn)
		defer func() { _, _ = m.Close() }()

		db, err := sql.Open("pgx", dsn)
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		insertAppToken(t, db, `["app1"]`, `[]`)

		require.NoError(t, m.Migrate(13))

		var columns int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'app_tokens' AND column_name = 'app_prefixes'`).Scan(&columns))
		assert.Zero(t, columns)

		// The restored constraint must again demand a non-empty apps list.
		_, err = db.Exec(`INSERT INTO app_tokens (token_hash, apps, all_apps, hint, created_by)
			VALUES ('\x02'::bytea, '[]'::jsonb, false, 'aaaa', 'test')`)
		require.ErrorContains(t, err, "app_tokens_scope_exclusive")
	})
}

// insertAppToken stores a bare token row with the given scope, bypassing the store
// so the test depends on the schema alone.
func insertAppToken(t *testing.T, db *sql.DB, apps, prefixes string) {
	t.Helper()

	_, err := db.Exec(`INSERT INTO app_tokens (token_hash, apps, app_prefixes, all_apps, hint, created_by)
		VALUES ('\x01'::bytea, $1::jsonb, $2::jsonb, false, 'aaaa', 'test')`, apps, prefixes)
	require.NoError(t, err)
}
