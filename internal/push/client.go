package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// RequestTimeout bounds each request to the companion.
const RequestTimeout = 30 * time.Second

// errStale is a 409 from the companion: something the push took for held (a file, a part) is not
// there. The push asks what is held and sends again.
var errStale = errors.New("the companion is missing something the last push sent")

type client struct {
	base  string
	token string
	http  *http.Client
}

func newClient(cfg Config, hc *http.Client) *client {
	if hc == nil {
		hc = &http.Client{Timeout: RequestTimeout}
	}
	return &client{base: cfg.URL, token: cfg.Token, http: hc}
}

func (c *client) do(ctx context.Context, method, path, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "halcyon-push")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s unreachable: %w", hostOf(c.base), err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == http.StatusOK {
		return out, nil
	}
	var e struct {
		Error string `json:"error"`
	}
	json.Unmarshal(out, &e)
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("the companion refused the push token (HTTP %d): the Worker's PUSH_TOKEN must be the token in .halcyon/secrets.json", res.StatusCode)
	case res.StatusCode == http.StatusConflict:
		return nil, fmt.Errorf("%w: %s", errStale, e.Error)
	case e.Error != "":
		return nil, fmt.Errorf("the companion answered HTTP %d to %s %s: %s", res.StatusCode, method, pathOnly(path), e.Error)
	}
	return nil, fmt.Errorf("the companion answered HTTP %d to %s %s", res.StatusCode, method, pathOnly(path))
}

func (c *client) put(ctx context.Context, path, contentType string, body []byte) error {
	_, err := c.do(ctx, http.MethodPut, path, contentType, body)
	return err
}

// held is what the companion already stores.
type held struct {
	Files []string `json:"files"`
	Parts []string `json:"parts"`
}

func (c *client) held(ctx context.Context) (*held, error) {
	b, err := c.do(ctx, http.MethodGet, "/api/push/held", "", nil)
	if err != nil {
		return nil, err
	}
	var h held
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, fmt.Errorf("the companion's list of what it holds: %w", err)
	}
	return &h, nil
}

func hostOf(base string) string {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Host
	}
	return base
}

func pathOnly(p string) string {
	if u, err := url.Parse(p); err == nil {
		return u.Path
	}
	return p
}
