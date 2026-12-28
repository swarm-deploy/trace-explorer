// Package sourcehttp limits read-only requests to a configured data source.
package sourcehttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const maxBody = 16 << 20

// Client reuses connections to one HTTP(S) endpoint, including its path prefix.
type Client struct {
	base   *url.URL
	client *http.Client
}

// New rejects credentials, queries and fragments. Redirects are never followed.
func New(endpoint string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(endpoint, "?#") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("datasource.endpoint must be an HTTP(S) base URL without credentials, query or fragment")
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 {
			return nil, errors.New("invalid datasource port")
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxResponseHeaderBytes = 64 << 10
	return &Client{base: u, client: &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Close releases any pooled connections after active requests finish.
func (c *Client) Close() { c.client.CloseIdleConnections() }

// Get bounds the decoded response before parsing. On 404, the body accompanies
// NotFound so adapters can distinguish a documented empty search from a bad URL.
// The body is untrusted and must never be logged or included in errors.
func (c *Client) Get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	u := c.base.JoinPath(path)
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, status.Error(codes.Internal, "cannot construct read request")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, readError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNotFound:
	case http.StatusBadRequest, http.StatusNotImplemented:
		return nil, status.Error(codes.Unimplemented, "query not supported by source")
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return nil, status.Error(codes.DeadlineExceeded, "source timeout")
	case http.StatusTooManyRequests, http.StatusRequestEntityTooLarge:
		return nil, status.Error(codes.ResourceExhausted, "source limit exceeded")
	default:
		return nil, status.Error(codes.Unavailable, "source unavailable")
	}
	data, err := boundedBody(ctx, resp, maxBody)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return data, status.Error(codes.NotFound, "source returned no data")
	}
	return data, nil
}

// Reject a known excessive length before downloading. Compressed and
// streamed responses still need an independent decoded byte limit.
func boundedBody(ctx context.Context, resp *http.Response, limit int64) ([]byte, error) {
	if resp.ContentLength <= limit {
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, readError(ctx, err)
		}
		if int64(len(data)) <= limit {
			return data, nil
		}
	}
	return nil, status.Errorf(codes.ResourceExhausted, "source response exceeds %d bytes", limit)
}

func readError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return status.Error(codes.DeadlineExceeded, "source timeout")
	}
	return status.Error(codes.Unavailable, "source request failed")
}
