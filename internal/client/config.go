package client

import (
	"errors"
	"time"

	envConfig "github.com/caarlos0/env/v11"

	"github.com/shini4i/argo-watcher/internal/helpers"
)

type Config struct {
	Url          string        `env:"ARGO_WATCHER_URL,required,notEmpty"`
	Images       []string      `env:"IMAGES,required,notEmpty"`
	Tag          string        `env:"IMAGE_TAG,required,notEmpty"`
	App          string        `env:"ARGO_APP,required,notEmpty"`
	Author       string        `env:"COMMIT_AUTHOR,required,notEmpty"`
	Project      string        `env:"PROJECT_NAME,required,notEmpty"`
	Token        string        `env:"ARGO_WATCHER_DEPLOY_TOKEN"`
	JsonWebToken string        `env:"BEARER_TOKEN"`
	Timeout      time.Duration `env:"TIMEOUT" envDefault:"60s"`
	TaskTimeout  int           `env:"TASK_TIMEOUT"`
	// Refresh optionally overrides the server's instance-wide refresh setting for this deployment.
	// Left unset it stays nil and the field is omitted from the request, so the server keeps its
	// default; set TASK_REFRESH=true/false to force a refresh on or off for this task (issue #334).
	Refresh                *bool         `env:"TASK_REFRESH"`
	RetryInterval          time.Duration `env:"RETRY_INTERVAL" envDefault:"15s"`
	ExpectedDeploymentTime time.Duration `env:"EXPECTED_DEPLOY_TIME" envDefault:"15m"`
	Debug                  bool          `env:"DEBUG"`
}

// NewClientConfig parses environment variables into a Config. A parse failure groups
// missing required variables and invalid values under separate headers.
func NewClientConfig() (*Config, error) {
	config, err := envConfig.ParseAs[Config]()
	if err != nil {
		return nil, helpers.PrettifyEnvError(err, "invalid argo-watcher client configuration:")
	}

	config.Images = helpers.TrimEntries(config.Images)
	if len(config.Images) == 0 {
		return nil, errors.New("invalid argo-watcher client configuration:\ninvalid values:\n  - IMAGES: must name at least one image")
	}

	return &config, nil
}
