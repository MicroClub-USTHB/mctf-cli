// Package ctfd is a thin, typed wrapper around the CTFd REST API.
//
// Scope is intentionally narrow: just the endpoints needed by
// `mctf platform sync` (challenges, flags, tags, hints). File upload
// and team/user APIs are not in v0; they ship as follow-ups.
package ctfd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// uploadTimeout bounds one asset upload (assets may reach 100 MB).
const uploadTimeout = 15 * time.Minute

// Client talks to a CTFd instance over HTTPS using a bearer token.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New returns a Client with sensible defaults (15s timeout, real HTTP).
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

// Challenge is the CTFd-side challenge view, mapped to our needs.
type Challenge struct {
	ID          int    `json:"id,omitempty"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Type        string `json:"type"` // "standard" | "dynamic"
	State       string `json:"state,omitempty"`
	Value       *int   `json:"value,omitempty"`

	// Dynamic-scoring fields. Only set when Type == "dynamic".
	Initial *int `json:"initial,omitempty"`
	Decay   *int `json:"decay,omitempty"`
	Minimum *int `json:"minimum,omitempty"`

	// Always sent, so an update can clear it.
	ConnectionInfo string `json:"connection_info"`
}

// Flag is one CTFd flag (always type "static" for v0).
type Flag struct {
	ID          int    `json:"id,omitempty"`
	ChallengeID int    `json:"challenge_id,omitempty"`
	Type        string `json:"type"` // "static"
	Content     string `json:"content"`
	// Data is "case_insensitive" to ignore case. CTFd compares every
	// other value, including "", case-sensitively. The instancer stores
	// the owning team and instance here.
	Data string `json:"data,omitempty"`
}

const (
	flagCaseSensitive   = "case_sensitive"
	flagCaseInsensitive = "case_insensitive"
)

// Tag is one CTFd tag.
type Tag struct {
	ID          int    `json:"id,omitempty"`
	ChallengeID int    `json:"challenge_id,omitempty"`
	Value       string `json:"value"`
}

// File is one CTFd-side file attachment. CTFd stores files at
// "uploads/<location-hash>/<basename>" and exposes the content digest
// separately as sha1sum; we match local-vs-remote by Basename, then by
// content via SHA1.
type File struct {
	ID          int    `json:"id,omitempty"`
	Type        string `json:"type"`               // "challenge"
	Location    string `json:"location,omitempty"` // server-set
	SHA1        string `json:"sha1sum,omitempty"`  // content digest, server-set
	ChallengeID int    `json:"challenge_id,omitempty"`
}

// Basename returns the filename portion of File.Location, used as the
// stable identity for diffing against local assets/.
func (f File) Basename() string {
	if i := strings.LastIndex(f.Location, "/"); i >= 0 {
		return f.Location[i+1:]
	}
	return f.Location
}

// Hint is one cost-tiered CTFd hint.
type Hint struct {
	ID          int    `json:"id,omitempty"`
	ChallengeID int    `json:"challenge_id,omitempty"`
	Title       string `json:"title,omitempty"`
	Content     string `json:"content"`
	Cost        int    `json:"cost"`
}

// envelope is CTFd's standard response wrapper.
type envelope[T any] struct {
	Success bool   `json:"success"`
	Data    T      `json:"data"`
	Errors  any    `json:"errors,omitempty"`
	Message string `json:"message,omitempty"`
}

// ListChallenges returns every challenge visible to the token (admin view).
func (c *Client) ListChallenges(ctx context.Context) ([]Challenge, error) {
	var env envelope[[]Challenge]
	if err := c.do(ctx, "GET", "/api/v1/challenges?view=admin", nil, &env); err != nil {
		return nil, err
	}
	return env.Data, nil
}

// GetChallenge fetches one challenge by id.
func (c *Client) GetChallenge(ctx context.Context, id int) (*Challenge, error) {
	var env envelope[Challenge]
	if err := c.do(ctx, "GET", fmt.Sprintf("/api/v1/challenges/%d", id), nil, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// CreateChallenge creates a challenge and returns it with the assigned id.
func (c *Client) CreateChallenge(ctx context.Context, in Challenge) (*Challenge, error) {
	var env envelope[Challenge]
	if err := c.do(ctx, "POST", "/api/v1/challenges", in, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// UpdateChallenge PATCHes the named fields onto an existing challenge.
func (c *Client) UpdateChallenge(ctx context.Context, id int, in Challenge) (*Challenge, error) {
	var env envelope[Challenge]
	if err := c.do(ctx, "PATCH", fmt.Sprintf("/api/v1/challenges/%d", id), in, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// DeleteChallenge removes a challenge by ID. CTFd cascades the delete to
// the challenge's flags, tags, hints, and files.
func (c *Client) DeleteChallenge(ctx context.Context, id int) error {
	return c.do(ctx, "DELETE", fmt.Sprintf("/api/v1/challenges/%d", id), nil, nil)
}

// ListFlags returns flags currently attached to a challenge.
func (c *Client) ListFlags(ctx context.Context, challengeID int) ([]Flag, error) {
	var env envelope[[]Flag]
	if err := c.do(ctx, "GET", fmt.Sprintf("/api/v1/challenges/%d/flags", challengeID), nil, &env); err != nil {
		return nil, err
	}
	return env.Data, nil
}

// AddFlag creates a flag attached to challengeID.
func (c *Client) AddFlag(ctx context.Context, challengeID int, content string, caseSensitive bool) (*Flag, error) {
	in := Flag{
		ChallengeID: challengeID,
		Type:        "static",
		Content:     content,
	}
	in.Data = flagCaseInsensitive
	if caseSensitive {
		in.Data = flagCaseSensitive
	}
	var env envelope[Flag]
	if err := c.do(ctx, "POST", "/api/v1/flags", in, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// DeleteFlag removes a flag by id.
func (c *Client) DeleteFlag(ctx context.Context, flagID int) error {
	return c.do(ctx, "DELETE", fmt.Sprintf("/api/v1/flags/%d", flagID), nil, nil)
}

// ListTags returns tags attached to a challenge.
func (c *Client) ListTags(ctx context.Context, challengeID int) ([]Tag, error) {
	var env envelope[[]Tag]
	if err := c.do(ctx, "GET", fmt.Sprintf("/api/v1/challenges/%d/tags", challengeID), nil, &env); err != nil {
		return nil, err
	}
	return env.Data, nil
}

// AddTag creates a tag attached to challengeID.
func (c *Client) AddTag(ctx context.Context, challengeID int, value string) (*Tag, error) {
	var env envelope[Tag]
	if err := c.do(ctx, "POST", "/api/v1/tags", Tag{ChallengeID: challengeID, Value: value}, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// DeleteTag removes a tag by id.
func (c *Client) DeleteTag(ctx context.Context, tagID int) error {
	return c.do(ctx, "DELETE", fmt.Sprintf("/api/v1/tags/%d", tagID), nil, nil)
}

// ListHints returns hints attached to a challenge.
func (c *Client) ListHints(ctx context.Context, challengeID int) ([]Hint, error) {
	var env envelope[[]Hint]
	if err := c.do(ctx, "GET", fmt.Sprintf("/api/v1/challenges/%d/hints", challengeID), nil, &env); err != nil {
		return nil, err
	}
	return env.Data, nil
}

// AddHint creates a hint attached to challengeID.
func (c *Client) AddHint(ctx context.Context, challengeID, cost int, content string) (*Hint, error) {
	in := Hint{ChallengeID: challengeID, Content: content, Cost: cost}
	var env envelope[Hint]
	if err := c.do(ctx, "POST", "/api/v1/hints", in, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

// DeleteHint removes a hint by id.
func (c *Client) DeleteHint(ctx context.Context, hintID int) error {
	return c.do(ctx, "DELETE", fmt.Sprintf("/api/v1/hints/%d", hintID), nil, nil)
}

// ListFiles returns files attached to a challenge.
//
// It reads GET /api/v1/challenges/{id}/files: the global /api/v1/files
// listing carries no challenge_id, so it cannot be filtered per challenge.
func (c *Client) ListFiles(ctx context.Context, challengeID int) ([]File, error) {
	var env envelope[[]File]
	if err := c.do(ctx, "GET", fmt.Sprintf("/api/v1/challenges/%d/files", challengeID), nil, &env); err != nil {
		return nil, err
	}
	for i := range env.Data {
		env.Data[i].ChallengeID = challengeID
	}
	return env.Data, nil
}

// UploadFile attaches a single file to challengeID. content is read
// and streamed into a multipart body; CTFd takes care of hashing and
// dedup on its side.
//
// CTFd's POST /api/v1/files returns an array under data (because the
// API supports batch uploads); we always send one file and unwrap.
func (c *Client) UploadFile(ctx context.Context, challengeID int, name string, content io.Reader) (*File, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("challenge_id", strconv.Itoa(challengeID)); err != nil {
		return nil, err
	}
	if err := mw.WriteField("type", "challenge"); err != nil {
		return nil, err
	}
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, content); err != nil {
		return nil, fmt.Errorf("copy file body: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	url := c.BaseURL + "/api/v1/files"
	req, err := http.NewRequestWithContext(ctx, "POST", url, &body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Token "+c.Token)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	// The client timeout covers sending the body, which is far too short
	// for a large handout on a slow uplink.
	hc := *c.HTTP
	hc.Timeout = uploadTimeout
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST /api/v1/files: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, &APIError{Status: resp.StatusCode, Method: "POST", Path: "/api/v1/files", Body: string(respBody)}
	}
	var env envelope[[]File]
	if err := json.Unmarshal(respBody, &env); err != nil {
		return nil, fmt.Errorf("decode upload response: %w (body: %s)", err, truncateForError(respBody))
	}
	if !envelopeOK(respBody) {
		return nil, &APIError{Status: resp.StatusCode, Method: "POST", Path: "/api/v1/files", Body: string(respBody)}
	}
	if len(env.Data) == 0 {
		return nil, fmt.Errorf("upload returned no file: %s", truncateForError(respBody))
	}
	out := env.Data[0]
	return &out, nil
}

// DeleteFile removes a file by id.
func (c *Client) DeleteFile(ctx context.Context, fileID int) error {
	return c.do(ctx, "DELETE", fmt.Sprintf("/api/v1/files/%d", fileID), nil, nil)
}

// ConfigEntry is one CTFd global-config key/value pair.
type ConfigEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// SetConfig PATCHes a single config key to value via /api/v1/configs/<key>.
//
// CTFd's config API uses string values for everything (numeric values
// are stored as their string representation); callers convert
// before/after as needed.
func (c *Client) SetConfig(ctx context.Context, key, value string) error {
	body := map[string]string{"value": value}
	return c.do(ctx, "PATCH", "/api/v1/configs/"+key, body, nil)
}

// EventConfig defines event-level metadata pushed to CTFd configs.
type EventConfig struct {
	Name        string
	Description string
	StartAt     string
	EndAt       string
}

// Configure pushes event-level settings (ctf_name, ctf_description, start, end)
// to CTFd's /api/v1/configs. Non-empty fields are updated sequentially.
func (c *Client) Configure(ctx context.Context, cfg EventConfig) error {
	if cfg.Name != "" {
		if err := c.SetConfig(ctx, "ctf_name", cfg.Name); err != nil {
			return fmt.Errorf("set ctf_name: %w", err)
		}
	}
	if cfg.Description != "" {
		if err := c.SetConfig(ctx, "ctf_description", cfg.Description); err != nil {
			return fmt.Errorf("set ctf_description: %w", err)
		}
	}
	if cfg.StartAt != "" {
		ts, err := unixSeconds(cfg.StartAt)
		if err != nil {
			return fmt.Errorf("set start: %w", err)
		}
		if err := c.SetConfig(ctx, "start", ts); err != nil {
			return fmt.Errorf("set start: %w", err)
		}
	}
	if cfg.EndAt != "" {
		ts, err := unixSeconds(cfg.EndAt)
		if err != nil {
			return fmt.Errorf("set end: %w", err)
		}
		if err := c.SetConfig(ctx, "end", ts); err != nil {
			return fmt.Errorf("set end: %w", err)
		}
	}
	return nil
}

// unixSeconds converts an RFC 3339 time to the Unix-seconds string CTFd
// stores in its start/end configs. CTFd calls int() on those values on
// every request, so anything else makes its whole API answer 500.
func unixSeconds(rfc3339 string) (string, error) {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return "", fmt.Errorf("%q is not an RFC 3339 time: %w", rfc3339, err)
	}
	return strconv.FormatInt(t.Unix(), 10), nil
}

// GetConfig fetches a single config key.
func (c *Client) GetConfig(ctx context.Context, key string) (string, error) {
	var env envelope[ConfigEntry]
	if err := c.do(ctx, "GET", "/api/v1/configs/"+key, nil, &env); err != nil {
		return "", err
	}
	return env.Data.Value, nil
}

// envelopeOK reports whether the CTFd response had success=true.
func envelopeOK(body []byte) bool {
	var sc struct {
		Success *bool `json:"success"`
	}
	if err := json.Unmarshal(body, &sc); err != nil {
		return false
	}
	return sc.Success == nil || *sc.Success
}

// do performs one HTTP round-trip and decodes the JSON response into out
// (which can be nil for endpoints that return no body of interest).
func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	url := c.BaseURL + path
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Token "+c.Token)
	}
	// CTFd only accepts token auth on requests that declare a JSON body:
	// without this header even a GET is treated as a browser request and
	// redirected (302) to the HTML login page.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return &APIError{
			Status: resp.StatusCode,
			Method: method,
			Path:   path,
			Body:   string(respBody),
		}
	}
	if out == nil || len(respBody) == 0 {
		return nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w (body: %s)", method, path, err, truncateForError(respBody))
	}
	// CTFd sets success=false on logical errors with 200; surface those.
	type successCheck struct {
		Success *bool `json:"success"`
	}
	var sc successCheck
	if err := json.Unmarshal(respBody, &sc); err == nil && sc.Success != nil && !*sc.Success {
		return &APIError{Status: resp.StatusCode, Method: method, Path: path, Body: string(respBody)}
	}
	return nil
}

func truncateForError(b []byte) string {
	const max = 256
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + "...(truncated)"
}

// APIError is returned when CTFd responds with a non-2xx status or
// success=false.
type APIError struct {
	Status int
	Method string
	Path   string
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ctfd %s %s: status %d, body: %s",
		e.Method, e.Path, e.Status, truncateForError([]byte(e.Body)))
}
