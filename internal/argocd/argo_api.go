package argocd

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"

	retry "github.com/avast/retry-go/v5"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/models"
)

type ArgoApiInterface interface {
	Init(serverConfig *config.ServerConfig) error
	GetUserInfo() (*models.Userinfo, error)
	GetApplication(ctx context.Context, app string, refresh bool) (*models.Application, error)
	GetResourceTree(ctx context.Context, app string) (*models.ApplicationTree, error)
	GetManifests(ctx context.Context, app string) (*models.ApplicationManifests, error)
}

type ArgoApi struct {
	baseUrl    url.URL
	client     *http.Client
	maxRetries uint
	// requestFn allows injecting a custom HTTP request constructor for testing.
	requestFn func(method, url string, body io.Reader) (*http.Request, error)
	// cookieJarFn allows injecting a custom cookie jar factory for testing.
	cookieJarFn func(o *cookiejar.Options) (*cookiejar.Jar, error)
}

// NewArgoApi constructs an ArgoApi with default HTTP helpers.
func NewArgoApi() *ArgoApi {
	return &ArgoApi{
		requestFn:   http.NewRequest,
		cookieJarFn: cookiejar.New,
	}
}

// Init configures the HTTP client from serverConfig: it stores ARGO_TOKEN as the
// argocd.token cookie (Secure for an https ARGO_URL), refuses https-to-http redirects, and
// applies the timeout, retry count and TLS verification setting. It returns an error only
// if the cookie jar cannot be created.
func (api *ArgoApi) Init(serverConfig *config.ServerConfig) error {
	slog.Debug("Initializing argo-watcher client...")
	api.baseUrl = serverConfig.ArgoUrl.URL

	jar, err := api.cookieJarFn(nil)
	if err != nil {
		return err
	}
	// Secure keeps the jar from offering ARGO_TOKEN to any http URL on this host, so a
	// redirect cannot carry it in cleartext; it is set only for an https ARGO_URL, since an
	// http one could never send it at all.
	cookie := &http.Cookie{ // #nosec G124 -- HttpOnly and SameSite govern browser storage; this jar is server-side.
		Name:   "argocd.token",
		Value:  serverConfig.ArgoToken,
		Secure: api.baseUrl.Scheme == "https",
	}
	jar.SetCookies(&api.baseUrl, []*http.Cookie{cookie})
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: serverConfig.SkipTlsVerify}, // #nosec G402
	}
	api.client = &http.Client{
		Transport:     transport,
		Jar:           jar,
		Timeout:       time.Duration(serverConfig.ArgoApiTimeout) * time.Second,
		CheckRedirect: refuseArgoSchemeDowngrade,
	}

	slog.Debug("Timeout for ArgoCD API calls set", "timeout", api.client.Timeout)

	api.maxRetries = serverConfig.ArgoApiRetries
	slog.Debug("Max API retries set", "max_retries", api.maxRetries)

	return nil
}

// doGet executes a GET against reqURL and returns the response body and status code.
// Only the HTTP round-trip is retried; request creation and body reading errors are
// not. HTTP error responses (4xx, 5xx) are valid API responses and are returned as-is
// without retry.
//
// The supplied context bounds both the in-flight round-trip and the retry/backoff loop:
// once it is cancelled or its deadline is exceeded, any pending request is aborted and
// no further attempts are made, so a slow ArgoCD cannot stretch a single call past the
// caller's deadline.
func (api *ArgoApi) doGet(ctx context.Context, reqURL string) ([]byte, int, error) {
	req, err := api.requestFn("GET", reqURL, nil)
	if err != nil {
		return nil, 0, err
	}

	req.Header.Set("Accept", "application/json")

	// Cloned per attempt rather than reused: the client's jar appends the session
	// cookie to the request it is handed, so a reused one accumulates a copy of the
	// token per attempt until a proxy rejects the header. Replaying a clone is safe
	// only because this GET has no body — Clone shallow-copies Body.
	var resp *http.Response
	err = retry.New(
		retry.Context(ctx),
		retry.Attempts(api.maxRetries),
		retry.Delay(time.Second),
		retry.MaxDelay(30*time.Second),
		retry.DelayType(retry.BackOffDelay),
		retry.LastErrorOnly(true),
		retry.OnRetry(func(n uint, err error) {
			slog.Debug("retrying ArgoCD API request", "error", err, "retry", n+1, "url", reqURL)
		}),
	).Do(
		func() error {
			var doErr error
			resp, doErr = api.client.Do(req.Clone(ctx))
			if errors.Is(doErr, helpers.ErrInsecureRedirect) {
				return retry.Unrecoverable(doErr)
			}
			return doErr
		},
	)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			slog.Error("failed to close response body", "error", closeErr)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, err
	}

	return body, resp.StatusCode, nil
}

// ArgoAPIError is a non-2xx HTTP response from the ArgoCD API. It carries the
// status code so callers can tell a 5xx outage from a 4xx application error.
// Error returns ArgoCD's message so IsAppNotFoundError keeps working.
type ArgoAPIError struct {
	StatusCode int
	Message    string
}

func (e *ArgoAPIError) Error() string {
	return e.Message
}

func parseArgoErrorResponse(statusCode int, body []byte) error {
	var argoErrorResponse models.ArgoApiErrorResponse
	if err := json.Unmarshal(body, &argoErrorResponse); err != nil {
		return &ArgoAPIError{StatusCode: statusCode, Message: fmt.Sprintf("could not parse json error response: %s", body)}
	}

	if argoErrorResponse.Message != "" {
		return &ArgoAPIError{StatusCode: statusCode, Message: argoErrorResponse.Message}
	}

	if argoErrorResponse.Error != "" {
		return &ArgoAPIError{StatusCode: statusCode, Message: argoErrorResponse.Error}
	}

	return &ArgoAPIError{StatusCode: statusCode, Message: fmt.Sprintf("failed parsing argocd API response: %s", string(body))}
}

func (api *ArgoApi) GetUserInfo() (*models.Userinfo, error) {
	apiUrl := fmt.Sprintf("%s/api/v1/session/userinfo", api.baseUrl.String())

	body, statusCode, err := api.doGet(context.Background(), apiUrl)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, parseArgoErrorResponse(statusCode, body)
	}

	var userInfo models.Userinfo
	if err = json.Unmarshal(body, &userInfo); err != nil {
		return nil, err
	}

	return &userInfo, nil
}

// GetApplication fetches the named ArgoCD application. When refresh is true the request asks
// ArgoCD to reconcile the app first (?refresh=normal). The context bounds the request and its
// retry loop so a caller polling under a deadline is never blocked past that deadline. A reply
// whose metadata.name is not app is returned as an ArgoAPIError carrying Argo CD's not-found text.
func (api *ArgoApi) GetApplication(ctx context.Context, app string, refresh bool) (*models.Application, error) {
	apiUrl := fmt.Sprintf("%s/api/v1/applications/%s", api.baseUrl.String(), url.PathEscape(app))

	if refresh {
		apiUrl += "?refresh=normal"
	}

	body, statusCode, err := api.doGet(ctx, apiUrl)
	if err != nil {
		slog.Error("failed to execute request", "error", err)
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, parseArgoErrorResponse(statusCode, body)
	}

	var argoApp models.Application
	if err = json.Unmarshal(body, &argoApp); err != nil {
		return nil, fmt.Errorf("could not parse json response: %w", err)
	}

	// An answer about any other application is treated as Argo CD's not-found reply, so
	// one application's state never stands in for another's.
	if argoApp.Metadata.Name != app {
		return nil, &ArgoAPIError{
			StatusCode: http.StatusNotFound,
			Message:    models.AppNotFoundMessage(app),
		}
	}

	return &argoApp, nil
}

// GetResourceTree fetches the live resource tree of the named ArgoCD application. It is the only
// source that exposes descendant resources — notably the Pods, whose health carries the actual
// failure cause (ImagePullBackOff, CrashLoopBackOff) absent from the application's top-level
// Status.Resources. The context bounds the request so a caller under a deadline is never blocked
// past it. It is called only on the failure path to enrich the reported reason.
func (api *ArgoApi) GetResourceTree(ctx context.Context, app string) (*models.ApplicationTree, error) {
	apiUrl := fmt.Sprintf("%s/api/v1/applications/%s/resource-tree", api.baseUrl.String(), url.PathEscape(app))

	// No logging here: this call is best-effort (the caller swallows the error to enrich a
	// failure reason), so a transport hiccup must not surface as an ERROR-level line. The caller
	// logs at Debug. The unmarshal error is wrapped with %w so the underlying cause is preserved.
	body, statusCode, err := api.doGet(ctx, apiUrl)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, parseArgoErrorResponse(statusCode, body)
	}

	var tree models.ApplicationTree
	if err = json.Unmarshal(body, &tree); err != nil {
		return nil, fmt.Errorf("could not parse resource-tree response: %w", err)
	}

	return &tree, nil
}

// GetManifests fetches every manifest the named application renders, sync hooks included,
// which is what tells whether an image belongs to the application at all. ArgoCD answers it
// from the repo server's per-revision manifest cache. Like GetResourceTree it does not log:
// the caller treats any failure as "cannot conclude".
func (api *ArgoApi) GetManifests(ctx context.Context, app string) (*models.ApplicationManifests, error) {
	apiUrl := fmt.Sprintf("%s/api/v1/applications/%s/manifests", api.baseUrl.String(), url.PathEscape(app))

	body, statusCode, err := api.doGet(ctx, apiUrl)
	if err != nil {
		return nil, err
	}

	if statusCode != http.StatusOK {
		return nil, parseArgoErrorResponse(statusCode, body)
	}

	var manifests models.ApplicationManifests
	if err = json.Unmarshal(body, &manifests); err != nil {
		return nil, fmt.Errorf("could not parse manifests response: %w", err)
	}

	return &manifests, nil
}

// refuseArgoSchemeDowngrade is the ArgoCD client's CheckRedirect: a misconfigured proxy that
// redirects to http surfaces as an error naming the redirect instead of moving the token
// and API traffic to cleartext.
func refuseArgoSchemeDowngrade(request *http.Request, via []*http.Request) error {
	return helpers.RefuseSchemeDowngrade(request, via, "ARGO_URL")
}
