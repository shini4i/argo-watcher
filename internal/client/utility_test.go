package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shini4i/argo-watcher/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestWatcher builds a Watcher pointing at the given URL with retries enabled
// but a zero backoff and a short outage budget, so retry-path tests run instantly.
func newTestWatcher(url string) *Watcher {
	watcher := NewWatcher(url, false, 30*time.Second)
	watcher.retryDelay = 0
	watcher.outageBudget = 50 * time.Millisecond
	return watcher
}

// captureLogs redirects the standard logger into a buffer for the rest of the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	originalWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(originalWriter) })
	return &logs
}

type flakyTransport struct {
	failures int32
	calls    int32
	fallback http.RoundTripper
}

func (f *flakyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	n := atomic.AddInt32(&f.calls, 1)
	if n <= f.failures {
		return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	}
	return f.fallback.RoundTrip(req)
}

func TestGetJSON_RetriesOn5xxThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if calls.Add(1) <= 2 {
			rw.WriteHeader(http.StatusServiceUnavailable)
			_, _ = rw.Write([]byte(`{"error":"temporarily unavailable"}`))
			return
		}
		_, _ = rw.Write([]byte(`{"message":"OK"}`))
	}))
	defer server.Close()

	watcher := newTestWatcher(server.URL)
	var resp struct {
		Message string `json:"message"`
	}
	err := watcher.getJSON(context.Background(), server.URL, &resp)

	assert.NoError(t, err)
	assert.Equal(t, "OK", resp.Message)
	assert.Equal(t, int32(3), calls.Load(), "two 503s then a 200 should be three requests")
}

// Stands in for the whole transport-failure class: connection refused/reset, DNS, timeout.
func TestGetJSON_RetriesNetworkErrorThenSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		_, _ = rw.Write([]byte(`{"message":"OK"}`))
	}))
	defer server.Close()

	transport := &flakyTransport{failures: 2, fallback: server.Client().Transport}
	watcher := newTestWatcher(server.URL)
	watcher.client.Transport = transport

	var resp struct {
		Message string `json:"message"`
	}
	err := watcher.getJSON(context.Background(), server.URL, &resp)

	assert.NoError(t, err)
	assert.Equal(t, "OK", resp.Message)
	assert.Equal(t, int32(3), atomic.LoadInt32(&transport.calls), "two dial failures then success should be three attempts")
}

// A server restart outlasts any small fixed retry count, so polling must keep going
// for as long as the outage budget allows rather than for a number of attempts.
func TestGetJSON_RidesOutARestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		_, _ = rw.Write([]byte(`{"message":"OK"}`))
	}))
	defer server.Close()

	transport := &flakyTransport{failures: 20, fallback: server.Client().Transport}
	watcher := newTestWatcher(server.URL)
	watcher.outageBudget = time.Minute
	watcher.client.Transport = transport

	var resp struct {
		Message string `json:"message"`
	}
	err := watcher.getJSON(context.Background(), server.URL, &resp)

	require.NoError(t, err)
	assert.Equal(t, "OK", resp.Message)
	assert.Equal(t, int32(21), atomic.LoadInt32(&transport.calls))
}

func TestGetJSON_GivesUpOncePersistent5xxOutlastsTheBudget(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		rw.WriteHeader(http.StatusBadGateway)
		_, _ = rw.Write([]byte(`{"error":"bad gateway"}`))
	}))
	defer server.Close()

	logs := captureLogs(t)

	watcher := newTestWatcher(server.URL)
	watcher.retryDelay = time.Millisecond
	var dummy struct{}
	err := watcher.getJSON(context.Background(), server.URL, &dummy)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "502")
	assert.Contains(t, err.Error(), "unavailable for")
	assert.Greater(t, calls.Load(), int32(1), "a persistent 5xx must be retried before giving up")
	// The attempt that spends the budget announces nothing: a line promising a
	// retry that never comes misleads an operator.
	assert.Equal(t, int(calls.Load())-1, strings.Count(logs.String(), "retrying"))
}

// TestGetJSON_RetriesATruncatedBody covers a connection that drops halfway through a
// reply: the deployment is still running, so the poll must go on.
func TestGetJSON_RetriesATruncatedBody(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			rw.Header().Set("Content-Length", "100")
			_, _ = rw.Write([]byte(`{"status":"in pro`))
			return
		}
		_, _ = rw.Write([]byte(`{"status":"deployed"}`))
	}))
	defer server.Close()

	watcher := newTestWatcher(server.URL)
	var status models.TaskStatus
	err := watcher.getJSON(context.Background(), server.URL, &status)

	require.NoError(t, err)
	assert.Equal(t, "deployed", status.Status)
	assert.Equal(t, int32(2), calls.Load())
}

// TestGetJSON_DoesNotRetryMalformedBody verifies a 200 response with an
// unparseable body is terminal: retrying an unchanging bad payload never
// succeeds, so it must fail on the first attempt.
func TestGetJSON_DoesNotRetryMalformedBody(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		_, _ = rw.Write([]byte(`{`))
	}))
	defer server.Close()

	watcher := newTestWatcher(server.URL)
	var dummy struct{}
	err := watcher.getJSON(context.Background(), server.URL, &dummy)

	assert.Error(t, err)
	assert.Equal(t, int32(1), calls.Load(), "a malformed 200 body must not be retried")
}

func TestGetJSON_GivesUpOnceNetworkErrorsOutlastTheBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		_, _ = rw.Write([]byte(`{"message":"OK"}`))
	}))
	defer server.Close()

	transport := &flakyTransport{failures: math.MaxInt32, fallback: server.Client().Transport}
	watcher := newTestWatcher(server.URL)
	watcher.retryDelay = time.Millisecond
	watcher.client.Transport = transport

	var dummy struct{}
	err := watcher.getJSON(context.Background(), server.URL, &dummy)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "connection refused")
	assert.Contains(t, err.Error(), "unavailable for")
	assert.Greater(t, atomic.LoadInt32(&transport.calls), int32(1))
}

func TestGetJSON_BackoffDoublesBetweenRetries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		_, _ = rw.Write([]byte(`{"message":"OK"}`))
	}))
	defer server.Close()

	logs := captureLogs(t)

	transport := &flakyTransport{failures: 4, fallback: server.Client().Transport}
	watcher := newTestWatcher(server.URL)
	watcher.retryDelay = time.Millisecond
	watcher.outageBudget = time.Minute
	watcher.client.Transport = transport

	var dummy struct{}
	require.NoError(t, watcher.getJSON(context.Background(), server.URL, &dummy))

	var waits []string
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if _, wait, found := strings.Cut(line, "retrying in "); found {
			waits = append(waits, wait)
		}
	}
	assert.Equal(t, []string{"1ms", "2ms", "4ms", "8ms"}, waits)
}

func TestNextRetryDelay(t *testing.T) {
	tests := []struct {
		current time.Duration
		want    time.Duration
	}{
		{current: 0, want: 0},
		{current: 2 * time.Second, want: 4 * time.Second},
		{current: 4 * time.Second, want: 8 * time.Second},
		{current: 8 * time.Second, want: maxRetryDelay},
		{current: maxRetryDelay, want: maxRetryDelay},
	}

	for _, tt := range tests {
		t.Run(tt.current.String(), func(t *testing.T) {
			assert.Equal(t, tt.want, nextRetryDelay(tt.current))
		})
	}
}

// TestGetJSON_DoesNotRetryTerminalError verifies a 4xx (auth failure) fails fast
// without wasting retries — retrying a rejected token never succeeds.
func TestGetJSON_DoesNotRetryTerminalError(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		rw.WriteHeader(http.StatusUnauthorized)
		_, _ = rw.Write([]byte(`{"error":"deploy token is invalid"}`))
	}))
	defer server.Close()

	watcher := newTestWatcher(server.URL)
	var dummy struct{}
	err := watcher.getJSON(context.Background(), server.URL, &dummy)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.Equal(t, int32(1), calls.Load(), "a terminal 4xx must not be retried")
}

func TestDoRequest(t *testing.T) {
	t.Run("200 status code", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte(`OK`))
			assert.NoError(t, err)
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)
		resp, err := watcher.doRequest(context.Background(), http.MethodGet, server.URL, nil)

		assert.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		body, err := io.ReadAll(resp.Body)
		assert.NoError(t, err)
		assert.Equal(t, "OK", string(body))
	})

	t.Run("invalid URL", func(t *testing.T) {
		watcher := NewWatcher("http://invalid-url", false, 30*time.Second)
		_, err := watcher.doRequest(context.Background(), http.MethodGet, "http://invalid-url", nil)

		assert.Error(t, err)
	})
}

func TestGetJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		assert.Equal(t, req.URL.String(), "/test")
		if _, err := rw.Write([]byte(`{"message": "OK"}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	watcher := NewWatcher(server.URL, false, 30*time.Second)

	type response struct {
		Message string `json:"message"`
	}
	var resp response

	err := watcher.getJSON(context.Background(), server.URL+"/test", &resp)

	assert.NoError(t, err)

	assert.Equal(t, "OK", resp.Message)
}

// The error must carry the server's response body, not just the status code: "received
// status 401: deploy token is invalid" beats "received non-200 status code: 401".
func TestGetJSON_NonOKResponseSurfacesBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		rw.WriteHeader(http.StatusUnauthorized)
		_, _ = rw.Write([]byte(`{"error":"deploy token is invalid"}`))
	}))
	defer server.Close()

	watcher := NewWatcher(server.URL, false, 30*time.Second)
	var dummy struct{}
	err := watcher.getJSON(context.Background(), server.URL, &dummy)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.Contains(t, err.Error(), "deploy token is invalid")
}

func TestServerErrorFromResponse(t *testing.T) {
	const authHint = "check ARGO_WATCHER_DEPLOY_TOKEN or BEARER_TOKEN"

	t.Run("empty body falls back to status code only", func(t *testing.T) {
		err := serverErrorFromResponse(http.StatusBadGateway, []byte("   "))

		assert.Error(t, err)
		assert.Equal(t, "argo-watcher returned status 502", err.Error())
		assert.NotContains(t, err.Error(), ": ", "must not emit a trailing colon with an empty reason")
	})

	t.Run("401 appends the auth hint", func(t *testing.T) {
		err := serverErrorFromResponse(http.StatusUnauthorized, []byte(`{"error":"deploy token is invalid"}`))

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "401")
		assert.Contains(t, err.Error(), "deploy token is invalid")
		assert.Contains(t, err.Error(), authHint)
	})

	t.Run("403 appends the auth hint", func(t *testing.T) {
		err := serverErrorFromResponse(http.StatusForbidden, []byte(`{"error":"not a member of any privileged group"}`))

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "403")
		assert.Contains(t, err.Error(), "not a member of any privileged group")
		assert.Contains(t, err.Error(), authHint)
	})

	t.Run("non-auth status surfaces reason without the auth hint", func(t *testing.T) {
		err := serverErrorFromResponse(http.StatusServiceUnavailable, []byte("gateway timeout"))

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "503")
		assert.Contains(t, err.Error(), "gateway timeout")
		assert.NotContains(t, err.Error(), authHint)
	})
}

func TestGetImagesList(t *testing.T) {
	expectedList := []models.Image{
		{
			Image: "example/app",
			Tag:   testVersion,
		},
		{
			Image: "example/web",
			Tag:   testVersion,
		},
	}

	images := getImagesList([]string{"example/app", "example/web"}, testVersion)

	assert.Equal(t, expectedList, images)
}

func TestCreateTask(t *testing.T) {
	t.Run("TimeoutProvided", func(t *testing.T) {
		config := &Config{
			App:         "test-app",
			Author:      "test-author",
			Project:     "test-project",
			Images:      []string{"image1", "image2"},
			Tag:         "test-tag",
			TaskTimeout: 30,
		}

		expectedTask := models.Task{
			App:     "test-app",
			Author:  "test-author",
			Project: "test-project",
			Images: []models.Image{
				{
					Image: "image1",
					Tag:   "test-tag",
				},
				{
					Image: "image2",
					Tag:   "test-tag",
				},
			},
			Timeout: 30,
		}

		task := createTask(config)

		assert.Equal(t, expectedTask, task)
	})

	t.Run("TimeoutNotProvided", func(t *testing.T) {
		config := &Config{
			App:     "test-app",
			Author:  "test-author",
			Project: "test-project",
			Images:  []string{"image1", "image2"},
			Tag:     "test-tag",
		}

		expectedTask := models.Task{
			App:     "test-app",
			Author:  "test-author",
			Project: "test-project",
			Images: []models.Image{
				{
					Image: "image1",
					Tag:   "test-tag",
				},
				{
					Image: "image2",
					Tag:   "test-tag",
				},
			},
		}

		task := createTask(config)

		assert.Equal(t, expectedTask, task)
		assert.Zero(t, task.Timeout)
	})

	t.Run("RefreshOverride", func(t *testing.T) {
		refresh := false
		config := &Config{
			App:     "test-app",
			Author:  "test-author",
			Project: "test-project",
			Images:  []string{"image1"},
			Tag:     "test-tag",
			Refresh: &refresh,
		}

		task := createTask(config)

		require.NotNil(t, task.Refresh, "an explicit TASK_REFRESH must propagate to the task")
		assert.False(t, *task.Refresh)
	})

	t.Run("RefreshUnset", func(t *testing.T) {
		config := &Config{
			App:     "test-app",
			Author:  "test-author",
			Project: "test-project",
			Images:  []string{"image1"},
			Tag:     "test-tag",
		}

		task := createTask(config)

		assert.Nil(t, task.Refresh, "an omitted TASK_REFRESH must leave the server default in effect")
	})
}

func TestPrintClientConfiguration(t *testing.T) {
	clientConfig = &Config{
		Url:     "http://localhost:8080",
		Images:  []string{"image1", "image2"},
		Tag:     "test-tag",
		App:     "test-app",
		Author:  "test-author",
		Project: "test-project",
		Token:   "",
		Timeout: 30 * time.Second,
		Debug:   true,
	}

	watcher := NewWatcher("http://localhost:8080", true, 30*time.Second)
	task := models.Task{
		App:     "test-app",
		Author:  "test-author",
		Project: "test-project",
		Images: []models.Image{
			{
				Image: "image1",
				Tag:   "test-tag",
			},
			{
				Image: "image2",
				Tag:   "test-tag",
			},
		},
	}

	expectedOutput := "Got the following configuration:\n" +
		"ARGO_WATCHER_URL: http://localhost:8080\n" +
		"ARGO_APP: test-app\n" +
		"COMMIT_AUTHOR: test-author\n" +
		"PROJECT_NAME: test-project\n" +
		"IMAGE_TAG: test-tag\n" +
		"IMAGES: [{image1 test-tag} {image2 test-tag}]\n\n" +
		"Neither deploy token nor JSON Web token found, git commit will not be performed\n"

	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	printClientConfiguration(watcher, task)

	err := w.Close()
	assert.NoError(t, err)

	os.Stdout = oldStdout

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)

	assert.Equal(t, expectedOutput, buf.String())
}

func TestGenerateAppUrl(t *testing.T) {
	t.Run("SuccessScenarioAlias", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			assert.Equal(t, req.URL.String(), "/api/v1/config")

			configResponse := struct {
				ArgoCDURL      string `json:"argo_cd_url"`
				ArgoCDURLAlias string `json:"argo_cd_url_alias"`
			}{
				ArgoCDURL:      "http://localhost:8080",
				ArgoCDURLAlias: "https://argo-cd.example.com",
			}

			jsonData, _ := json.Marshal(configResponse)
			_, err := rw.Write(jsonData)
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		task := models.Task{
			App: "test-app",
		}

		appUrl, err := generateAppUrl(context.Background(), watcher, task)

		assert.Nil(t, err)

		expectedOutput := "https://argo-cd.example.com/applications/test-app"

		assert.Equal(t, expectedOutput, appUrl)
	})

	t.Run("SuccessScenarioNoAlias", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			assert.Equal(t, req.URL.String(), "/api/v1/config")

			configResponse := struct {
				ArgoCDURL string `json:"argo_cd_url"`
			}{
				ArgoCDURL: "http://localhost:8080",
			}

			jsonData, _ := json.Marshal(configResponse)
			_, err := rw.Write(jsonData)
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		task := models.Task{
			App: "test-app",
		}

		appUrl, err := generateAppUrl(context.Background(), watcher, task)

		assert.Nil(t, err)

		expectedOutput := "http://localhost:8080/applications/test-app"

		assert.Equal(t, expectedOutput, appUrl)
	})

	// The alias wins over argo_cd_url, and a trailing slash on it must not produce
	// a doubled one in the link.
	t.Run("SuccessScenarioAliasWithTrailingSlash", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			assert.Equal(t, req.URL.String(), "/api/v1/config")

			configResponse := struct {
				ArgoCDURL      string `json:"argo_cd_url"`
				ArgoCDURLAlias string `json:"argo_cd_url_alias"`
			}{
				ArgoCDURL:      "http://argo-cd.internal:8080",
				ArgoCDURLAlias: "https://argo-cd.example.com/",
			}

			jsonData, _ := json.Marshal(configResponse)
			_, err := rw.Write(jsonData)
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: "test-app"})

		assert.Nil(t, err)
		assert.Equal(t, "https://argo-cd.example.com/applications/test-app", appUrl)
	})

	// An ArgoCD published under a sub-path is reachable only with that path kept,
	// and the Web UI has always kept it.
	t.Run("SuccessScenarioUrlWithPath", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			assert.Equal(t, req.URL.String(), "/api/v1/config")

			configResponse := struct {
				ArgoCDURL string `json:"argo_cd_url"`
			}{
				ArgoCDURL: "https://platform.example.com/argocd/",
			}

			jsonData, _ := json.Marshal(configResponse)
			_, err := rw.Write(jsonData)
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: "test-app"})

		assert.Nil(t, err)
		assert.Equal(t, "https://platform.example.com/argocd/applications/test-app", appUrl)
	})

	// The application route belongs in the path. Appending it as text put it inside
	// the query value instead, and a fragment swallowed it the same way.
	t.Run("SuccessScenarioUrlWithQueryAndFragment", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			assert.Equal(t, req.URL.String(), "/api/v1/config")

			configResponse := struct {
				ArgoCDURL string `json:"argo_cd_url"`
			}{
				ArgoCDURL: "https://platform.example.com/argocd?view=tree#overview",
			}

			jsonData, _ := json.Marshal(configResponse)
			_, err := rw.Write(jsonData)
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: "test-app"})

		assert.Nil(t, err)
		assert.Equal(t, "https://platform.example.com/argocd/applications/test-app?view=tree#overview", appUrl)
	})

	// The app name is one path segment: a slash or dot-segment in it must not
	// climb out of /applications.
	t.Run("AppNameStaysOneSegment", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			_, err := rw.Write([]byte(`{"argo_cd_url":"https://argo-cd.example.com"}`))
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: "../settings"})

		assert.Nil(t, err)
		assert.Equal(t, "https://argo-cd.example.com/applications/..%2Fsettings", appUrl)
	})

	// PathEscape leaves "." and ".." intact, and JoinPath would resolve them as dot
	// segments, so they are refused instead of producing a link to the wrong page.
	for _, app := range []string{".", ".."} {
		t.Run("DotSegmentAppNameRejected/"+app, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				_, err := rw.Write([]byte(`{"argo_cd_url":"https://argo-cd.example.com"}`))
				if err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()

			watcher := NewWatcher(server.URL, false, 30*time.Second)

			appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: app})

			assert.Error(t, err)
			assert.Empty(t, appUrl)
		})
	}

	// Characters legal in an Argo CD app name must pass through unescaped, or the
	// link points at a different application.
	t.Run("ValidAppNameUnchanged", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			_, err := rw.Write([]byte(`{"argo_cd_url":"https://argo-cd.example.com"}`))
			if err != nil {
				t.Error(err)
			}
		}))
		defer server.Close()

		watcher := NewWatcher(server.URL, false, 30*time.Second)

		appUrl, err := generateAppUrl(context.Background(), watcher, models.Task{App: "team.app_v2-prod"})

		assert.Nil(t, err)
		assert.Equal(t, "https://argo-cd.example.com/applications/team.app_v2-prod", appUrl)
	})

	t.Run("ErrorScenario", func(t *testing.T) {
		// Create a new Watcher instance with an invalid URL. A dial failure is
		// transient, so use the zero-backoff test watcher to skip retry sleeps.
		invalidURL := "http://invalid-url"
		watcher := newTestWatcher(invalidURL)

		task := models.Task{
			App: "test-app",
		}

		appUrl, err := generateAppUrl(context.Background(), watcher, task)

		assert.NotNil(t, err)

		assert.Equal(t, "", appUrl)
	})
}

func TestSetupWatcher(t *testing.T) {
	config := &Config{
		Url:   "http://localhost:8080",
		Debug: true,
	}

	watcher := setupWatcher(config)

	assert.Equal(t, config.Url, watcher.baseUrl)
	assert.Equal(t, config.Debug, watcher.debugMode)
	assert.Equal(t, credential{}, watcher.auth, "a client with no token configured carries no credential")

	t.Run("carries the configured deploy token", func(t *testing.T) {
		watcher := setupWatcher(&Config{Url: "http://localhost:8080", Token: "s3cr3t-deploy-token"})

		assert.Equal(t, credential{header: deployTokenHeader, value: "s3cr3t-deploy-token"}, watcher.auth)
	})

	t.Run("carries the configured JWT", func(t *testing.T) {
		watcher := setupWatcher(&Config{Url: "http://localhost:8080", JsonWebToken: testJWT})

		assert.Equal(t, credential{header: jwtHeader, value: testJWT}, watcher.auth)
	})

	// The warning must not depend on DEBUG: an ignored deploy token is a surprise worth
	// one line in every CI log, not only in verbose ones.
	t.Run("warns that BEARER_TOKEN overrides the deploy token", func(t *testing.T) {
		var logs bytes.Buffer
		original := log.Writer()
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(original) })

		watcher := setupWatcher(&Config{Url: "http://localhost:8080", JsonWebToken: testJWT, Token: "s3cr3t-deploy-token"})

		assert.Equal(t, credential{header: jwtHeader, value: testJWT}, watcher.auth)
		assert.Contains(t, logs.String(),
			"warning: both BEARER_TOKEN and ARGO_WATCHER_DEPLOY_TOKEN are set, using BEARER_TOKEN")
		assert.NotContains(t, logs.String(), "s3cr3t-deploy-token", "the warning must not echo a credential")
		assert.NotContains(t, logs.String(), testJWT, "the warning must not echo a credential")
	})

	t.Run("does not warn when only one credential is set", func(t *testing.T) {
		var logs bytes.Buffer
		original := log.Writer()
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(original) })

		setupWatcher(&Config{Url: "http://localhost:8080", JsonWebToken: testJWT})
		setupWatcher(&Config{Url: "http://localhost:8080", Token: "s3cr3t-deploy-token"})

		assert.Empty(t, logs.String())
	})
}

// A cancelled CI job must stop the client at the next checkpoint instead of
// sleeping out the whole retry budget.
func TestGetJSON_CancellingStopsTheRetryWait(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		rw.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	watcher := newTestWatcher(server.URL)
	watcher.retryDelay = time.Hour

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for calls.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()

	start := time.Now()
	var dummy struct{}
	err := watcher.getJSON(ctx, server.URL, &dummy)

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), 10*time.Second, "the wait must end with the context, not run its hour out")
	assert.Equal(t, int32(1), calls.Load(), "no attempt may start after the context is done")
}

// A request cancelled in flight fails like a network error; it must still stop the
// client rather than be announced and waited on as a retry.
func TestGetJSON_CancellingMidRequestStopsWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		<-req.Context().Done()
	}))
	defer server.Close()

	logs := captureLogs(t)

	watcher := newTestWatcher(server.URL)
	watcher.retryDelay = time.Hour
	watcher.outageBudget = time.Minute

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for calls.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()

	var dummy struct{}
	err := watcher.getJSON(ctx, server.URL, &dummy)

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Contains(t, err.Error(), "stopped retrying")
	assert.Equal(t, int32(1), calls.Load())
	assert.NotContains(t, logs.String(), "retrying in")
}

func TestWaitOrCancel(t *testing.T) {
	t.Run("returns once the wait elapses", func(t *testing.T) {
		require.NoError(t, waitOrCancel(context.Background(), time.Millisecond))
	})

	t.Run("returns the context error when cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := waitOrCancel(ctx, time.Hour)

		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	})
}
