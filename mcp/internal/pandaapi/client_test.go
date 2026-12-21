package pandaapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, status int) *Client {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/", r.URL.Path)
		w.WriteHeader(status)
	}))
	t.Cleanup(api.Close)

	baseURL, err := url.Parse(api.URL)
	require.NoError(t, err)
	return New(baseURL, time.Second)
}

func TestPing_ReachableForStatusBelow500(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusUnauthorized} {
		assert.NoError(t, newTestClient(t, status).Ping(context.Background()), status)
	}
}

func TestPing_FailsOnServerError(t *testing.T) {
	err := newTestClient(t, http.StatusBadGateway).Ping(context.Background())
	assert.ErrorContains(t, err, "status 502")
}

func TestPing_FailsWhenUnreachable(t *testing.T) {
	api := httptest.NewServer(http.NotFoundHandler())
	baseURL, err := url.Parse(api.URL)
	require.NoError(t, err)
	api.Close()

	assert.Error(t, New(baseURL, time.Second).Ping(context.Background()))
}
