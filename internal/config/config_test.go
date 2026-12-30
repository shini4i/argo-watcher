package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewServerConfig(t *testing.T) {
	t.Run("Success", func(t *testing.T) {
		setPostgresEnv(t)

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.NotNil(t, cfg)

		expectedUrl, _ := url.Parse("https://example.com")
		assert.Equal(t, *expectedUrl, cfg.ArgoUrl.URL)
		assert.Equal(t, "secret-token", cfg.ArgoToken)
		assert.Equal(t, "postgres", cfg.StateType)
	})

	t.Run("Invalid state type", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "invalid")

		_, err := NewServerConfig()
		assert.Error(t, err)
	})

	t.Run("Tokens with whitespace are trimmed", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "  secret-token\n")
		t.Setenv("ARGO_WATCHER_DEPLOY_TOKEN", "  deploy-token\n")
		t.Setenv("JWT_SECRET", "  jwt-secret\n")
		t.Setenv("JWT_ISSUER", "  https://ci.example.com\n")
		t.Setenv("JWT_AUDIENCE", "  argo-watcher\n")
		t.Setenv("WEBHOOK_AUTHORIZATION_HEADER_VALUE", "  Bearer webhook-token\n")
		t.Setenv("STATE_TYPE", "in-memory")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		// Go refuses to send a header value containing a newline.
		assert.Equal(t, "Bearer webhook-token", cfg.Webhook.Token)
		assert.Equal(t, "secret-token", cfg.ArgoToken)
		assert.Equal(t, "deploy-token", cfg.DeployToken)
		assert.Equal(t, "jwt-secret", cfg.JWTSecret)
		assert.Equal(t, "https://ci.example.com", cfg.JWTIssuer)
		assert.Equal(t, "argo-watcher", cfg.JWTAudience)
	})

	t.Run("OIDC issuer and client id are trimmed", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)
		t.Setenv("OIDC_ENABLED", "true")
		t.Setenv("OIDC_ISSUER_URL", "  https://idp.example.com/realms/x\n")
		t.Setenv("OIDC_CLIENT_ID", "  argo-watcher\n")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, "https://idp.example.com/realms/x", cfg.OIDC.IssuerURL)
		// Matched against the claim naming the token's client, so a stray newline
		// would refuse every token the provider issued for this very client.
		assert.Equal(t, "argo-watcher", cfg.OIDC.ClientId)
	})

	t.Run("a claim binding without JWT_SECRET warns that it is inert", func(t *testing.T) {
		// Without a secret no JWT strategy is registered, so the binding guards
		// nothing — the warning is the only sign the setting does not apply.
		for _, binding := range []string{"JWT_ISSUER", "JWT_AUDIENCE"} {
			t.Run(binding, func(t *testing.T) {
				t.Setenv("ARGO_URL", "https://example.com")
				t.Setenv("ARGO_TOKEN", "secret-token")
				setPostgresState(t)
				t.Setenv(binding, "value")
				logs := captureWarnings(t)

				_, err := NewServerConfig()

				assert.NoError(t, err)
				assert.Contains(t, logs.String(), "no effect without JWT_SECRET")
			})
		}
	})

	t.Run("a claim binding with JWT_SECRET does not warn", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)
		t.Setenv("JWT_SECRET", "jwt-secret")
		t.Setenv("JWT_ISSUER", "https://ci.example.com")
		logs := captureWarnings(t)

		_, err := NewServerConfig()

		assert.NoError(t, err)
		assert.NotContains(t, logs.String(), "no effect without JWT_SECRET")
	})

	t.Run("JWT claim bindings are unset by default", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Empty(t, cfg.JWTIssuer)
		assert.Empty(t, cfg.JWTAudience)
	})
}

// The database DSN carries a connect_timeout so an unreachable Postgres fails fast at
// startup instead of blocking on the OS TCP timeout.
func TestNewServerConfig_DatabaseConnectTimeout(t *testing.T) {
	t.Run("Default", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, 10, cfg.Db.ConnectTimeout)
		assert.Contains(t, cfg.Db.DSN, "connect_timeout=10")
	})

	t.Run("Override", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)
		t.Setenv("DB_CONNECT_TIMEOUT", "3")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, 3, cfg.Db.ConnectTimeout)
		assert.Contains(t, cfg.Db.DSN, "connect_timeout=3")
	})
}

// An explicitly supplied DB_DSN bypasses the default template, so it still gets a
// connect_timeout — while an operator-provided one is left untouched.
func TestNewServerConfig_ConnectTimeoutInjectedIntoCustomDSN(t *testing.T) {
	base := func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)
	}

	t.Run("Keyword/value DSN without connect_timeout", func(t *testing.T) {
		base(t)
		t.Setenv("DB_DSN", "host=db port=5432 user=u password=p dbname=aw sslmode=disable")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, "host=db port=5432 user=u password=p dbname=aw sslmode=disable connect_timeout=10", cfg.Db.DSN)
	})

	t.Run("URI DSN without connect_timeout", func(t *testing.T) {
		base(t)
		t.Setenv("DB_DSN", "postgres://db:5432/aw?sslmode=disable")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, "postgres://db:5432/aw?sslmode=disable&connect_timeout=10", cfg.Db.DSN)
	})

	t.Run("Operator connect_timeout is respected", func(t *testing.T) {
		base(t)
		t.Setenv("DB_CONNECT_TIMEOUT", "10")
		t.Setenv("DB_DSN", "host=db user=u connect_timeout=30")

		cfg, err := NewServerConfig()

		assert.NoError(t, err)
		assert.Equal(t, "host=db user=u connect_timeout=30", cfg.Db.DSN)
	})
}

// A non-positive DB_CONNECT_TIMEOUT is rejected: 0 (and negatives on libpq) mean
// "wait indefinitely" and would silently defeat the fail-fast guard.
func TestNewServerConfig_ConnectTimeoutValidation(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("ARGO_URL", "https://example.com")
			t.Setenv("ARGO_TOKEN", "secret-token")
			setPostgresState(t)
			t.Setenv("DB_CONNECT_TIMEOUT", value)

			cfg, err := NewServerConfig()

			assert.Nil(t, cfg)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "ConnectTimeout")
			assert.Contains(t, err.Error(), "must be at least 1 second")
		})
	}
}

func TestNewServerConfig_RequiredFieldsMissing(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")

	cfg, err := NewServerConfig()

	assert.Error(t, err)
	assert.Nil(t, cfg)
	// STATE_TYPE is intentionally not asserted: the project's Taskfile sets
	// STATE_TYPE=in-memory for `task test` runs.
	assert.Contains(t, err.Error(), "missing required environment variables:")
	assert.Contains(t, err.Error(), "ARGO_TOKEN")
}

func TestNewServerConfig_InvalidStateType_IsReadable(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "invalid")

	_, err := NewServerConfig()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "StateType")
	assert.Contains(t, err.Error(), "must be one of [postgres in-memory]")
	assert.Contains(t, err.Error(), `"invalid"`)
	assert.NotContains(t, err.Error(), "Key: 'ServerConfig.StateType'")
}

func TestNewServerConfig_InvalidArgoApiRetries_IsReadable(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("ARGO_API_RETRIES", "11")

	_, err := NewServerConfig()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "ArgoApiRetries")
	assert.Contains(t, err.Error(), "must be between 1 and 10")
	assert.Contains(t, err.Error(), "got 11")
}

// A required variable that is present but empty is rejected at parse time (the
// `,notEmpty` tag), not silently accepted and left to fail later.
func TestNewServerConfig_EmptyRequiredRejected(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("STATE_TYPE", "in-memory")
	t.Setenv("ARGO_TOKEN", "") // set, but empty

	_, err := NewServerConfig()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "ARGO_TOKEN")
	assert.Contains(t, err.Error(), "should not be empty")
}

func TestServerConfig_GetRetryAttempts(t *testing.T) {
	config := &ServerConfig{
		DeploymentTimeout: 60,
	}

	retryAttempts := config.GetRetryAttempts()

	assert.Equal(t, uint(5), retryAttempts)
}

func TestNewServerConfig_ArgoApiRetriesDefault(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)

	cfg, err := NewServerConfig()
	assert.NoError(t, err)
	assert.Equal(t, uint(3), cfg.ArgoApiRetries)
}

func TestNewServerConfig_ArgoApiRetriesCustom(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("ARGO_API_RETRIES", "5")

	cfg, err := NewServerConfig()
	assert.NoError(t, err)
	assert.Equal(t, uint(5), cfg.ArgoApiRetries)
}

// Zero attempts would cause infinite retries with retry-go.
func TestNewServerConfig_ArgoApiRetriesZeroRejected(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("ARGO_API_RETRIES", "0")

	_, err := NewServerConfig()
	assert.Error(t, err)
}

// 10 is the maximum.
func TestNewServerConfig_ArgoApiRetriesTooHighRejected(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("ARGO_API_RETRIES", "11")

	_, err := NewServerConfig()
	assert.Error(t, err)
}

// The KEYCLOAK_* variables were removed in 1.0.0, and a leftover one must fail
// startup naming its OIDC_* replacement. Ignoring them instead would boot an
// upgraded server with KEYCLOAK_ENABLED=true and authentication off — every read
// open, and the operator told nothing.
func TestNewServerConfig_KeycloakVariablesRejected(t *testing.T) {
	cases := map[string]struct {
		env      map[string]string
		mentions []string
		excludes []string
	}{
		"enable flag": {
			env:      map[string]string{"KEYCLOAK_ENABLED": "true"},
			mentions: []string{"KEYCLOAK_ENABLED", "OIDC_ENABLED"},
		},
		"issuer pair": {
			env:      map[string]string{"KEYCLOAK_URL": "https://kc.example.com", "KEYCLOAK_REALM": "argo-watcher"},
			mentions: []string{"KEYCLOAK_URL", "KEYCLOAK_REALM", "OIDC_ISSUER_URL"},
		},
		"client and groups": {
			env: map[string]string{
				"KEYCLOAK_CLIENT_ID":                 "argo-watcher",
				"KEYCLOAK_TOKEN_VALIDATION_INTERVAL": "5000",
				"KEYCLOAK_PRIVILEGED_GROUPS":         "admins,operators",
			},
			mentions: []string{
				"KEYCLOAK_CLIENT_ID", "OIDC_CLIENT_ID",
				"KEYCLOAK_TOKEN_VALIDATION_INTERVAL", "OIDC_TOKEN_VALIDATION_INTERVAL",
				"KEYCLOAK_PRIVILEGED_GROUPS", "OIDC_PRIVILEGED_GROUPS",
			},
		},
		// A leftover legacy variable is rejected even when the OIDC_* settings are
		// complete: dead config that once controlled authentication must be removed,
		// not silently shadowed.
		"alongside a complete OIDC config": {
			env: map[string]string{
				"OIDC_ENABLED":       "true",
				"OIDC_ISSUER_URL":    "https://authentik.example.com/application/o/aw/",
				"OIDC_CLIENT_ID":     "aw-oidc",
				"KEYCLOAK_CLIENT_ID": "legacy-client",
			},
			mentions: []string{"KEYCLOAK_CLIENT_ID", "OIDC_CLIENT_ID"},
		},
		// A chart that still renders the variable with no value must fail too: the
		// leftover has to be deleted, not blanked.
		"set but empty": {
			env:      map[string]string{"KEYCLOAK_ENABLED": ""},
			mentions: []string{"KEYCLOAK_ENABLED", "OIDC_ENABLED"},
		},
		// This case would ALSO fail validation, for a missing issuer. The rename must
		// win: told only "OIDC.IssuerURL must be set", an operator has no idea the
		// KEYCLOAK_URL they did set is the reason it is empty.
		"rename beats the downstream validation error": {
			env: map[string]string{
				"OIDC_ENABLED":   "true",
				"KEYCLOAK_URL":   "https://kc.example.com",
				"KEYCLOAK_REALM": "argo-watcher",
			},
			mentions: []string{"KEYCLOAK_URL", "KEYCLOAK_REALM", "OIDC_ISSUER_URL"},
			excludes: []string{"OIDC.IssuerURL"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ARGO_URL", "https://example.com")
			t.Setenv("ARGO_TOKEN", "secret-token")
			t.Setenv("STATE_TYPE", "in-memory")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			_, err := NewServerConfig()

			require.Error(t, err)
			for _, want := range tc.mentions {
				assert.Contains(t, err.Error(), want)
			}
			for _, unwanted := range tc.excludes {
				assert.NotContains(t, err.Error(), unwanted)
			}
		})
	}
}

// PrivilegedGroups is the OIDC field that fails silently when parsing is wrong: an entry
// carrying a stray space never matches the claim, so the crown, rollback and deploy-lock
// switch simply never appear. Operators rename a spaced KEYCLOAK_PRIVILEGED_GROUPS list
// verbatim, so entries are trimmed and blanks dropped.
func TestNewServerConfig_OIDCFieldsParse(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "in-memory")
	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_ISSUER_URL", "https://authentik.example.com/application/o/aw/")
	t.Setenv("OIDC_CLIENT_ID", "argo-watcher")
	t.Setenv("OIDC_TOKEN_VALIDATION_INTERVAL", "5000")
	// "Release Managers" carries an internal space, as AD and Entra group names do:
	// only the edges are trimmed, never the name itself.
	t.Setenv("OIDC_PRIVILEGED_GROUPS", "admins, operators ,,   Release Managers  ")

	cfg, err := NewServerConfig()

	require.NoError(t, err)
	assert.True(t, cfg.OIDC.Enabled)
	assert.Equal(t, "https://authentik.example.com/application/o/aw/", cfg.OIDC.IssuerURL)
	assert.Equal(t, "argo-watcher", cfg.OIDC.ClientId)
	assert.Equal(t, 5000, cfg.OIDC.TokenValidationInterval)
	assert.Equal(t, []string{"admins", "operators", "Release Managers"}, cfg.OIDC.PrivilegedGroups)
}

func TestNewServerConfig_OIDCValidation(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "in-memory")
	t.Setenv("OIDC_ENABLED", "true")

	_, err := NewServerConfig()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "OIDC.IssuerURL")
	assert.Contains(t, err.Error(), "OIDC.ClientId")
}

// The switch that closes GET /api/v1/tasks/{id} only has meaning while reads are protected at all,
// so setting it with OIDC disabled is a misconfiguration the operator must see: it
// would otherwise leave the endpoint open while reading as if it were closed.
func TestNewServerConfig_RequireTaskReadAuth(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
	}

	t.Run("defaults to off", func(t *testing.T) {
		baseEnv(t)

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.False(t, cfg.OIDC.RequireTaskReadAuth)
	})

	t.Run("accepted with OIDC enabled", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("OIDC_ENABLED", "true")
		t.Setenv("OIDC_ISSUER_URL", "https://idp.example.com/application/o/aw/")
		t.Setenv("OIDC_CLIENT_ID", "argo-watcher")
		t.Setenv("OIDC_REQUIRE_TASK_READ_AUTH", "true")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.True(t, cfg.OIDC.RequireTaskReadAuth)
	})

	t.Run("rejected with OIDC disabled", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("OIDC_REQUIRE_TASK_READ_AUTH", "true")

		_, err := NewServerConfig()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "OIDC.RequireTaskReadAuth")
		assert.Contains(t, err.Error(), "OIDC_ENABLED")
	})
}

// /api/v1/config exposes the OIDC block under the single canonical "oidc" key. The
// legacy "keycloak" mirror was removed in 1.0.0, so its absence is asserted here.
func TestServerConfig_JSONOIDCKey(t *testing.T) {
	cfg := &ServerConfig{
		OIDC: OIDCConfig{
			Enabled:   true,
			IssuerURL: "https://kc.example.com/realms/argo-watcher",
			ClientId:  "argo-watcher",
		},
	}

	jsonBytes, err := json.Marshal(cfg)
	require.NoError(t, err)

	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(jsonBytes, &decoded))

	oidcRaw, hasOIDC := decoded["oidc"]
	require.True(t, hasOIDC, "expected an oidc block")
	assert.NotContains(t, decoded, "keycloak", "the legacy keycloak mirror must be gone")
	assert.Contains(t, string(oidcRaw), `"issuer_url":"https://kc.example.com/realms/argo-watcher"`)

	// /api/v1/config is readable without a credential, and read policy is the
	// server's business, not bootstrap data any client needs.
	cfg.OIDC.RequireTaskReadAuth = true
	withPolicy, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.NotContains(t, string(withPolicy), "require_task_read_auth")
}

// The redeploy button compares a task's stored timeout with this value.
func TestServerConfig_JSONCarriesTheDeploymentTimeout(t *testing.T) {
	jsonBytes, err := json.Marshal(&ServerConfig{DeploymentTimeout: 900})

	require.NoError(t, err)
	assert.Contains(t, string(jsonBytes), `"deployment_timeout":900`)
}

func TestServerConfig_JSONExcludesSensitiveFields(t *testing.T) {
	databaseConfig := DatabaseConfig{}
	config := &ServerConfig{
		ArgoToken:   "secret-token",
		DeployToken: "deploy-token",
		Db:          databaseConfig,
	}

	jsonBytes, err := json.Marshal(config)
	assert.NoError(t, err)

	jsonString := string(jsonBytes)

	assert.NotContains(t, jsonString, "secret-token")
	assert.NotContains(t, jsonString, "db-password")
	assert.NotContains(t, jsonString, "deploy-token")
}

// GET /api/v1/config is unauthenticated: how to reach a notification receiver must not be
// readable by anyone who can reach the server, since a webhook URL is itself the credential.
// The `enabled` flags stay — they name no target, and argo-watcher-mcp forwards them.
func TestServerConfig_JSONOmitsNotificationTargets(t *testing.T) {
	config := &ServerConfig{
		SkipTlsVerify:    true,
		LockdownSchedule: "Mon-Fri 09:00-18:00",
		Webhook: WebhookConfig{
			Enabled: true,
			Url:     "https://hooks.example.com/services/T000/B000/XXXX",
			Token:   "webhook-token",
		},
		Mattermost: MattermostConfig{
			Enabled:   true,
			Url:       "https://mattermost.example.com",
			ChannelId: "channel-id",
			Token:     "mattermost-token",
		},
	}

	jsonBytes, err := json.Marshal(config)
	require.NoError(t, err)
	jsonString := string(jsonBytes)

	assert.NotContains(t, jsonString, "hooks.example.com")
	assert.NotContains(t, jsonString, "webhook-token")
	assert.NotContains(t, jsonString, "mattermost.example.com")
	assert.NotContains(t, jsonString, "mattermost-token")
	assert.NotContains(t, jsonString, "channel-id")

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(jsonBytes, &decoded))
	assert.Equal(t, true, decoded["webhook"].(map[string]any)["enabled"])
	assert.Equal(t, true, decoded["mattermost"].(map[string]any)["enabled"])
	assert.Equal(t, "Mon-Fri 09:00-18:00", decoded["lockdown_schedule"])
	assert.Equal(t, true, decoded["skip_tls_verify"])
	assert.Contains(t, jsonString, "argo_cd_url")
	assert.Contains(t, jsonString, "oidc")
}

// Revalidating every 10s would turn every UI refresh into provider traffic.
func TestServerConfig_DefaultValidationInterval(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "in-memory")

	cfg, err := NewServerConfig()

	require.NoError(t, err)
	assert.Equal(t, 300000, cfg.OIDC.TokenValidationInterval)
}

func TestNewServerConfig_TaskRetention(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		setPostgresState(t)
	}

	t.Run("defaults to off with a one year window", func(t *testing.T) {
		baseEnv(t)

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.False(t, cfg.TaskRetentionEnabled)
		assert.Equal(t, 365, cfg.TaskRetentionDays)
	})

	t.Run("custom window accepted", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("TASK_RETENTION_ENABLED", "true")
		t.Setenv("TASK_RETENTION_DAYS", "30")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.True(t, cfg.TaskRetentionEnabled)
		assert.Equal(t, 30, cfg.TaskRetentionDays)
	})

	// A zero or negative window would put the cutoff at or after now, deleting the
	// entire deployment history on the next sweep.
	t.Run("non-positive window rejected when enabled", func(t *testing.T) {
		for _, days := range []string{"0", "-1"} {
			t.Run(days, func(t *testing.T) {
				baseEnv(t)
				t.Setenv("TASK_RETENTION_ENABLED", "true")
				t.Setenv("TASK_RETENTION_DAYS", days)

				_, err := NewServerConfig()

				require.Error(t, err)
				assert.Contains(t, err.Error(), "TaskRetentionDays")
				assert.Contains(t, err.Error(), "must be between 1 and 36500 days")
			})
		}
	})

	// A window long enough to push the cutoff outside the range Postgres can
	// represent fails inside the hourly sweep, where it names no setting.
	t.Run("window beyond a century rejected when enabled", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("TASK_RETENTION_ENABLED", "true")
		t.Setenv("TASK_RETENTION_DAYS", "36501")

		_, err := NewServerConfig()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "TaskRetentionDays")
		assert.Contains(t, err.Error(), "got 36501")
	})

	t.Run("a century is accepted", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("TASK_RETENTION_ENABLED", "true")
		t.Setenv("TASK_RETENTION_DAYS", "36500")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, 36500, cfg.TaskRetentionDays)
	})

	// With the toggle off nothing is ever deleted, so the window is inert and must
	// not keep a server from starting.
	t.Run("non-positive window ignored when disabled", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("TASK_RETENTION_DAYS", "0")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.False(t, cfg.TaskRetentionEnabled)
	})

	// In-memory tasks die with the process, so retention has nothing to do there.
	// It is inert rather than contradictory, so it warns instead of failing startup.
	t.Run("accepted with in-memory state", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("STATE_TYPE", "in-memory")
		t.Setenv("TASK_RETENTION_ENABLED", "true")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.True(t, cfg.TaskRetentionEnabled)
	})
}

// The retention settings are server-side only: /api/v1/config is unauthenticated
// and no consumer reads them. Dropping the json:"-" tags would expose them under
// a Go-derived key such as TaskRetentionDays, so the check is by key substring
// and by value rather than by the snake_case name they would never carry.
func TestServerConfig_TaskRetentionNotExposed(t *testing.T) {
	cfg := &ServerConfig{TaskRetentionEnabled: true, TaskRetentionDays: 4242}

	jsonBytes, err := json.Marshal(cfg)
	require.NoError(t, err)

	assert.NotContains(t, strings.ToLower(string(jsonBytes)), "retention")
	assert.NotContains(t, string(jsonBytes), "4242", "the window must not leak under a renamed key either")
}

// The Gravatar fallback sends a hash of the signed-in user's email to a third party,
// so it must stay off unless an operator turns it on, and it must reach the UI through
// /api/v1/config for the browser to act on it.
func TestNewServerConfig_GravatarFallback(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
	}

	t.Run("defaults to off", func(t *testing.T) {
		baseEnv(t)

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.False(t, cfg.OIDC.GravatarFallback)
	})

	t.Run("enabled by the operator", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("OIDC_ENABLED", "true")
		t.Setenv("OIDC_ISSUER_URL", "https://idp.example.com/application/o/aw/")
		t.Setenv("OIDC_CLIENT_ID", "argo-watcher")
		t.Setenv("OIDC_GRAVATAR_FALLBACK", "true")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.True(t, cfg.OIDC.GravatarFallback)
	})

	t.Run("is published to the UI", func(t *testing.T) {
		cfg := &ServerConfig{OIDC: OIDCConfig{Enabled: true, GravatarFallback: true}}

		encoded, err := json.Marshal(cfg)

		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"gravatar_fallback":true`)
	})
}

// The config payload is a contract with external consumers (the CLI client, the Web
// UI, argo-watcher-mcp): argo_cd_url must be a URL string, not the fields of a
// url.URL, and it must survive a round trip so the client can rebuild the app URL.
func TestServerConfig_ArgoUrlIsAString(t *testing.T) {
	parsed, err := url.Parse("https://argo-cd.example.com/argocd")
	require.NoError(t, err)

	jsonBytes, err := json.Marshal(&ServerConfig{ArgoUrl: URL{URL: *parsed}})
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(jsonBytes, &decoded))
	assert.Equal(t, "https://argo-cd.example.com/argocd", decoded["argo_cd_url"])
}

// GET /api/v1/config is unauthenticated, and ARGO_URL may legitimately carry
// basic-auth userinfo. url.URL.String() renders the password in full, so the
// serialised form must drop it.
func TestServerConfig_ArgoUrlOmitsUserinfo(t *testing.T) {
	// Assembled rather than parsed from a literal: a userinfo-bearing URL in the
	// source trips the repository's secret scanner.
	parsed := url.URL{
		Scheme: "https",
		User:   url.UserPassword("admin", "s3cret"),
		Host:   "argo-cd.example.com",
		Path:   "/argocd",
	}

	jsonBytes, err := json.Marshal(&ServerConfig{ArgoUrl: URL{URL: parsed}})
	require.NoError(t, err)

	assert.NotContains(t, string(jsonBytes), "s3cret")
	assert.NotContains(t, string(jsonBytes), "admin")

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(jsonBytes, &decoded))
	assert.Equal(t, "https://argo-cd.example.com/argocd", decoded["argo_cd_url"])
}

func TestServerConfig_ArgoUrlRoundTrips(t *testing.T) {
	var cfg ServerConfig
	require.NoError(t, json.Unmarshal([]byte(`{"argo_cd_url":"https://argo-cd.example.com/argocd"}`), &cfg))

	assert.Equal(t, "https", cfg.ArgoUrl.Scheme)
	assert.Equal(t, "argo-cd.example.com", cfg.ArgoUrl.Host)
	assert.Equal(t, "/argocd", cfg.ArgoUrl.Path)
}

func TestNewServerConfig_RejectsUnparsableArgoUrl(t *testing.T) {
	t.Setenv("ARGO_URL", "://argo-cd.example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "in-memory")

	_, err := NewServerConfig()

	assert.ErrorContains(t, err, "missing protocol scheme")
}

// An ArgoCD published under a sub-path is reachable only with that path kept.
func TestNewServerConfig_ArgoUrlKeepsSubPath(t *testing.T) {
	t.Setenv("ARGO_URL", "https://platform.example.com/argocd/")
	t.Setenv("ARGO_TOKEN", "secret-token")
	t.Setenv("STATE_TYPE", "in-memory")

	cfg, err := NewServerConfig()

	require.NoError(t, err)
	assert.Equal(t, "/argocd/", cfg.ArgoUrl.Path)
}

// captureWarnings redirects the default logger into a buffer for the duration of a
// test, so an assertion can observe a warning NewServerConfig only logs.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs := &bytes.Buffer{}
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	return logs
}

// TestNewServerConfig_CredentialsSurviveTheDefaultDSN pins that the credentials the
// database receives are the ones configured. The default DSN is pgx keyword/value form,
// where an unquoted value ends at the first space — so a password carrying one used to
// reach Postgres truncated, and the server failed to connect naming nothing.
func TestNewServerConfig_CredentialsSurviveTheDefaultDSN(t *testing.T) {
	const (
		user     = "watch er"
		password = `p@ss word'with\odd chars`
		dbName   = "argo watcher"
	)

	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", user)
	t.Setenv("DB_PASSWORD", password)
	t.Setenv("DB_NAME", dbName)

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	// Parsed by pgx itself, so this asserts what the driver receives rather than how
	// the string happens to be spelled.
	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)

	assert.Equal(t, user, parsed.User)
	assert.Equal(t, password, parsed.Password)
	assert.Equal(t, dbName, parsed.Database)
	assert.Equal(t, "localhost", parsed.Host)
}

// TestNewServerConfig_TimeZoneStaysUnquotedForGorm pins an upstream constraint a tidy-up
// would undo: gorm's postgres driver reads the timezone with this very regex over the raw
// DSN instead of through pgx, so a quoted value reaches the server complete with quotes
// and Postgres refuses the connection with `invalid value for parameter "TimeZone"`.
func TestNewServerConfig_TimeZoneStaysUnquotedForGorm(t *testing.T) {
	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_TIMEZONE", "Europe/Riga")

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	gormTimeZoneMatcher := regexp.MustCompile("(time_zone|TimeZone|timezone)=(.*?)($|&| )")
	match := gormTimeZoneMatcher.FindStringSubmatch(cfg.Db.DSN)
	require.Len(t, match, 4, "the DSN must carry a timezone gorm can find")
	assert.Equal(t, "Europe/Riga", match[2], "gorm passes this value to the server verbatim")
}

// TestNewDatabaseConfig_AssemblesTheDSN pins what the struct tag used to give every
// caller for free. The state layer parses a DatabaseConfig without going through
// NewServerConfig, and an empty DSN does not fail loudly: pgx falls back to the OS user
// on a local socket, so the tests connect as somebody else instead of reporting it.
func TestNewDatabaseConfig_AssemblesTheDSN(t *testing.T) {
	t.Setenv("DB_DSN", "")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "watcher")
	t.Setenv("DB_PASSWORD", "watcher")
	t.Setenv("DB_NAME", "watcher")

	cfg, err := NewDatabaseConfig()
	require.NoError(t, err)

	parsed, err := pgconn.ParseConfig(cfg.DSN)
	require.NoError(t, err)
	assert.Equal(t, "watcher", parsed.User)
	assert.Equal(t, "watcher", parsed.Database)
	assert.Equal(t, "localhost", parsed.Host)
}

// An operator-supplied DSN is used as given apart from the connect timeout.
func TestNewDatabaseConfig_KeepsAnExplicitDSN(t *testing.T) {
	t.Setenv("DB_DSN", "host=elsewhere user=someone")

	cfg, err := NewDatabaseConfig()
	require.NoError(t, err)
	assert.Equal(t, "host=elsewhere user=someone connect_timeout=10", cfg.DSN)
}

// Every problem is reported at once, so an operator can fix them in one pass.
func TestNewDatabaseConfig_ReportsEveryProblem(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_HOST", "")
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("DB_SSL_MODE", "requires")

	_, err := NewDatabaseConfig()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "DB_HOST: must be set")
	assert.Contains(t, err.Error(), "DB_PASSWORD: must be set")
	assert.Contains(t, err.Error(), "DB_SSL_MODE must be one of")
	assert.NotContains(t, err.Error(), "DB_USER")
}

func TestNewDatabaseConfig_NonNumericConnectTimeoutRejected(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_CONNECT_TIMEOUT", "soon")

	_, err := NewDatabaseConfig()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid values:")
	assert.Contains(t, err.Error(), "ConnectTimeout")
}

// The server refuses a postgres deployment with a blank connection setting, as the
// migrator does: the driver would replace it with its own default and connect elsewhere.
func TestNewServerConfig_PostgresRequiresConnectionSettings(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_HOST", "")

	_, err := NewServerConfig()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "DB_HOST: must be set")
}

// Behind DB_DSN the individual connection settings are not needed.
func TestNewServerConfig_PostgresDSNNeedsNoConnectionSettings(t *testing.T) {
	setPostgresEnv(t)
	for _, name := range []string{"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		t.Setenv(name, "")
	}
	t.Setenv("DB_DSN", "host=db user=u")

	cfg, err := NewServerConfig()

	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(cfg.Db.DSN, "host=db user=u"))
}

// The in-memory state needs no database, so blank DB_* settings are fine.
func TestNewServerConfig_InMemoryIgnoresConnectionSettings(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("STATE_TYPE", "in-memory")
	t.Setenv("DB_HOST", "")

	_, err := NewServerConfig()

	require.NoError(t, err)
}

// A "$" in an operator's DSN is data, not a variable reference: expanding it would cut
// the password short and fail authentication without naming the cause.
func TestNewServerConfig_CustomDSNIsNotExpanded(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_DSN", "host=db user=u password=pa$word${DB_HOST}")

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)
	assert.Equal(t, "pa$word${DB_HOST}", parsed.Password)
}

// setPostgresEnv sets the minimum a postgres deployment needs, leaving DB_SSL_MODE and
// the PG* environment to the caller.
func setPostgresEnv(t *testing.T) {
	t.Helper()

	t.Setenv("ARGO_URL", "https://example.com")
	t.Setenv("ARGO_TOKEN", "secret-token")
	setPostgresState(t)
	// Cleared, not merely unset: these are exactly the variables under test, and a
	// developer shell or a sourced compose env carries them. Empty reads as unset on
	// both sides — caarlos0/env leaves the field "", and pgconn records a PG* variable
	// only when non-empty.
	t.Setenv("DB_SSL_MODE", "")
	t.Setenv("DB_DSN", "")
	t.Setenv("PGSSLMODE", "")
	t.Setenv("PGSSLROOTCERT", "")
}

// TestNewDatabaseConfig_SSLModeOmittedWhenUnset pins that an operator who sets no
// DB_SSL_MODE is left on pgx's own libpq-compatible default rather than having cleartext
// chosen for them. Asserted through the driver: `prefer` yields a usable TLS config plus
// one plaintext fallback, where `disable` yields a nil config and no fallback at all.
func TestNewDatabaseConfig_SSLModeOmittedWhenUnset(t *testing.T) {
	setPostgresEnv(t)

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	assert.NotContains(t, cfg.Db.DSN, "sslmode", "an unset DB_SSL_MODE must emit no term")

	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)
	assert.NotNil(t, parsed.TLSConfig, "pgx must negotiate TLS first")
	require.Len(t, parsed.Fallbacks, 1, "prefer appends exactly one plaintext fallback")
	assert.Nil(t, parsed.Fallbacks[0].TLSConfig)
}

// TestNewDatabaseConfig_SSLModeEmittedWhenSet pins that a mode the operator does choose
// still reaches the driver.
func TestNewDatabaseConfig_SSLModeEmittedWhenSet(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_SSL_MODE", "require")

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	assert.Contains(t, cfg.Db.DSN, "sslmode='require'")

	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)
	assert.NotNil(t, parsed.TLSConfig)
	assert.Empty(t, parsed.Fallbacks, "require does not fall back to cleartext")

	// The mirror of DoesNotOutrankPGSSLMODE: setting the variable pins the mode, so a
	// conflicting PGSSLMODE must lose.
	t.Run("outranksAConflictingPGSSLMODE", func(t *testing.T) {
		setPostgresEnv(t)
		t.Setenv("DB_SSL_MODE", "require")
		t.Setenv("PGSSLMODE", "disable")

		cfg, err := NewServerConfig()
		require.NoError(t, err)

		parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
		require.NoError(t, err)
		assert.NotNil(t, parsed.TLSConfig, "the pinned mode must win")
		assert.Empty(t, parsed.Fallbacks)
	})
}

// TestNewDatabaseConfig_PGSSLROOTCERTUpgradesTheMode pins the half of the rationale the
// prefer test cannot reach: PGSSLROOTCERT is what yields a verified connection, and the
// old always-present term discarded it silently. prefer only sets InsecureSkipVerify.
func TestNewDatabaseConfig_PGSSLROOTCERTUpgradesTheMode(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("PGSSLROOTCERT", "system")

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)
	require.NotNil(t, parsed.TLSConfig)
	assert.False(t, parsed.TLSConfig.InsecureSkipVerify, "the certificate must be verified")
	assert.Empty(t, parsed.Fallbacks, "verify-full allows no cleartext fallback")
}

// TestNewServerConfig_SSLModeInertBehindCustomDSN pins that an operator DSN is used
// verbatim and that DB_SSL_MODE being inert behind it is announced, not silent.
func TestNewServerConfig_SSLModeInertBehindCustomDSN(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("DB_DSN", "host=db user=u")
	t.Setenv("DB_SSL_MODE", "verify-full")

	warnings := captureWarnings(t)

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	assert.Equal(t, "host=db user=u connect_timeout=10", cfg.Db.DSN, "the operator's DSN is theirs")
	assert.Contains(t, warnings.String(), "DB_SSL_MODE has no effect when DB_DSN is set")

	// A stale value cannot reach the driver behind DB_DSN, so rejecting it would fail a
	// deployment that works. It is warned about, not validated.
	t.Run("aStaleInvalidValueDoesNotBlockStartup", func(t *testing.T) {
		setPostgresEnv(t)
		t.Setenv("DB_DSN", "host=db user=u")
		t.Setenv("DB_SSL_MODE", "requires")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, "host=db user=u connect_timeout=10", cfg.Db.DSN)
	})
}

// TestNewDatabaseConfig_SSLModeDoesNotOutrankPGSSLMODE is the point of the change. pgx
// merges connection-string settings after environment settings, so an always-present
// sslmode term silently beat the standard libpq way of hardening the hop: the operator
// got cleartext with no error and no warning.
func TestNewDatabaseConfig_SSLModeDoesNotOutrankPGSSLMODE(t *testing.T) {
	setPostgresEnv(t)
	t.Setenv("PGSSLMODE", "require")

	cfg, err := NewServerConfig()
	require.NoError(t, err)

	parsed, err := pgconn.ParseConfig(cfg.Db.DSN)
	require.NoError(t, err)
	assert.NotNil(t, parsed.TLSConfig, "PGSSLMODE must decide the transport")
	assert.Empty(t, parsed.Fallbacks, "require, from the environment, allows no cleartext fallback")
}

// TestNewServerConfig_SSLModeAllowlist pins that a typo names the variable at startup
// instead of surfacing later as an opaque driver parse error.
func TestNewServerConfig_SSLModeAllowlist(t *testing.T) {
	// Every accepted mode must also reach the driver intact. Parsing is the tripwire for
	// drift: a pgx bump that renames or drops a mode fails here, not at connect time.
	for _, mode := range postgresSSLModes {
		t.Run("accepts_"+mode, func(t *testing.T) {
			setPostgresEnv(t)
			t.Setenv("DB_SSL_MODE", mode)

			cfg, err := NewServerConfig()
			require.NoError(t, err)

			assert.Contains(t, cfg.Db.DSN, "sslmode='"+mode+"'")
			_, err = pgconn.ParseConfig(cfg.Db.DSN)
			assert.NoError(t, err, "pgx must still accept %q", mode)
		})
	}

	// A near-miss must fail closed. Pinned before someone adds a TrimSpace/ToLower
	// normalization and turns these into silent acceptance.
	for _, bad := range []string{"requires", "Require", " require"} {
		t.Run("rejects_"+bad, func(t *testing.T) {
			setPostgresEnv(t)
			t.Setenv("DB_SSL_MODE", bad)

			cfg, err := NewServerConfig()

			assert.Nil(t, cfg)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "SSLMode")
			assert.Contains(t, err.Error(), bad, "the error must quote the rejected value")
			assert.Contains(t, err.Error(), "verify-full", "and list what is accepted")
		})
	}

	// in-memory deployments never build a DSN, so the rule must not fire for them.
	t.Run("ignoredWhenStateIsInMemory", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
		t.Setenv("DB_SSL_MODE", "requires")

		_, err := NewServerConfig()

		assert.NoError(t, err)
	})
}

func TestNewServerConfig_MaxAnonymousRollouts(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
	}

	t.Run("defaults to no cap", func(t *testing.T) {
		baseEnv(t)

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Zero(t, cfg.MaxAnonymousRollouts)
	})

	t.Run("parses a cap", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("MAX_ANONYMOUS_ROLLOUTS", "5")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, uint(5), cfg.MaxAnonymousRollouts)
	})

	t.Run("rejects a cap beyond 32 bits", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("MAX_ANONYMOUS_ROLLOUTS", "18446744073709551615")

		_, err := NewServerConfig()

		require.Error(t, err)
		t.Log(err)
		assert.Contains(t, err.Error(), "MaxAnonymousRollouts")
	})

	t.Run("rejects a negative cap", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("MAX_ANONYMOUS_ROLLOUTS", "-1")

		_, err := NewServerConfig()

		assert.Error(t, err)
	})
}

func TestNewServerConfig_MetricsPort(t *testing.T) {
	t.Run("defaults to its own port", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, "9101", cfg.MetricsPort)
		assert.NotEqual(t, cfg.Port, cfg.MetricsPort)
	})

	t.Run("is configurable", func(t *testing.T) {
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
		t.Setenv("METRICS_PORT", "9200")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, "9200", cfg.MetricsPort)
	})
}

func TestNewServerConfig_MetricsAppExpiry(t *testing.T) {
	baseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ARGO_URL", "https://example.com")
		t.Setenv("ARGO_TOKEN", "secret-token")
		t.Setenv("STATE_TYPE", "in-memory")
	}

	t.Run("defaults to a day of idleness swept hourly", func(t *testing.T) {
		baseEnv(t)

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, 24*time.Hour, cfg.MetricsAppIdleTTL)
		assert.Equal(t, time.Hour, cfg.MetricsAppExpiryInterval)
	})

	t.Run("custom values accepted", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("METRICS_APP_IDLE_TTL", "6h")
		t.Setenv("METRICS_APP_EXPIRY_INTERVAL", "10m")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Equal(t, 6*time.Hour, cfg.MetricsAppIdleTTL)
		assert.Equal(t, 10*time.Minute, cfg.MetricsAppExpiryInterval)
	})

	t.Run("zero ttl disables expiry and ignores the interval", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("METRICS_APP_IDLE_TTL", "0")
		t.Setenv("METRICS_APP_EXPIRY_INTERVAL", "0")

		cfg, err := NewServerConfig()

		require.NoError(t, err)
		assert.Zero(t, cfg.MetricsAppIdleTTL)
	})

	t.Run("negative ttl rejected", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("METRICS_APP_IDLE_TTL", "-1h")

		_, err := NewServerConfig()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "MetricsAppIdleTTL")
	})

	t.Run("non-positive interval rejected while expiry is on", func(t *testing.T) {
		baseEnv(t)
		t.Setenv("METRICS_APP_EXPIRY_INTERVAL", "0")

		_, err := NewServerConfig()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "MetricsAppExpiryInterval")
	})
}

// setPostgresState selects the postgres state with every connection setting it requires.
func setPostgresState(t *testing.T) {
	t.Helper()

	t.Setenv("STATE_TYPE", "postgres")
	t.Setenv("DB_HOST", "db.example.com")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "watcher")
	t.Setenv("DB_PASSWORD", "dummy-not-a-real-secret")
	t.Setenv("DB_NAME", "watcher")
}
