// Package pandaapi is a thin client for the PANDA REST API. It only covers
// the endpoints panda-mcp uses; tools add their calls here as they are built.
package pandaapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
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
