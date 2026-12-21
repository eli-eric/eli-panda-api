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

func newUserAPI(t *testing.T, status int, body string) *Client {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/getuser", r.URL.Path)
		assert.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)

	baseURL, err := url.Parse(api.URL)
	require.NoError(t, err)
	return New(baseURL, time.Second)
}

func TestCurrentUser(t *testing.T) {
	client := newUserAPI(t, http.StatusOK, `{"uid":"u-1","roles":["basics","systems-view"]}`)

	user, err := client.CurrentUser(context.Background(), "user-token")
	require.NoError(t, err)
	assert.Equal(t, User{UID: "u-1", Roles: []string{"basics", "systems-view"}}, user)
}

func TestCurrentUser_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		check  func(t *testing.T, err error)
	}{
		"rejected token": {http.StatusUnauthorized, `{"message":"Unauthorized"}`, func(t *testing.T, err error) {
			assert.ErrorIs(t, err, ErrUnauthorized)
		}},
		"server error": {http.StatusInternalServerError, ``, func(t *testing.T, err error) {
			assert.ErrorContains(t, err, "status 500")
		}},
		"not json": {http.StatusOK, `<html>`, func(t *testing.T, err error) {
			assert.ErrorContains(t, err, "decoding response")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newUserAPI(t, tc.status, tc.body).CurrentUser(context.Background(), "user-token")
			require.Error(t, err)
			tc.check(t, err)
		})
	}
}
