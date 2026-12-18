package argocd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/models"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type stubBody struct {
	data     []byte
	readErr  error
	closeErr error
	offset   int
}

func (b *stubBody) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}

	if b.offset >= len(b.data) {
		return 0, io.EOF
	}

	n := copy(p, b.data[b.offset:])
	b.offset += n

	if b.offset >= len(b.data) {
		return n, io.EOF
	}

	return n, nil
}

func (b *stubBody) Close() error {
	return b.closeErr
}

func TestArgoApiInit(t *testing.T) {
	argoURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	cfg := &config.ServerConfig{
		ArgoUrl:        config.URL{URL: *argoURL},
		ArgoToken:      "super-secret",
		ArgoApiTimeout: 42,
		SkipTlsVerify:  true,
		ArgoRefreshApp: true,
		ArgoApiRetries: 5,
	}

	api := NewArgoApi()
	require.NoError(t, api.Init(cfg))

	assert.Equal(t, cfg.ArgoUrl.URL, api.baseUrl)
	require.NotNil(t, api.client)
	assert.Equal(t, time.Duration(cfg.ArgoApiTimeout)*time.Second, api.client.Timeout)
	require.NotNil(t, api.client.Jar)
	cookies := api.client.Jar.Cookies(argoURL)
	require.Len(t, cookies, 1)
	assert.Equal(t, "argocd.token", cookies[0].Name)
	assert.Equal(t, cfg.ArgoToken, cookies[0].Value)

	transport, ok := api.client.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotNil(t, transport.TLSClientConfig)
	assert.True(t, transport.TLSClientConfig.InsecureSkipVerify)
	assert.Equal(t, uint(5), api.maxRetries)

	t.Run("returnsErrorWhenCookieJarFails", func(t *testing.T) {
		called := false
		api := NewArgoApi()
		api.cookieJarFn = func(o *cookiejar.Options) (*cookiejar.Jar, error) {
			called = true
			return nil, errors.New("jar error")
		}

		err := api.Init(cfg)
		assert.EqualError(t, err, "jar error")
		assert.True(t, called)
	})
}

func TestArgoApiGetUserInfoSuccess(t *testing.T) {
	expected := models.Userinfo{Username: "tester", LoggedIn: true}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/session/userinfo", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(expected))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1
	userInfo, err := api.GetUserInfo()
	require.NoError(t, err)
	assert.Equal(t, &expected, userInfo)
}

func TestArgoApiGetUserInfoErrors(t *testing.T) {
	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	successJSON := []byte(`{"loggedIn":true,"username":"ok"}`)
	errorJSON := []byte(`{"message":"permission denied"}`)

	testCases := []struct {
		name     string
		api      *ArgoApi
		setup    func(t *testing.T, api *ArgoApi)
		wantErr  bool
		wantMsg  string
		wantUser *models.Userinfo
	}{
		{
			name: "requestCreationError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{}
				return a
			}(),
			setup: func(t *testing.T, api *ArgoApi) {
				api.requestFn = func(string, string, io.Reader) (*http.Request, error) {
					return nil, errors.New("build request error")
				}
				t.Cleanup(func() {
					api.requestFn = nil
				})
			},
			wantErr: true,
		},
		{
			name: "clientDoError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return nil, errors.New("network error")
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "readBodyError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: successJSON, readErr: errors.New("read failure")},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "unmarshalError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: []byte(`{invalid-json}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "non200WithErrorMessage",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusForbidden,
							Body:       &stubBody{data: errorJSON},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
			wantMsg: "permission denied",
		},
		{
			name: "non200WithErrorFieldOnly",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusUnauthorized,
							Body:       &stubBody{data: []byte(`{"error":"token expired","code":16,"message":""}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
			wantMsg: "token expired",
		},
		{
			name: "non200WithoutErrorMessage",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusInternalServerError,
							Body:       &stubBody{data: []byte(`{"message":""}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
			wantMsg: `failed parsing argocd API response: {"message":""}`,
		},
		{
			name: "non200WithInvalidJSON",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusBadGateway,
							Body:       &stubBody{data: []byte(`not json`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
			wantMsg: "could not parse json error response: not json",
		},
		{
			name: "closeErrorLoggedButIgnored",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: successJSON, closeErr: errors.New("close failure")},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr:  false,
			wantUser: &models.Userinfo{LoggedIn: true, Username: "ok"},
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			tc.api.maxRetries = 1
			if tc.setup != nil {
				tc.setup(t, tc.api)
			}
			userInfo, err := tc.api.GetUserInfo()
			if tc.wantErr {
				assert.Error(t, err)
				assert.Nil(t, userInfo)
				if tc.wantMsg != "" {
					assert.EqualError(t, err, tc.wantMsg)
				}
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tc.wantUser, userInfo)
			}
		})
	}
}

func TestArgoApiGetApplicationSuccess(t *testing.T) {
	app := models.Application{}
	app.Metadata.Name = "demo"
	app.Status.Health.Status = "Healthy"
	app.Status.Sync.Status = "Synced"
	app.Status.Summary.Images = []string{"example.com/image:v1.0.0"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/applications/demo", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		assert.Empty(t, r.URL.Query().Get("refresh"))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(app))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1
	result, err := api.GetApplication(context.Background(), "demo", false)
	require.NoError(t, err)
	assert.Equal(t, app.Status.Health.Status, result.Status.Health.Status)
	assert.Equal(t, app.Status.Sync.Status, result.Status.Sync.Status)
	assert.Equal(t, app.Status.Summary.Images, result.Status.Summary.Images)
}

// namedApp returns an application as Argo CD serves it, with metadata.name set.
func namedApp(name string) models.Application {
	app := models.Application{}
	app.Metadata.Name = name
	return app
}

// TestArgoApiGetApplicationRejectsAnotherApplication pins that an answer about another
// application, or one with no name, is reported as Argo CD's own not-found error.
func TestArgoApiGetApplicationRejectsAnotherApplication(t *testing.T) {
	for _, served := range []string{"victim", ""} {
		t.Run(fmt.Sprintf("served %q", served), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(namedApp(served)))
			}))
			defer server.Close()

			parsedURL, err := url.Parse(server.URL)
			require.NoError(t, err)

			api := NewArgoApi()
			api.baseUrl = *parsedURL
			api.client = server.Client()
			api.maxRetries = 1

			app, err := api.GetApplication(context.Background(), "demo", false)

			require.Error(t, err)
			assert.Nil(t, app)
			var apiErr *ArgoAPIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
			task := models.Task{App: "demo"}
			assert.True(t, task.IsAppNotFoundError(err))
		})
	}
}

// TestArgoApiGetApplicationKeepsTheBodyOutOfParseErrors pins that an unparsable 200 is not
// quoted into the error, which becomes a status reason the open task lookup serves.
func TestArgoApiGetApplicationKeepsTheBodyOutOfParseErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("pod log line: secret-value"))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	_, err = api.GetApplication(context.Background(), "demo", false)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not parse json response")
	assert.NotContains(t, err.Error(), "secret-value")
}

// TestArgoApiGetResourceTreeSuccess covers the resource-tree endpoint — the only place
// pod-level failure causes are exposed.
func TestArgoApiGetResourceTreeSuccess(t *testing.T) {
	tree := models.ApplicationTree{Nodes: []models.ApplicationTreeNode{
		{Kind: "Pod", Name: "demo-xyz", Namespace: "demo"},
	}}
	tree.Nodes[0].Health.Status = "Degraded"
	tree.Nodes[0].Health.Message = `Back-off pulling image "demo:v2": ErrImagePull`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/applications/demo/resource-tree", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(tree))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	result, err := api.GetResourceTree(context.Background(), "demo")
	require.NoError(t, err)
	require.Len(t, result.Nodes, 1)
	assert.Equal(t, "Degraded", result.Nodes[0].Health.Status)
	assert.Equal(t, `Back-off pulling image "demo:v2": ErrImagePull`, result.Nodes[0].Health.Message)
}

// TestArgoApiGetManifestsSuccess pins the wire contract literally instead of round-tripping
// through ApplicationManifests: a renamed json tag would encode and decode symmetrically here
// while production decoded an empty list, silently disabling the desired-image check. The
// namespace and revision fields are ArgoCD's own and must be ignored.
func TestArgoApiGetManifestsSuccess(t *testing.T) {
	body := `{"manifests":["{\"kind\":\"Deployment\",\"spec\":{\"template\":{\"spec\":{\"containers\":[{\"image\":\"demo:v1\"}]}}}}"],"namespace":"demo-ns","revision":"abc123"}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/applications/demo/manifests", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	result, err := api.GetManifests(context.Background(), "demo")
	require.NoError(t, err)

	names, err := desiredImageNames(result)
	require.NoError(t, err)
	assert.Equal(t, []string{"demo"}, names)
}

func TestArgoApiGetManifestsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	_, err = api.GetManifests(context.Background(), "demo")
	require.Error(t, err)
}

func TestArgoApiGetManifestsUnmarshalError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("not json"))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	_, err = api.GetManifests(context.Background(), "demo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not parse manifests response")
}

// TestArgoApiGetManifestsTransportError pins the error validateDesiredImages relies on to
// treat an unreachable repo server as "cannot conclude" and keep polling.
func TestArgoApiGetManifestsTransportError(t *testing.T) {
	// A closed server's port is bound for the length of the test and answers nothing, so the
	// connection is refused without depending on what else the machine happens to be listening on.
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	serverURL := server.URL
	server.Close()

	parsedURL, err := url.Parse(serverURL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = &http.Client{}
	api.maxRetries = 1

	_, err = api.GetManifests(context.Background(), "demo")
	require.Error(t, err)
}

func TestArgoApiGetResourceTreeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		require.NoError(t, json.NewEncoder(w).Encode(models.ArgoApiErrorResponse{Message: "boom"}))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	_, err = api.GetResourceTree(context.Background(), "demo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
}

func TestArgoApiGetResourceTreeUnmarshalError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("not json"))
	}))
	defer server.Close()

	parsedURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = server.Client()
	api.maxRetries = 1

	_, err = api.GetResourceTree(context.Background(), "demo")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not parse resource-tree response")
}

// TestArgoApiGetResourceTreeTransportError pins the error the best-effort caller relies
// on to fall back to a nil tree.
func TestArgoApiGetResourceTreeTransportError(t *testing.T) {
	// A closed server's port is bound for the length of the test and answers nothing, so the
	// connection is refused without depending on what else the machine happens to be listening on.
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	serverURL := server.URL
	server.Close()

	parsedURL, err := url.Parse(serverURL)
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *parsedURL
	api.client = &http.Client{}
	api.maxRetries = 1

	_, err = api.GetResourceTree(context.Background(), "demo")
	require.Error(t, err)
}

// TestArgoApiGetApplicationEscapesAppName covers URL-escaping of app names, which guards
// against path traversal and injection.
func TestArgoApiGetApplicationEscapesAppName(t *testing.T) {
	testCases := []struct {
		appName     string
		expectedURL string
	}{
		{"my/app", "/api/v1/applications/my%2Fapp"},
		{"app with spaces", "/api/v1/applications/app%20with%20spaces"},
		{"../traversal", "/api/v1/applications/..%2Ftraversal"},
		{"app?param=value", "/api/v1/applications/app%3Fparam=value"},
	}

	for _, tc := range testCases {
		t.Run(tc.appName, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Use EscapedPath to verify percent-encoding is preserved
				assert.Equal(t, tc.expectedURL, r.URL.EscapedPath())
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(namedApp(tc.appName)))
			}))
			defer server.Close()

			parsedURL, err := url.Parse(server.URL)
			require.NoError(t, err)

			api := NewArgoApi()
			api.baseUrl = *parsedURL
			api.client = server.Client()
			api.maxRetries = 1
			_, err = api.GetApplication(context.Background(), tc.appName, false)
			assert.NoError(t, err)
		})
	}
}

// TestArgoApiGetManifestsEscapesAppName repeats the escaping table for the manifests endpoint,
// which builds its path the same way: app names arrive from the open POST /tasks payload, so
// dropping the escape here would be a one-character path-traversal regression.
func TestArgoApiGetManifestsEscapesAppName(t *testing.T) {
	testCases := []struct {
		appName     string
		expectedURL string
	}{
		{"my/app", "/api/v1/applications/my%2Fapp/manifests"},
		{"app with spaces", "/api/v1/applications/app%20with%20spaces/manifests"},
		{"../traversal", "/api/v1/applications/..%2Ftraversal/manifests"},
		{"app?param=value", "/api/v1/applications/app%3Fparam=value/manifests"},
	}

	for _, tc := range testCases {
		t.Run(tc.appName, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, tc.expectedURL, r.URL.EscapedPath())
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"manifests":[]}`))
			}))
			defer server.Close()

			parsedURL, err := url.Parse(server.URL)
			require.NoError(t, err)

			api := NewArgoApi()
			api.baseUrl = *parsedURL
			api.client = server.Client()
			api.maxRetries = 1
			_, err = api.GetManifests(context.Background(), tc.appName)
			assert.NoError(t, err)
		})
	}
}

func TestArgoApiGetApplicationAddsRefreshQuery(t *testing.T) {
	tests := []struct {
		name      string
		refresh   bool
		wantQuery string
	}{
		{name: "refresh requested", refresh: true, wantQuery: "refresh=normal"},
		{name: "refresh not requested", refresh: false, wantQuery: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, tc.wantQuery, r.URL.RawQuery)
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(namedApp("demo")))
			}))
			defer server.Close()

			parsedURL, err := url.Parse(server.URL)
			require.NoError(t, err)

			api := NewArgoApi()
			api.baseUrl = *parsedURL
			api.client = server.Client()
			api.maxRetries = 1
			_, err = api.GetApplication(context.Background(), "demo", tc.refresh)
			assert.NoError(t, err)
		})
	}
}

func TestArgoApiGetApplicationErrors(t *testing.T) {
	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	validErrorResponse, err := json.Marshal(models.ArgoApiErrorResponse{Message: "boom"})
	require.NoError(t, err)
	errorWithoutMessage, err := json.Marshal(models.ArgoApiErrorResponse{Message: ""})
	require.NoError(t, err)

	testCases := []struct {
		name           string
		api            *ArgoApi
		setup          func(t *testing.T, api *ArgoApi)
		wantErr        bool
		wantMsg        string
		wantStatusCode int
	}{
		{
			name: "requestCreationError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{}
				return a
			}(),
			setup: func(t *testing.T, api *ArgoApi) {
				api.requestFn = func(string, string, io.Reader) (*http.Request, error) {
					return nil, errors.New("build request error")
				}
				t.Cleanup(func() {
					api.requestFn = nil
				})
			},
			wantErr: true,
		},
		{
			name: "clientDoError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return nil, errors.New("connection refused")
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "readBodyError",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: []byte(`{}`), readErr: errors.New("read failure")},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "jsonUnmarshalErrorOnSuccess",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: []byte(`{invalid}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "non200WithValidMessage",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Body:       &stubBody{data: validErrorResponse},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr:        true,
			wantMsg:        "boom",
			wantStatusCode: http.StatusBadRequest,
		},
		{
			name: "non200ServiceUnavailable",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusServiceUnavailable,
							Body:       &stubBody{data: []byte(`upstream unavailable`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr:        true,
			wantStatusCode: http.StatusServiceUnavailable,
		},
		{
			name: "non200WithInvalidJSON",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Body:       &stubBody{data: []byte(`{invalid}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "non200WithErrorFieldOnly",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusForbidden,
							Body:       &stubBody{data: []byte(`{"error":"permission denied","code":7,"message":""}`)},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr:        true,
			wantMsg:        "permission denied",
			wantStatusCode: http.StatusForbidden,
		},
		{
			name: "non200WithEmptyMessage",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Body:       &stubBody{data: errorWithoutMessage},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: true,
		},
		{
			name: "closeErrorIgnored",
			api: func() *ArgoApi {
				a := NewArgoApi()
				a.baseUrl = *baseURL
				a.client = &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						app := models.Application{}
						app.Metadata.Name = "demo"
						app.Status.Health.Status = "Healthy"
						app.Status.Sync.Status = "Synced"
						data, _ := json.Marshal(app)
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       &stubBody{data: data, closeErr: errors.New("close failure")},
							Header:     make(http.Header),
						}, nil
					}),
				}
				return a
			}(),
			wantErr: false,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			tc.api.maxRetries = 1
			if tc.setup != nil {
				tc.setup(t, tc.api)
			}
			app, err := tc.api.GetApplication(context.Background(), "demo", false)
			if tc.wantErr {
				assert.Error(t, err)
				assert.Nil(t, app)
				if tc.wantMsg != "" {
					assert.EqualError(t, err, tc.wantMsg)
				}
				if tc.wantStatusCode != 0 {
					var apiErr *ArgoAPIError
					require.ErrorAs(t, err, &apiErr)
					assert.Equal(t, tc.wantStatusCode, apiErr.StatusCode)
				}
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, app)
			}
		})
	}
}

func TestArgoApiDoGetRetriesOnTransientError(t *testing.T) {
	var callCount atomic.Int32
	successBody := []byte(`{"loggedIn":true,"username":"ok"}`)

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 3
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			n := callCount.Add(1)
			if n < 3 {
				return nil, errors.New("connection refused")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       &stubBody{data: successBody},
				Header:     make(http.Header),
			}, nil
		}),
	}

	body, statusCode, err := api.doGet(context.Background(), "https://example.com/api/v1/session/userinfo")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, statusCode)
	assert.JSONEq(t, string(successBody), string(body))
	assert.Equal(t, int32(3), callCount.Load())
}

func TestArgoApiDoGetExhaustsRetries(t *testing.T) {
	var callCount atomic.Int32

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 3
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			callCount.Add(1)
			return nil, errors.New("persistent timeout")
		}),
	}

	body, statusCode, err := api.doGet(context.Background(), "https://example.com/api/v1/session/userinfo")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "persistent timeout")
	assert.Nil(t, body)
	assert.Equal(t, 0, statusCode)
	assert.Equal(t, int32(3), callCount.Load())
}

func TestArgoApiDoGetNoRetryOnSuccess(t *testing.T) {
	var callCount atomic.Int32
	successBody := []byte(`{"status":"ok"}`)

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 3
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			callCount.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       &stubBody{data: successBody},
				Header:     make(http.Header),
			}, nil
		}),
	}

	body, statusCode, err := api.doGet(context.Background(), "https://example.com/api/v1/test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, statusCode)
	assert.Equal(t, successBody, body)
	assert.Equal(t, int32(1), callCount.Load())
}

// TestArgoApiDoGetHonorsContextCancellation verifies that a cancelled context stops the retry
// loop after the in-flight attempt instead of exhausting maxRetries with backoff. This is what
// lets the rollout deadline bound each individual API call (issue #304).
func TestArgoApiDoGetHonorsContextCancellation(t *testing.T) {
	var callCount atomic.Int32

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 5
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			callCount.Add(1)
			// Simulate the caller's deadline firing while the request is in flight.
			cancel()
			return nil, errors.New("transient")
		}),
	}

	start := time.Now()
	_, _, err = api.doGet(ctx, "https://example.com/api/v1/test")
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, int32(1), callCount.Load(), "cancellation must stop retries after the in-flight attempt")
	assert.Less(t, elapsed, time.Second, "must not wait out the retry backoff after cancellation")
}

// TestArgoApiDoGetNoRequestWhenContextAlreadyDone verifies that a context already past its deadline
// before the first attempt short-circuits doGet with no HTTP round-trip. This is the state a nearly
// expired rollout deadline produces on its final poll.
func TestArgoApiDoGetNoRequestWhenContextAlreadyDone(t *testing.T) {
	var callCount atomic.Int32

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 5
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			callCount.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: &stubBody{data: []byte(`{}`)}, Header: make(http.Header)}, nil
		}),
	}

	_, _, err = api.doGet(ctx, "https://example.com/api/v1/test")
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, int32(0), callCount.Load(), "an already-cancelled context must skip the HTTP round-trip entirely")
}

// TestArgoApiDoGetNoRetryOnNon2xx pins that 4xx/5xx are returned without retry: they are
// valid API responses, not transient transport errors.
func TestArgoApiDoGetNoRetryOnNon2xx(t *testing.T) {
	var callCount atomic.Int32
	errorBody := []byte(`{"message":"internal server error"}`)

	baseURL, err := url.Parse("https://example.com")
	require.NoError(t, err)

	api := NewArgoApi()
	api.baseUrl = *baseURL
	api.maxRetries = 3
	api.client = &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			callCount.Add(1)
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       &stubBody{data: errorBody},
				Header:     make(http.Header),
			}, nil
		}),
	}

	body, statusCode, err := api.doGet(context.Background(), "https://example.com/api/v1/test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, statusCode)
	assert.Equal(t, errorBody, body)
	assert.Equal(t, int32(1), callCount.Load())
}

// TestArgoApiRefusesSchemeDowngradeRedirect pins that an https→http redirect is refused
// before the http hop is requested, and that the refusal is not retried. The plain server
// stands in for the same host on another port, which a host-only cookie would match.
func TestArgoApiRefusesSchemeDowngradeRedirect(t *testing.T) {
	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer plain.Close()

	var tlsHits atomic.Int32
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tlsHits.Add(1)
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	defer secure.Close()

	argoURL, err := url.Parse(secure.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	require.NoError(t, api.Init(&config.ServerConfig{
		ArgoUrl:        config.URL{URL: *argoURL},
		ArgoToken:      "super-secret",
		ArgoApiTimeout: 5,
		SkipTlsVerify:  true,
		ArgoApiRetries: 3,
	}))

	_, err = api.GetUserInfo()
	require.ErrorIs(t, err, helpers.ErrInsecureRedirect)
	assert.Equal(t, int32(0), plainHits.Load(), "the http hop must never be requested")
	assert.Equal(t, int32(1), tlsHits.Load(), "a refused downgrade must not be retried")
}

// TestArgoApiPlainHTTPEndpointKeepsWorking pins that an ARGO_URL that starts on http still
// sends the token: only a step down from https is refused.
func TestArgoApiPlainHTTPEndpointKeepsWorking(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("argocd.token")
		if assert.NoError(t, err) {
			assert.Equal(t, "super-secret", cookie.Value)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"loggedIn":true,"username":"tester"}`))
	}))
	defer server.Close()

	argoURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	require.NoError(t, api.Init(&config.ServerConfig{
		ArgoUrl:        config.URL{URL: *argoURL},
		ArgoToken:      "super-secret",
		ArgoApiTimeout: 5,
		ArgoApiRetries: 1,
	}))

	userInfo, err := api.GetUserInfo()
	require.NoError(t, err)
	assert.True(t, userInfo.LoggedIn)
}

// TestArgoApiTokenCookieSecureForHTTPS pins that the jar never offers ARGO_TOKEN to an http
// URL on an https ARGO_URL's host. It needs a non-loopback host: cookiejar treats localhost
// as a secure origin and would send a Secure cookie there over http.
func TestArgoApiTokenCookieSecureForHTTPS(t *testing.T) {
	for _, tc := range []struct {
		name       string
		argoURL    string
		sentOnHTTP bool
	}{
		{name: "https endpoint", argoURL: "https://argocd.example.com", sentOnHTTP: false},
		{name: "http endpoint", argoURL: "http://argocd.example.com", sentOnHTTP: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argoURL, err := url.Parse(tc.argoURL)
			require.NoError(t, err)

			api := NewArgoApi()
			require.NoError(t, api.Init(&config.ServerConfig{
				ArgoUrl:   config.URL{URL: *argoURL},
				ArgoToken: "super-secret",
			}))

			plainURL := &url.URL{Scheme: "http", Host: argoURL.Host, Path: "/api/v1/session/userinfo"}
			assert.Equal(t, tc.sentOnHTTP, len(api.client.Jar.Cookies(plainURL)) == 1)
		})
	}
}

// TestArgoApiFollowsHTTPSRedirect pins that the downgrade guard leaves a legitimate
// https→https redirect, such as a path-rewriting ingress, working with the token attached.
func TestArgoApiFollowsHTTPSRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/session/userinfo" {
			http.Redirect(w, r, "/final/userinfo", http.StatusFound)
			return
		}
		cookie, err := r.Cookie("argocd.token")
		if assert.NoError(t, err) {
			assert.Equal(t, "super-secret", cookie.Value)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"loggedIn":true,"username":"tester"}`))
	}))
	defer server.Close()

	argoURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	api := NewArgoApi()
	require.NoError(t, api.Init(&config.ServerConfig{
		ArgoUrl:        config.URL{URL: *argoURL},
		ArgoToken:      "super-secret",
		ArgoApiTimeout: 5,
		SkipTlsVerify:  true,
		ArgoApiRetries: 1,
	}))

	userInfo, err := api.GetUserInfo()
	require.NoError(t, err)
	assert.True(t, userInfo.LoggedIn)
}
