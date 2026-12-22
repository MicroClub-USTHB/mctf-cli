package rctf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxErrorBody caps how much of a non-2xx response body is quoted in errors.
const maxErrorBody = 512

// Client communicates with the rCTF REST API.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient validates rawURL and returns an authenticated rCTF API client.
func NewClient(rawURL, token string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("platform.url is not a valid URL (want https://host or http://host)")
	}

	return &Client{
		baseURL: strings.TrimRight(rawURL, "/"),
		token:   token,
		httpClient: &http.Client{
			Timeout: 5 * time.Minute, // uploads send whole assets,
		},
	}, nil
}

// ListChallenges returns every challenge, flags included.
func (c *Client) ListChallenges(ctx context.Context) ([]Challenge, error) {
	var resp Response[[]Challenge]
	if err := c.call(ctx, http.MethodGet, "/admin/challs", nil, &resp); err != nil {
		return nil, fmt.Errorf("list challenges: %w", err)
	}
	return resp.Data, nil
}

// PutChallenge creates or updates a challenge on the rCTF instance.
func (c *Client) PutChallenge(ctx context.Context, id string, chall Challenge) (*Challenge, error) {
	var resp Response[Challenge]
	body := map[string]any{"data": chall}
	if err := c.call(ctx, http.MethodPut, "/admin/challs/"+url.PathEscape(id), body, &resp); err != nil {
		return nil, fmt.Errorf("put challenge %q: %w", id, err)
	}
	return &resp.Data, nil
}

// DeleteChallenge deletes a challenge from the rCTF instance.
func (c *Client) DeleteChallenge(ctx context.Context, id string) error {
	var resp Response[any]
	if err := c.call(ctx, http.MethodDelete, "/admin/challs/"+url.PathEscape(id), nil, &resp); err != nil {
		return fmt.Errorf("delete challenge %q: %w", id, err)
	}
	return nil
}

// FileURL returns the URL of an already uploaded file, or "" when rCTF
// does not have it.
func (c *Client) FileURL(ctx context.Context, name, sha256 string) (string, error) {
	var resp Response[[]struct {
		URL string `json:"url"`
	}]
	body := map[string]any{"uploads": []uploadQuery{{SHA256: sha256, Name: name}}}
	if err := c.call(ctx, http.MethodPost, "/admin/upload/query", body, &resp); err != nil {
		return "", fmt.Errorf("look up file %q: %w", name, err)
	}
	if len(resp.Data) == 0 {
		return "", nil
	}
	return resp.Data[0].URL, nil
}

// Upload stores a file and returns its URL.
func (c *Client) Upload(ctx context.Context, name string, content []byte) (string, error) {
	var resp Response[[]ChallengeFile]
	body := map[string]any{"files": []uploadItem{{
		Name: name,
		Data: "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(content),
	}}}
	if err := c.call(ctx, http.MethodPost, "/admin/upload", body, &resp); err != nil {
		return "", fmt.Errorf("upload file %q: %w", name, err)
	}
	if len(resp.Data) == 0 || resp.Data[0].URL == "" {
		return "", fmt.Errorf("upload file %q: rCTF returned no URL", name)
	}
	return resp.Data[0].URL, nil
}

// call sends one JSON request to an /api/v1 path.
func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode payload: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/v1"+path, body)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.do(req, out)
}

// do sends the request with authentication headers and parses the JSON response.
func (c *Client) do(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		}
		if jsonErr := json.Unmarshal(body, &errResp); jsonErr == nil && (errResp.Message != "" || errResp.Kind != "") {
			return fmt.Errorf("HTTP %d (%s): %s", resp.StatusCode, errResp.Kind, errResp.Message)
		}
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > maxErrorBody {
			snippet = snippet[:maxErrorBody] + "..."
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}

	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
