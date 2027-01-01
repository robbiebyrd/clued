package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxStreamErrorBody caps the body read from a stream request that failed.
const maxStreamErrorBody = 64 << 10

// Stream opens a long-lived GET of path (the SSE event stream) with the
// client's bearer, TLS and URL rules and the extra headers, and returns the
// response for the caller to read and close. Client.Timeout does not apply:
// ctx alone ends it. An exchanged token is renewed once after a 401, as for
// DoHeader. A status other than 200 is an error: 401 wraps ErrUnauthorized,
// 403 ErrForbidden, any other an *Error with the envelope's kind and
// message. As for Do, a 401 or 403 that is not the server's own also matches
// ErrForeign.
func (c *Client) Stream(ctx context.Context, path string, header http.Header) (*http.Response, error) {
	token, err := c.bearer(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := c.openStream(ctx, path, header, token)
	if err == nil && c.key != "" && resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		token, err = c.renew(ctx, token)
		if err != nil {
			return nil, err
		}
		resp, err = c.openStream(ctx, path, header, token)
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxStreamErrorBody))
	var env envelope
	msg := strings.TrimSpace(string(raw))
	kind, foreign := "http", true
	if json.Unmarshal(raw, &env) == nil && env.Error != nil {
		msg, kind = env.Error.Message, env.Error.Kind
		foreign = kind == ""
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, refusal(wrap(ErrUnauthorized, http.MethodGet, path, msg), foreign)
	case http.StatusForbidden:
		return nil, refusal(wrap(ErrForbidden, http.MethodGet, path, msg), foreign)
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return nil, &Error{Status: resp.StatusCode, Kind: kind, Message: fmt.Sprintf("GET %s: HTTP %d: %s", path, resp.StatusCode, msg)}
}

func (c *Client) openStream(ctx context.Context, path string, header http.Header, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/"+strings.TrimLeft(path, "/"), nil)
	if err != nil {
		return nil, fmt.Errorf("remote: building GET %s: %w", path, err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("User-Agent", "clued/"+Version)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote: GET %s: %w", path, err)
	}
	return resp, nil
}
