package migrate

import (
	"fmt"

	envConfig "github.com/caarlos0/env/v11"

	"github.com/shini4i/argo-watcher/internal/config"
)

// MigrationConfig holds the configuration required for running migrations. DSN is a
// PostgreSQL connection string in either the URI or the keyword/value form.
type MigrationConfig struct {
	DSN            string `env:"-"`
	MigrationsPath string `env:"DB_MIGRATIONS_PATH" envDefault:"/app/db/migrations"`
}

// NewMigrationConfig reads the migrations path and the same DB_* settings the server
// uses, so both connect to the same database in the same way.
func NewMigrationConfig() (*MigrationConfig, error) {
	cfg, err := envConfig.ParseAs[MigrationConfig]()
	if err != nil {
		return nil, fmt.Errorf("invalid argo-watcher migration configuration: %w", err)
	}

	db, err := config.NewDatabaseConfig()
	if err != nil {
		return nil, err
	}
	cfg.DSN = db.DSN

	return &cfg, nil
}
