package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	envConfig "github.com/caarlos0/env/v11"

	"github.com/shini4i/argo-watcher/internal/helpers"
)

// maxTaskRetentionDays is the longest accepted retention window, a century. It
// exists to reject a mistyped value at startup: a window long enough to push the
// cutoff outside the timestamp range Postgres can represent fails inside the
// sweep instead, once an hour, without naming the setting at fault.
const maxTaskRetentionDays = 36500

// maxArgoApiTimeout is the ceiling on ARGO_API_TIMEOUT, in seconds. It is far
// below where `time.Duration(seconds) * time.Second` overflows int64 back into a
// non-positive value, which http.Client reads as no timeout at all.
const maxArgoApiTimeout = 3600

// maxDegradedGracePeriod is the ceiling on DEGRADED_GRACE_PERIOD, in seconds. It keeps the
// value far from the overflow of its conversion to time.Duration.
const maxDegradedGracePeriod = 3600

// URL is a url.URL that crosses every boundary as a URL string: the JSON of
// GET /api/v1/config and the structured logs, which would otherwise carry the
// eleven exported fields of a url.URL for every consumer to reassemble. It parses
// from a string too, so both env parsing and JSON decoding accept the same form.
type URL struct {
	url.URL
}

// MarshalText renders the URL as a string, minus any userinfo. encoding/json uses
// it, so the value serialises as "https://argo-cd.example.com" rather than as an
// object. Userinfo is dropped because GET /api/v1/config is unauthenticated and
// url.URL.String() renders basic-auth credentials, password included.
func (u URL) MarshalText() ([]byte, error) {
	u.User = nil
	return []byte(u.String()), nil
}

// UnmarshalText parses a URL string, rejecting one url.Parse cannot read. It backs
// both env parsing and JSON decoding of the config payload. Only the parse reason
// is returned: *url.Error quotes the value it rejected, which for ARGO_URL renders
// basic-auth credentials into the startup error, as MarshalText notes.
func (u *URL) UnmarshalText(text []byte) error {
	parsed, err := url.Parse(string(text))
	if err != nil {
		var parseErr *url.Error
		if errors.As(err, &parseErr) {
			err = parseErr.Err
		}
		return err
	}
	u.URL = *parsed
	return nil
}

// OIDCConfig holds the settings for the generic OIDC authentication provider.
// IssuerURL is the provider's issuer (e.g. "https://kc/realms/foo" for Keycloak
// or "https://authentik/application/o/argo-watcher/" for Authentik); the backend
// discovers the userinfo endpoint from it at runtime.
//
// TokenValidationInterval (milliseconds) bounds how stale a read authorization can be,
// capped per token by that token's own expiry. Zero revalidates every request, which
// multiplies UI refreshes into provider traffic.
//
// RequireTaskReadAuth closes GET /api/v1/tasks/{id}, the one read left open for
// clients that poll it without a credential. It is opt-in because turning it on
// fails every deployment driven by such a client; the unauthenticated_reads metric
// reports how many are left.
//
// GravatarFallback is opt-in because it discloses the user's email address to
// gravatar.com — hashed, but reversible for any address worth guessing.
type OIDCConfig struct {
	Enabled                 bool     `env:"OIDC_ENABLED" json:"enabled"`
	IssuerURL               string   `env:"OIDC_ISSUER_URL" json:"issuer_url,omitempty"`
	ClientId                string   `env:"OIDC_CLIENT_ID" json:"client_id,omitempty"`
	TokenValidationInterval int      `env:"OIDC_TOKEN_VALIDATION_INTERVAL" envDefault:"300000" json:"token_validation_interval"`
	PrivilegedGroups        []string `env:"OIDC_PRIVILEGED_GROUPS" json:"privileged_groups,omitempty"`
	RequireTaskReadAuth     bool     `env:"OIDC_REQUIRE_TASK_READ_AUTH" json:"-"`
	GravatarFallback        bool     `env:"OIDC_GRAVATAR_FALLBACK" json:"gravatar_fallback"`
}

type DatabaseConfig struct {
	Host     string `env:"DB_HOST"`
	Port     string `env:"DB_PORT"`
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	Name     string `env:"DB_NAME"`
	// No default: an always-present sslmode term outranks PGSSLMODE, so leaving it unset
	// keeps pgx on its own `prefer` and lets the standard libpq hardening apply.
	SSLMode string `env:"DB_SSL_MODE"`
	// ConnectTimeout bounds the initial connection attempt (in seconds) so an
	// unreachable Postgres fails fast instead of blocking on the OS TCP timeout.
	// It applies to the server and to the migrator.
	ConnectTimeout int    `env:"DB_CONNECT_TIMEOUT" envDefault:"10"`
	TimeZone       string `env:"DB_TIMEZONE" envDefault:"UTC"`
	// DSN is assembled from the fields above unless the operator supplies one, in
	// which case it is used verbatim — they own its encoding.
	DSN string `env:"DB_DSN"`
}

// NewDatabaseConfig reads and validates the DB_* settings for callers that need only the
// database, such as the migrator. Without DB_DSN every connection setting is required: the
// driver replaces a blank one with its own default, so it would connect somewhere else.
func NewDatabaseConfig() (DatabaseConfig, error) {
	const leadIn = "invalid argo-watcher database configuration:"

	db, err := envConfig.ParseAs[DatabaseConfig]()
	if err != nil {
		return DatabaseConfig{}, helpers.PrettifyEnvError(err, leadIn)
	}

	if problems := db.validate(); len(problems) > 0 {
		return DatabaseConfig{}, errors.New(leadIn + "\n" + strings.Join(problems, "\n"))
	}

	db.resolveDSN()

	return db, nil
}

// validate reports every problem with the settings: each blank connection setting, then
// each value that cannot work.
func (db DatabaseConfig) validate() []string {
	return append(db.missingSettings(), db.problems()...)
}

// missingSettings reports each blank connection setting. None is needed behind DB_DSN.
func (db DatabaseConfig) missingSettings() []string {
	if db.DSN != "" {
		return nil
	}

	var problems []string
	for _, setting := range []struct{ name, value string }{
		{"DB_HOST", db.Host},
		{"DB_PORT", db.Port},
		{"DB_USER", db.User},
		{"DB_PASSWORD", db.Password},
		{"DB_NAME", db.Name},
	} {
		if setting.value == "" {
			problems = append(problems, fmt.Sprintf("  - %s: must be set unless DB_DSN is", setting.name))
		}
	}
	return problems
}

// problems reports the settings whose value cannot work.
func (db DatabaseConfig) problems() []string {
	var problems []string

	// A non-positive connect timeout means "wait indefinitely", silently defeating the
	// fail-fast guard against an unreachable database.
	if db.ConnectTimeout < 1 {
		problems = append(problems, fmt.Sprintf("  - ConnectTimeout: DB_CONNECT_TIMEOUT must be at least 1 second, got %d", db.ConnectTimeout))
	}

	// Checked here so a typo names the variable, rather than surfacing later as a driver
	// parse error. Empty leaves the transport to pgx and PGSSLMODE. Skipped behind DB_DSN,
	// where the value is inert and refusing to start would fail a working deployment.
	if db.DSN == "" && db.SSLMode != "" && !slices.Contains(postgresSSLModes, db.SSLMode) {
		problems = append(problems, fmt.Sprintf("  - SSLMode: DB_SSL_MODE must be one of %v, got %q", postgresSSLModes, db.SSLMode))
	}

	return problems
}

// resolveDSN settles the connection string: the operator's own, or one assembled from the
// DB_* settings. Either way it carries a connect timeout.
func (db *DatabaseConfig) resolveDSN() {
	if db.DSN == "" {
		db.DSN = db.buildDSN()
	} else if db.SSLMode != "" {
		// Silence would leave the operator believing the hop is verified while the
		// connection follows whatever their DSN says.
		slog.Warn("DB_SSL_MODE has no effect when DB_DSN is set; put sslmode in the DSN itself.")
	}

	db.DSN = ensureConnectTimeout(db.DSN, db.ConnectTimeout)
}

// buildDSN assembles the keyword/value connection string from the DB_* settings. The
// sslmode term is emitted only when the operator set DB_SSL_MODE: pgx merges
// connection-string settings after environment settings, so an always-present term would
// silently outrank PGSSLMODE and PGSSLROOTCERT.
func (db DatabaseConfig) buildDSN() string {
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s",
		quoteDSNValue(db.Host),
		quoteDSNValue(db.Port),
		quoteDSNValue(db.User),
		quoteDSNValue(db.Password),
		quoteDSNValue(db.Name),
	)

	if db.SSLMode != "" {
		dsn += " sslmode=" + quoteDSNValue(db.SSLMode)
	}

	// Unquoted alone: gorm reads the timezone by regex over the raw DSN rather than
	// through pgx, so quotes would reach the server verbatim and be rejected.
	return dsn + " TimeZone=" + db.TimeZone
}

// postgresSSLModes are the modes libpq defines, and exactly the set pgx accepts. An unset
// value is valid too: it leaves pgx on its own default and lets PGSSLMODE apply.
var postgresSSLModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

// quoteDSNValue renders one keyword/value parameter. pgx ends an unquoted value at the
// first space, so a password carrying one would reach Postgres truncated; quoting every
// value keeps the rule in one place instead of guessing which settings need it.
func quoteDSNValue(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

// WebhookConfig describes the generic notification receiver. Only Enabled is public:
// the rest says how to reach a third party, and the URL is itself the credential.
type WebhookConfig struct {
	Enabled              bool   `env:"WEBHOOK_ENABLED" envDefault:"false" json:"enabled"`
	Url                  string `env:"WEBHOOK_URL" json:"-"`
	ContentType          string `env:"WEBHOOK_CONTENT_TYPE" envDefault:"application/json" json:"-"`
	Format               string `env:"WEBHOOK_FORMAT" json:"-"`
	AuthorizationHeader  string `env:"WEBHOOK_AUTHORIZATION_HEADER_NAME" envDefault:"Authorization" json:"-"`
	Token                string `env:"WEBHOOK_AUTHORIZATION_HEADER_VALUE" envDefault:"" json:"-"`
	AllowedResponseCodes []int  `env:"WEBHOOK_ALLOWED_RESPONSE_CODES" envDefault:"200" json:"-"`
}

// MattermostConfig follows WebhookConfig: only Enabled is public.
type MattermostConfig struct {
	Enabled       bool   `env:"MATTERMOST_ENABLED" envDefault:"false" json:"enabled"`
	Url           string `env:"MATTERMOST_URL" json:"-"`   // base URL of the Mattermost instance, without /api/v4
	Token         string `env:"MATTERMOST_TOKEN" json:"-"` // bot access token
	ChannelId     string `env:"MATTERMOST_CHANNEL_ID" json:"-"`
	Format        string `env:"MATTERMOST_FORMAT" json:"-"`                            // Go template rendering models.Task into the post markdown message
	MentionAuthor bool   `env:"MATTERMOST_MENTION_AUTHOR" envDefault:"false" json:"-"` // prepend @<Author> to every post
}

// ServerConfig is the server's runtime configuration. Its json tags double as the wire
// format of GET /api/v1/config, which cannot be authenticated — the frontend reads the
// OIDC issuer and client id from it before it can hold a token. A field marked
// `json:"-"` is excluded because it must not be public, not merely because the UI has
// no use for it. Consumers other than the UI read this payload too
// (github.com/shini4i/argo-watcher-mcp allowlists it field by field), so removing a
// key is a breaking change for them.
type ServerConfig struct {
	ArgoUrl             URL              `env:"ARGO_URL,required,notEmpty" json:"argo_cd_url" swaggertype:"primitive,string"`
	ArgoUrlAlias        string           `env:"ARGO_URL_ALIAS" json:"argo_cd_url_alias,omitempty"` // Used to generate App Url. Can be omitted if ArgoUrl is reachable from outside.
	ArgoToken           string           `env:"ARGO_TOKEN,required,notEmpty" json:"-"`
	ArgoApiTimeout      int64            `env:"ARGO_API_TIMEOUT" envDefault:"60" json:"argo_api_timeout"`
	AcceptSuspendedApp  bool             `env:"ACCEPT_SUSPENDED_APP" envDefault:"false" json:"accept_suspended_app"`
	DeploymentTimeout   uint             `env:"DEPLOYMENT_TIMEOUT" envDefault:"900" json:"deployment_timeout"`
	DegradedGracePeriod int64            `env:"DEGRADED_GRACE_PERIOD" envDefault:"120" json:"degraded_grace_period"`
	ArgoRefreshApp      bool             `env:"ARGO_REFRESH_APP" envDefault:"true" json:"argo_refresh_app"`
	RegistryProxyUrl    string           `env:"DOCKER_IMAGES_PROXY" json:"registry_proxy_url,omitempty"`
	StateType           string           `env:"STATE_TYPE,required" json:"state_type"`
	StaticFilePath      string           `env:"STATIC_FILES_PATH" envDefault:"static" json:"-"`
	SkipTlsVerify       bool             `env:"SKIP_TLS_VERIFY" envDefault:"false" json:"skip_tls_verify"`
	LogLevel            string           `env:"LOG_LEVEL" envDefault:"info" json:"log_level"`
	Host                string           `env:"HOST" envDefault:"0.0.0.0" json:"-"`
	Port                string           `env:"PORT" envDefault:"8080" json:"-"`
	MetricsPort         string           `env:"METRICS_PORT" envDefault:"9101" json:"-"` // Serves /metrics apart from the API, so an ingress in front of the API never exposes it.
	DeployToken         string           `env:"ARGO_WATCHER_DEPLOY_TOKEN" json:"-"`
	JWTSecret           string           `env:"JWT_SECRET" json:"-"`
	JWTIssuer           string           `env:"JWT_ISSUER" json:"-"`
	JWTAudience         string           `env:"JWT_AUDIENCE" json:"-"`
	Db                  DatabaseConfig   `json:"-"`
	OIDC                OIDCConfig       `json:"oidc,omitempty"`
	LockdownSchedule    string           `env:"LOCKDOWN_SCHEDULE" json:"lockdown_schedule,omitempty"`
	Webhook             WebhookConfig    `json:"webhook,omitempty"`
	Mattermost          MattermostConfig `json:"mattermost,omitempty"`
	DevEnvironment      bool             `env:"DEV_ENVIRONMENT" envDefault:"false" json:"devEnvironment"` // Whether a set of dev specific setting should be turned on, do not touch unless you know what you are doing
	ArgoApiRetries      uint             `env:"ARGO_API_RETRIES" envDefault:"3" json:"argo_api_retries"`  // Total attempts (including initial); passed to retry.Attempts()
	RepoCachePath       string           `env:"REPO_CACHE_PATH" envDefault:"/data" json:"-"`
	// TaskRetentionEnabled turns on the periodic removal of finished tasks older
	// than TaskRetentionDays, and TaskRetentionDays is that window in days. Both
	// only apply to the postgres state; in-memory tasks live no longer than the
	// process. Deleting deployment history is irreversible, so it is opt-in.
	TaskRetentionEnabled bool `env:"TASK_RETENTION_ENABLED" envDefault:"false" json:"-"`
	TaskRetentionDays    int  `env:"TASK_RETENTION_DAYS" envDefault:"365" json:"-"`

	// MaxAnonymousRollouts caps how many rollouts without a valid credential one replica
	// monitors at once; 0 means no cap.
	MaxAnonymousRollouts uint `env:"MAX_ANONYMOUS_ROLLOUTS" envDefault:"0" json:"-"`

	// MetricsAppIdleTTL is how long an application may go without recording any metric
	// before every series labelled with its name is deleted, so one-off applications such
	// as review environments stop being exported. 0 keeps every series for the life of
	// the process. MetricsAppExpiryInterval is how often that check runs.
	MetricsAppIdleTTL        time.Duration `env:"METRICS_APP_IDLE_TTL" envDefault:"24h" json:"-"`
	MetricsAppExpiryInterval time.Duration `env:"METRICS_APP_EXPIRY_INTERVAL" envDefault:"1h" json:"-"`
}

// removedKeycloakVars pairs each KEYCLOAK_* variable removed in 1.0.0 with the
// OIDC_* setting that replaces it.
var removedKeycloakVars = []struct{ legacy, replacement string }{
	{"KEYCLOAK_ENABLED", "OIDC_ENABLED"},
	{"KEYCLOAK_URL", "OIDC_ISSUER_URL (as <KEYCLOAK_URL>/realms/<KEYCLOAK_REALM>)"},
	{"KEYCLOAK_REALM", "OIDC_ISSUER_URL (as <KEYCLOAK_URL>/realms/<KEYCLOAK_REALM>)"},
	{"KEYCLOAK_CLIENT_ID", "OIDC_CLIENT_ID"},
	{"KEYCLOAK_TOKEN_VALIDATION_INTERVAL", "OIDC_TOKEN_VALIDATION_INTERVAL"},
	{"KEYCLOAK_PRIVILEGED_GROUPS", "OIDC_PRIVILEGED_GROUPS"},
}

// rejectRemovedKeycloakVars fails startup when any KEYCLOAK_* variable is still set,
// naming each one and its OIDC_* replacement. Ignoring them would be fail-open: a
// deployment carrying only KEYCLOAK_ENABLED=true would boot with authentication off,
// serving every read to anyone, with nothing in the log naming the cause.
func rejectRemovedKeycloakVars() error {
	var problems []string
	for _, v := range removedKeycloakVars {
		if _, ok := os.LookupEnv(v.legacy); ok {
			problems = append(problems, fmt.Sprintf("  - %s: removed in 1.0.0, use %s", v.legacy, v.replacement))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	return errors.New("invalid argo-watcher server configuration:\nremoved variables:\n" +
		strings.Join(problems, "\n"))
}

// NewServerConfig parses the server configuration from environment variables.
// It validates that StateType is one of the allowed values. When parsing or
// validation fails the returned error names every offending field with a
// short description of the problem, so operators can fix the deployment in
// one pass.
func NewServerConfig() (*ServerConfig, error) {
	config, err := envConfig.ParseAs[ServerConfig]()
	if err != nil {
		return nil, helpers.PrettifyEnvError(err, "invalid argo-watcher server configuration:")
	}

	// Trim whitespace from tokens to prevent issues with trailing newlines from env vars
	config.ArgoToken = strings.TrimSpace(config.ArgoToken)
	config.DeployToken = strings.TrimSpace(config.DeployToken)
	config.JWTSecret = strings.TrimSpace(config.JWTSecret)
	config.JWTIssuer = strings.TrimSpace(config.JWTIssuer)
	config.JWTAudience = strings.TrimSpace(config.JWTAudience)
	config.Webhook.Token = strings.TrimSpace(config.Webhook.Token)
	config.Mattermost.Token = strings.TrimSpace(config.Mattermost.Token)
	// Group membership is matched exactly against the provider's claim, so a spaced
	// list entry would silently deny every privileged action to that group. The client
	// id is matched the same way, against the claim naming the token's client.
	config.OIDC.PrivilegedGroups = helpers.TrimEntries(config.OIDC.PrivilegedGroups)
	config.OIDC.IssuerURL = strings.TrimSpace(config.OIDC.IssuerURL)
	config.OIDC.ClientId = strings.TrimSpace(config.OIDC.ClientId)

	if err := rejectRemovedKeycloakVars(); err != nil {
		return nil, err
	}

	if err := validateServerConfig(&config); err != nil {
		return nil, err
	}

	// Without a secret no JWT strategy is registered, so the claim bindings guard
	// nothing. Inert rather than contradictory, hence a warning.
	if config.JWTSecret == "" && (config.JWTIssuer != "" || config.JWTAudience != "") {
		slog.Warn("JWT_ISSUER and JWT_AUDIENCE have no effect without JWT_SECRET; JWT authentication is disabled.")
	}

	// Retention prunes rows from the tasks table, which the in-memory state does
	// not have. Warning beats failing: the setting is inert, not contradictory.
	if config.TaskRetentionEnabled && config.StateType != "postgres" {
		slog.Warn("TASK_RETENTION_ENABLED has no effect with STATE_TYPE=in-memory; task history is only persisted by the postgres state.")
	}

	if config.StateType == "postgres" {
		config.Db.resolveDSN()
	}

	return &config, nil
}

// ensureConnectTimeout appends a connect_timeout parameter (in seconds) to a PostgreSQL
// DSN, in either the URI or keyword/value form, when it does not already specify one.
func ensureConnectTimeout(dsn string, timeout int) string {
	if strings.Contains(dsn, "connect_timeout=") {
		return dsn
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		separator := "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
		return fmt.Sprintf("%s%sconnect_timeout=%d", dsn, separator, timeout)
	}
	return fmt.Sprintf("%s connect_timeout=%d", dsn, timeout)
}

// taskRetentionProblems reports what makes the retention window unusable, or
// nothing when retention is off — with the toggle disabled the window is inert.
//
// A non-positive window puts the cutoff at or after now, so the first sweep
// would delete the entire deployment history. Beyond a century the cutoff falls
// outside the range Postgres can represent and every sweep fails, which would
// surface as an hourly error rather than as a bad setting.
func taskRetentionProblems(config *ServerConfig) []string {
	if !config.TaskRetentionEnabled {
		return nil
	}
	if config.TaskRetentionDays < 1 || config.TaskRetentionDays > maxTaskRetentionDays {
		return []string{fmt.Sprintf("  - TaskRetentionDays: must be between 1 and %d days, got %d", maxTaskRetentionDays, config.TaskRetentionDays)}
	}
	return nil
}

// metricsAppExpiryProblems reports expiry settings that cannot work.
func metricsAppExpiryProblems(config *ServerConfig) []string {
	if config.MetricsAppIdleTTL < 0 {
		return []string{fmt.Sprintf("  - MetricsAppIdleTTL: must be 0 (disabled) or positive, got %s", config.MetricsAppIdleTTL)}
	}
	if config.MetricsAppIdleTTL == 0 {
		return nil
	}
	if config.MetricsAppExpiryInterval <= 0 {
		return []string{fmt.Sprintf("  - MetricsAppExpiryInterval: must be positive while METRICS_APP_IDLE_TTL is set, got %s", config.MetricsAppExpiryInterval)}
	}
	return nil
}

// argoApiProblems reports the settings that decide whether the Argo CD client can
// reach the API at all. Each is wrong in a way that surfaces far from its cause:
// a call that never times out, or one that fails on the protocol scheme.
func argoApiProblems(config *ServerConfig) []string {
	var problems []string

	if config.ArgoApiRetries < 1 || config.ArgoApiRetries > 10 {
		problems = append(problems, fmt.Sprintf("  - ArgoApiRetries: must be between 1 and 10, got %d", config.ArgoApiRetries))
	}

	// url.Parse reads a bare host as a relative path, so without this the server
	// starts and every call fails on "unsupported protocol scheme" — with the token
	// silently dropped too, since a cookie jar keys its cookies by scheme. Only the
	// parsed parts are echoed: String() would render basic-auth userinfo.
	if scheme := config.ArgoUrl.Scheme; (scheme != "http" && scheme != "https") || config.ArgoUrl.Host == "" {
		problems = append(problems, fmt.Sprintf("  - ArgoUrl: must be an absolute http(s) URL with a host, got scheme %q and host %q",
			config.ArgoUrl.Scheme, config.ArgoUrl.Host))
	}

	// The lower bound is load-bearing: http.Client reads a non-positive timeout as
	// "no timeout". The upper one is a policy ceiling that also keeps the value far
	// from the nanosecond overflow, which lands in the same place (maxArgoApiTimeout).
	if config.ArgoApiTimeout < 1 || config.ArgoApiTimeout > maxArgoApiTimeout {
		problems = append(problems, fmt.Sprintf("  - ArgoApiTimeout: must be between 1 and %d seconds, got %d", maxArgoApiTimeout, config.ArgoApiTimeout))
	}

	if config.DegradedGracePeriod < 0 || config.DegradedGracePeriod > maxDegradedGracePeriod {
		problems = append(problems, fmt.Sprintf("  - DegradedGracePeriod: must be between 0 and %d seconds, got %d", maxDegradedGracePeriod, config.DegradedGracePeriod))
	}

	return problems
}

// oidcProblems reports the OIDC settings that contradict each other. A switch
// honoured on its own would leave a read endpoint open while the configuration
// reads as though it were closed.
func oidcProblems(config *ServerConfig) []string {
	var problems []string

	// With OIDC enabled the issuer and client id are mandatory; discovery and the
	// login redirect cannot proceed without them.
	if config.OIDC.Enabled {
		if strings.TrimSpace(config.OIDC.IssuerURL) == "" {
			problems = append(problems, "  - OIDC.IssuerURL: must be set when OIDC auth is enabled (OIDC_ISSUER_URL)")
		}
		if strings.TrimSpace(config.OIDC.ClientId) == "" {
			problems = append(problems, "  - OIDC.ClientId: must be set when OIDC auth is enabled (OIDC_CLIENT_ID)")
		}
	}

	if config.OIDC.RequireTaskReadAuth && !config.OIDC.Enabled {
		problems = append(problems, "  - OIDC.RequireTaskReadAuth: OIDC_REQUIRE_TASK_READ_AUTH requires OIDC_ENABLED=true; with OIDC disabled no read endpoint is protected")
	}

	return problems
}

// validateServerConfig checks the rules env parsing cannot express: enum values, ranges,
// and the DB_* settings a postgres state needs without DB_DSN. It reports every violation
// in one grouped message, as helpers.PrettifyEnvError does, so an operator fixes all at once.
// Other required settings are enforced by the env `,required,notEmpty` tags.
func validateServerConfig(config *ServerConfig) error {
	var problems []string
	if config.StateType != "postgres" && config.StateType != "in-memory" {
		problems = append(problems, fmt.Sprintf("  - StateType: must be one of [postgres in-memory], got %q", config.StateType))
	}
	if config.StateType == "postgres" {
		problems = append(problems, config.Db.validate()...)
	}
	problems = append(problems, argoApiProblems(config)...)
	problems = append(problems, oidcProblems(config)...)
	problems = append(problems, taskRetentionProblems(config)...)
	problems = append(problems, metricsAppExpiryProblems(config)...)

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return errors.New("invalid argo-watcher server configuration:\ninvalid values:\n" +
		strings.Join(problems, "\n"))
}

// GetRetryAttempts returns the number of 15-second poll attempts that fit in
// DeploymentTimeout, plus one for the initial attempt.
func (config *ServerConfig) GetRetryAttempts() uint {
	return config.DeploymentTimeout/15 + 1
}
