// Package pandaapi is a thin client for the PANDA REST API. It only covers
// the endpoints panda-mcp uses; tools add their calls here as they are built.
package pandaapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// maxResponseBytes caps how much of an API response is read.
const maxResponseBytes = 10 << 20

// Errors for API answers that tools report to the user.
var (
	// ErrUnauthorized means the API rejected the token: it is invalid,
	// expired, from another environment, or belongs to a disabled user.
	ErrUnauthorized = errors.New("panda api: token rejected")
	// ErrForbidden means the user lacks the PANDA role for the request.
	ErrForbidden = errors.New("panda api: not allowed for this user")
	// ErrNotFound means the requested record doesn't exist.
	ErrNotFound = errors.New("panda api: not found")
	// ErrServerError means the API answered with a 5xx status. Some
	// endpoints answer an unknown UID this way instead of with 404.
	ErrServerError = errors.New("panda api: server error")
)

// Client calls the PANDA REST API.
type Client struct {
	baseURL *url.URL
	http    *http.Client
}

// New returns a client for the API at baseURL (without the /v1 prefix).
// Every call is limited by timeout.
func New(baseURL *url.URL, timeout time.Duration) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: timeout},
	}
}

// Ping checks that the API answers HTTP requests. The API has no dedicated
// health endpoint, so it asks for the root page and treats any status below
// 500 as reachable.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL.String()+"/", nil)
	if err != nil {
		return fmt.Errorf("panda api: %w", err)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("panda api: %w", err)
	}
	// Drain and close the body so the connection can be reused. Failures here
	// only cost a new connection next time, so they are not reported.
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("panda api: status %d", resp.StatusCode)
	}
	return nil
}

// User is a PANDA user as the API reports it for a token.
type User struct {
	UID   string   `json:"uid"`
	Roles []string `json:"roles"`
}

// CurrentUser returns the user a token belongs to. The API checks the
// token's signature and that the user is enabled; a failed check returns
// ErrUnauthorized.
func (c *Client) CurrentUser(ctx context.Context, token string) (User, error) {
	var user User
	err := c.getJSON(ctx, "/v1/getuser", nil, token, &user)
	return user, err
}

// getJSON sends a GET request as the token's user and decodes the JSON
// answer into out.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, token string, out any) error {
	target := c.baseURL.String() + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("panda api: GET %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("panda api: GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case resp.StatusCode == http.StatusForbidden:
		return ErrForbidden
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%w: GET %s: status %d", ErrServerError, path, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("panda api: GET %s: status %d", path, resp.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
		return fmt.Errorf("panda api: GET %s: decoding response: %w", path, err)
	}
	return nil
}
