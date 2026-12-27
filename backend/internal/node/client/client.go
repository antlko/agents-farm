// Package client talks to the server's worker API (spec 6.6).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/protocol"
)

// APIError is an error answered by the server.
type APIError struct {
	Status     int
	Code       string
	Message    string
	NextOffset *int64
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("server answered %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("server answered %d %s", e.Status, e.Code)
}

// IsStatus reports whether err is an APIError with this status.
func IsStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}

// IsCode reports whether err is an APIError with this code.
func IsCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

// IsUnauthorized is true for a 401 (the node key was revoked or is wrong).
func IsUnauthorized(err error) bool { return IsStatus(err, http.StatusUnauthorized) }

// IsUpgradeRequired is true for a 426.
func IsUpgradeRequired(err error) bool { return IsStatus(err, http.StatusUpgradeRequired) }

// IsStale is true for a 409 stale_attempt.
func IsStale(err error) bool { return IsCode(err, protocol.ErrStaleAttempt) }

// Client is a worker API client.
type Client struct {
	Base        string
	Key         string
	HTTP        *http.Client
	NodeVersion string
	// Sleep waits between retries; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
	// Rand returns a number in [0,1) for jitter.
	Rand func() float64
}

// New returns a client for base (no trailing slash).
func New(base, key, nodeVersion string) *Client {
	return &Client{
		Base:        strings.TrimRight(base, "/"),
		Key:         key,
		NodeVersion: nodeVersion,
		HTTP:        &http.Client{Timeout: 60 * time.Second},
		Sleep:       sleep,
		Rand:        rand.Float64,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Backoff is the retry delay after the n-th failure (n from 0): 0.5 s
// doubling up to 30 s, with up to 25 percent jitter (rnd in [0,1)).
func Backoff(n int, rnd float64) time.Duration {
	d := 500 * time.Millisecond
	for i := 0; i < n && d < 30*time.Second; i++ {
		d *= 2
	}
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	j := 1 - 0.25 + 0.25*rnd // 0.75 .. 1.0, never above the cap
	return time.Duration(float64(d) * j)
}

type req struct {
	method string
	path   string
	query  url.Values
	body   []byte
	ctype  string
	auth   bool
	retry  bool // retry network errors and 5xx forever (until ctx ends)
}

// do performs a request and returns status, headers and body.
func (c *Client) do(ctx context.Context, r req) (*http.Response, []byte, error) {
	u := c.Base + r.path
	if len(r.query) > 0 {
		u += "?" + r.query.Encode()
	}
	for n := 0; ; n++ {
		hr, err := http.NewRequestWithContext(ctx, r.method, u, bytes.NewReader(r.body))
		if err != nil {
			return nil, nil, err
		}
		hr.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.Version))
		hr.Header.Set("User-Agent", "farm-node/"+c.NodeVersion)
		if r.ctype != "" {
			hr.Header.Set("Content-Type", r.ctype)
		}
		if r.auth {
			hr.Header.Set("Authorization", "Bearer "+c.Key)
		}
		resp, err := c.HTTP.Do(hr)
		var body []byte
		if err == nil {
			body, err = io.ReadAll(io.LimitReader(resp.Body, 64<<20))
			resp.Body.Close()
		}
		retryable := err != nil || resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		if err == nil && !retryable {
			if resp.StatusCode >= 400 {
				return resp, body, parseError(resp.StatusCode, body)
			}
			return resp, body, nil
		}
		if err == nil {
			err = parseError(resp.StatusCode, body)
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if !r.retry {
			return nil, nil, err
		}
		if serr := c.Sleep(ctx, Backoff(n, c.Rand())); serr != nil {
			return nil, nil, serr
		}
	}
}

func parseError(status int, body []byte) error {
	var eb protocol.ErrorBody
	if json.Unmarshal(body, &eb) == nil && eb.Error != "" {
		return &APIError{Status: status, Code: eb.Error, Message: eb.Message, NextOffset: eb.NextOffset}
	}
	msg := strings.TrimSpace(string(body))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return &APIError{Status: status, Code: "http_" + strconv.Itoa(status), Message: msg}
}

func (c *Client) json(ctx context.Context, r req, in, out any) error {
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		r.body, r.ctype = b, "application/json"
	}
	_, body, err := c.do(ctx, r)
	if err != nil {
		return err
	}
	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("the server sent an answer farm-node cannot read (%v). Check that the server and farm-node versions match", err)
		}
	}
	return nil
}

func stepPath(id int64, suffix string) string {
	return protocol.PathStepPrefix + strconv.FormatInt(id, 10) + suffix
}

func attemptQuery(attempt int) url.Values {
	return url.Values{"attempt": {strconv.Itoa(attempt)}}
}

// Register exchanges the one-time token for a node key. Not retried: the
// token works once.
func (c *Client) Register(ctx context.Context, rq protocol.RegisterRequest) (protocol.RegisterResponse, error) {
	var out protocol.RegisterResponse
	err := c.json(ctx, req{method: "POST", path: protocol.PathRegister}, rq, &out)
	return out, err
}

// Hello announces this node and returns farm-wide settings.
func (c *Client) Hello(ctx context.Context, rq protocol.HelloRequest) (protocol.HelloResponse, error) {
	var out protocol.HelloResponse
	err := c.json(ctx, req{method: "POST", path: protocol.PathHello, auth: true}, rq, &out)
	return out, err
}

// Heartbeat sends one heartbeat.
func (c *Client) Heartbeat(ctx context.Context, rq protocol.HeartbeatRequest) (protocol.HeartbeatResponse, error) {
	var out protocol.HeartbeatResponse
	err := c.json(ctx, req{method: "POST", path: protocol.PathHeartbeat, auth: true}, rq, &out)
	return out, err
}

// Claim asks for work.
func (c *Client) Claim(ctx context.Context) (protocol.ClaimResponse, error) {
	var out protocol.ClaimResponse
	err := c.json(ctx, req{method: "POST", path: protocol.PathClaim, auth: true}, protocol.ClaimRequest{}, &out)
	return out, err
}

// Started tells the server the step began (retried).
func (c *Client) Started(ctx context.Context, stepID int64, attempt int, baseSHA string) error {
	return c.json(ctx, req{method: "POST", path: stepPath(stepID, protocol.SuffixStarted), query: attemptQuery(attempt), auth: true, retry: true},
		protocol.StartedRequest{BaseSHA: baseSHA}, nil)
}

// Secrets fetches secret values and the git credential (retried).
func (c *Client) Secrets(ctx context.Context, stepID int64, attempt int) (protocol.SecretsResponse, error) {
	var out protocol.SecretsResponse
	err := c.json(ctx, req{method: "POST", path: stepPath(stepID, protocol.SuffixSecrets), query: attemptQuery(attempt), auth: true, retry: true}, struct{}{}, &out)
	return out, err
}

// GetPatch downloads the cumulative patch so far.
func (c *Client) GetPatch(ctx context.Context, stepID int64, attempt int) ([]byte, error) {
	_, body, err := c.do(ctx, req{method: "GET", path: stepPath(stepID, protocol.SuffixPatch), query: attemptQuery(attempt), auth: true, retry: true})
	return body, err
}

// PutPatch uploads the cumulative patch (retried).
func (c *Client) PutPatch(ctx context.Context, stepID int64, attempt int, patch []byte) (string, error) {
	var out protocol.PatchResponse
	_, body, err := c.do(ctx, req{method: "PUT", path: stepPath(stepID, protocol.SuffixPatch), query: attemptQuery(attempt),
		body: patch, ctype: "application/octet-stream", auth: true, retry: true})
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return out.SHA256, nil
}

// PostLogs uploads one log chunk at offset. A single attempt: the uploader
// loop owns retries. An offset_mismatch comes back as an APIError whose
// NextOffset is set.
func (c *Client) PostLogs(ctx context.Context, stepID int64, attempt int, offset int64, chunk []byte) (int64, error) {
	q := attemptQuery(attempt)
	q.Set("offset", strconv.FormatInt(offset, 10))
	var out protocol.LogsResponse
	_, body, err := c.do(ctx, req{method: "POST", path: stepPath(stepID, protocol.SuffixLogs), query: q, body: chunk,
		ctype: "application/octet-stream", auth: true})
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, err
	}
	return out.NextOffset, nil
}

// PutArtifact uploads one screenshot (raw body, 204). A single attempt: the
// caller treats a failure as a skipped file, never as a failed step. The name
// must already be valid (letters, digits, dot, dash, underscore).
func (c *Client) PutArtifact(ctx context.Context, stepID int64, attempt int, name string, body []byte) error {
	_, _, err := c.do(ctx, req{method: "PUT", path: stepPath(stepID, protocol.SuffixArtifacts+"/"+url.PathEscape(name)), query: attemptQuery(attempt),
		body: body, ctype: "application/octet-stream", auth: true})
	return err
}

// Result reports the outcome (retried; a repeat is accepted by the server).
func (c *Client) Result(ctx context.Context, stepID int64, attempt int, rq protocol.ResultRequest) error {
	return c.json(ctx, req{method: "POST", path: stepPath(stepID, protocol.SuffixResult), query: attemptQuery(attempt), auth: true, retry: true}, rq, nil)
}

// Healthz measures the round trip to the public health endpoint.
func (c *Client) Healthz(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	_, _, err := c.do(ctx, req{method: "GET", path: "/healthz"})
	return time.Since(start), err
}
