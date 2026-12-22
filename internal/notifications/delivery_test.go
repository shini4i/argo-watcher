package notifications

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/shini4i/argo-watcher/internal/config"
	"github.com/shini4i/argo-watcher/internal/helpers"
	"github.com/shini4i/argo-watcher/internal/mocks"
)

func TestValidateReceiverURL(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		wantErr string
	}{
		{name: "absolute http", rawURL: "http://example.com/hook"},
		{name: "absolute https", rawURL: "https://example.com/hook"},
		{name: "empty", rawURL: "", wantErr: "webhook url cannot be empty"},
		{name: "blank", rawURL: "   ", wantErr: "webhook url cannot be empty"},
		{name: "no scheme", rawURL: "example.com/hook", wantErr: "webhook url must be an http:// or https:// URL"},
		{name: "wrong scheme", rawURL: "ftp://example.com/hook", wantErr: "webhook url must be an http:// or https:// URL"},
		{name: "no host", rawURL: "http:///hook", wantErr: "webhook url is missing a host"},
		{name: "unparsable", rawURL: "http://exa mple.com", wantErr: "webhook url is not a valid URL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validateReceiverURL("webhook", tt.rawURL)
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, strings.TrimSpace(tt.rawURL), got)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantErr, err.Error())
		})
	}
}

// The receiver URL is itself the credential, so a rejection must describe the fault
// without reprinting the value: config errors are logged.
func TestValidateReceiverURL_KeepsTheURLOutOfTheError(t *testing.T) {
	// Not a real protocol, on purpose: an ftp:// URL carrying userinfo is what secret
	// scanners are built to flag, and a fixture is not worth a finding to triage.
	_, err := validateReceiverURL("webhook", "notaprotocol://user:wr0ngpass@example.com/hook?token=s3cr3t")

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "wr0ngpass")
	assert.NotContains(t, err.Error(), "s3cr3t")
	assert.NotContains(t, err.Error(), "example.com")
}

func TestDeliverPost(t *testing.T) {
	t.Run("returns the response body on an allowed status", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockHTTPClient(ctrl)
		client.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
			assert.Equal(t, http.MethodPost, req.Method)
			assert.Equal(t, "https://example.com/hook", req.URL.String())
			assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
			assert.Equal(t, "Bearer t", req.Header.Get("Authorization"))
			// The only thing stopping an unresponsive receiver holding a rollout open.
			deadline, bounded := req.Context().Deadline()
			assert.True(t, bounded, "a delivery must carry a deadline")
			assert.InDelta(t, 15, time.Until(deadline).Seconds(), 2)
			body, _ := io.ReadAll(req.Body)
			assert.Equal(t, `{"a":1}`, string(body))
			return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{"id":"p1"}`))}, nil
		})

		body, err := deliverPost(client, "mattermost", "https://example.com/hook",
			map[string]string{"Content-Type": "application/json", "Authorization": "Bearer t"},
			[]byte(`{"a":1}`), []int{http.StatusCreated})

		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"p1"}`, string(body))
	})

	t.Run("reports a disallowed status with the response body", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockHTTPClient(ctrl)
		client.EXPECT().Do(gomock.Any()).Return(&http.Response{
			StatusCode: http.StatusTeapot,
			Body:       io.NopCloser(strings.NewReader("nope")),
		}, nil)

		_, err := deliverPost(client, "webhook", "https://example.com/hook", nil, nil, []int{http.StatusOK})

		require.Error(t, err)
		assert.Equal(t, "webhook returned status code 418: nope", err.Error())
	})

	t.Run("truncates an oversized error body", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockHTTPClient(ctrl)
		client.EXPECT().Do(gomock.Any()).Return(&http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", maxErrorBodySize*2))),
		}, nil)

		_, err := deliverPost(client, "webhook", "https://example.com/hook", nil, nil, []int{http.StatusOK})

		require.Error(t, err)
		assert.Len(t, err.Error(), len("webhook returned status code 500: ")+maxErrorBodySize)
	})

	// The only thing stopping an untrusted receiver making the watcher read an
	// unbounded body into memory on a delivery it accepted.
	t.Run("caps an oversized accepted body", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockHTTPClient(ctrl)
		client.EXPECT().Do(gomock.Any()).Return(&http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(strings.Repeat("x", maxResponseBodySize*2))),
		}, nil)

		body, err := deliverPost(client, "webhook", "https://example.com/hook", nil, nil, []int{http.StatusOK})

		require.NoError(t, err)
		assert.Len(t, body, maxResponseBodySize)
	})

	// net/http reports a transport failure as a *url.Error quoting the whole URL.
	t.Run("keeps the URL out of a transport error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		client := mocks.NewMockHTTPClient(ctrl)
		client.EXPECT().Do(gomock.Any()).Return(nil, &url.Error{
			Op:  "Post",
			URL: "https://example.com/hook?token=s3cr3t",
			Err: errors.New("connection refused"),
		})

		_, err := deliverPost(client, "webhook", "https://example.com/hook?token=s3cr3t", nil, nil, []int{http.StatusOK})

		require.Error(t, err)
		assert.NotContains(t, err.Error(), "s3cr3t")
		assert.Contains(t, err.Error(), "connection refused")
	})
}

// A URL with stray whitespace must be corrected at construction, not left to fail
// http.NewRequestWithContext on every single send.
func TestNewStrategies_StoreTheTrimmedURL(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := mocks.NewMockHTTPClient(ctrl)

	webhook, err := NewWebhookStrategy(&config.WebhookConfig{
		Enabled: true,
		Url:     "  https://example.com/hook  ",
		Format:  `{"id":"{{.Id}}"}`,
	}, client)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/hook", webhook.url)

	mattermost, err := NewMattermostStrategy(&config.MattermostConfig{
		Enabled:   true,
		Url:       "  https://mm.example.com/  ",
		Token:     "t",
		ChannelId: "c",
		Format:    "{{.Id}}",
	}, client)
	require.NoError(t, err)
	assert.Equal(t, "https://mm.example.com", mattermost.baseURL)
}

// TestDeliverPost_Redirects covers a receiver URL that has moved. net/http follows a 301,
// 302 or 303 as a GET without the body, and a 200 to that GET would read as a delivery.
func TestDeliverPost_Redirects(t *testing.T) {
	deliver := func(t *testing.T, status int, allowed ...int) (received []string, err error) {
		t.Helper()
		mux := http.NewServeMux()
		mux.HandleFunc("/old", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/new?token=s3cr3t")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`moved to <a href="/new?token=s3cr3t">here</a>`))
		})
		mux.HandleFunc("/new", func(_ http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			received = append(received, r.Method+" "+string(body))
		})
		server := httptest.NewServer(mux)
		defer server.Close()

		_, err = deliverPost(NewHTTPClient(), "webhook", server.URL+"/old", nil, []byte("payload"), append(allowed, http.StatusOK))
		return received, err
	}

	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		t.Run(fmt.Sprintf("%d is refused", status), func(t *testing.T) {
			received, err := deliver(t, status)

			require.ErrorContains(t, err, "redirect")
			assert.NotContains(t, err.Error(), "s3cr3t", "a receiver URL is a credential")
			assert.NotContains(t, err.Error(), "127.0.0.1")
			assert.Empty(t, received)
		})
	}

	// Some receivers process the POST and answer with a redirect to its result.
	t.Run("302 is a success when it is allowed", func(t *testing.T) {
		received, err := deliver(t, http.StatusFound, http.StatusFound)

		require.NoError(t, err)
		assert.Empty(t, received)
	})

	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(fmt.Sprintf("%d keeps the body and is followed", status), func(t *testing.T) {
			received, err := deliver(t, status)

			require.NoError(t, err)
			assert.Equal(t, []string{"POST payload"}, received)
		})
	}
}

// A same-host redirect keeps the credential headers, so a step down to http would send
// them in the clear.
func TestDeliverPost_RefusesAStepDownFromHTTPS(t *testing.T) {
	var reached atomic.Bool
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/hook?token=s3cr3t", http.StatusTemporaryRedirect)
	}))
	defer secure.Close()
	client := NewHTTPClient()
	client.Transport = secure.Client().Transport

	_, err := deliverPost(client, "webhook", secure.URL, nil, []byte("payload"), []int{http.StatusOK})

	require.ErrorIs(t, err, helpers.ErrInsecureRedirect)
	assert.NotContains(t, err.Error(), "s3cr3t")
	assert.False(t, reached.Load())
}

func TestDeliverPost_StopsARedirectLoop(t *testing.T) {
	var hops atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	_, err := deliverPost(NewHTTPClient(), "webhook", server.URL, nil, []byte("payload"), []int{http.StatusOK})

	require.Error(t, err)
	assert.Equal(t, int32(helpers.MaxRedirects), hops.Load())
}
