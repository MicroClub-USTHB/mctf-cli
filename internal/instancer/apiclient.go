package instancer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RemoteInstance is one instance as reported by the Python instancer's admin
// API (GET /admin/api/instances). Field names match that API's JSON. Ports
// arrive as string keys because JSON object keys are always strings.
type RemoteInstance struct {
	InstanceID  string         `json:"instance_id"`
	ChallengeID string         `json:"challenge_id"`
	UserID      string         `json:"user_id"`
	Username    string         `json:"username"`
	TeamID      string         `json:"team_id"`
	TeamName    string         `json:"team_name"`
	Status      string         `json:"status"`
	Ports       map[string]int `json:"ports"`
	PublicURL   string         `json:"public_url"`
	CreatedAt   string         `json:"created_at"`
	ExpiresAt   string         `json:"expires_at"`
}

// APIClient is the control-plane client for the Python instancer's admin API.
// It authenticates with the X-Admin-Key header and is used by `mctf instance`
// when instancer.url is configured, instead of the local on-disk store.
type APIClient struct {
	baseURL  string
	adminKey string
	http     *http.Client
}

// NewAPIClient builds a client for baseURL (e.g. https://instancer.example.com)
// authenticating with adminKey.
func NewAPIClient(baseURL, adminKey string) *APIClient {
	return &APIClient{
		baseURL:  strings.TrimRight(baseURL, "/"),
		adminKey: adminKey,
		// A spawn answers once the containers run, after building the image
		// the first time.
		http: &http.Client{Timeout: 5 * time.Minute},
	}
}

// AdminSpawnRequest is the payload sent to POST /admin/api/instances/spawn.
// The instancer resolves the user's team itself.
type AdminSpawnRequest struct {
	ChallengeID string `json:"challenge_id"`
	UserID      int    `json:"user_id"`
}

// List returns every active instance known to the remote instancer.
func (c *APIClient) List(ctx context.Context) ([]RemoteInstance, error) {
	var resp struct {
		Instances []RemoteInstance `json:"instances"`
	}
	if err := c.do(ctx, http.MethodGet, "/admin/api/instances", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Instances, nil
}

// Destroy force-stops one instance by id and returns the server's message.
// A well-formed response with success=false is surfaced as an error.
func (c *APIClient) Destroy(ctx context.Context, id string) (string, error) {
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	path := "/admin/api/instances/" + url.PathEscape(id)
	if err := c.do(ctx, http.MethodDelete, path, nil, &resp); err != nil {
		return "", err
	}
	if !resp.Success {
		msg := resp.Message
		if msg == "" {
			msg = "instancer reported failure"
		}
		return "", fmt.Errorf("destroy %s: %s", id, msg)
	}
	return resp.Message, nil
}

// Spawn requests the remote instancer to spin up a new challenge instance.
func (c *APIClient) Spawn(ctx context.Context, req AdminSpawnRequest) (*RemoteInstance, error) {
	var resp struct {
		Success     bool            `json:"success"`
		Message     string          `json:"message"`
		InstanceID  string          `json:"instance_id"`
		ChallengeID string          `json:"challenge_id"`
		UserID      string          `json:"user_id"`
		Username    string          `json:"username"`
		TeamID      string          `json:"team_id"`
		TeamName    string          `json:"team_name"`
		Status      string          `json:"status"`
		Ports       map[string]int  `json:"ports"`
		PublicURL   string          `json:"public_url"`
		CreatedAt   string          `json:"created_at"`
		ExpiresAt   string          `json:"expires_at"`
		Instance    *RemoteInstance `json:"instance"`
	}
	if err := c.do(ctx, http.MethodPost, "/admin/api/instances/spawn", req, &resp); err != nil {
		return nil, err
	}
	if resp.Instance != nil {
		return resp.Instance, nil
	}
	if resp.InstanceID != "" {
		return &RemoteInstance{
			InstanceID:  resp.InstanceID,
			ChallengeID: resp.ChallengeID,
			UserID:      resp.UserID,
			Username:    resp.Username,
			TeamID:      resp.TeamID,
			TeamName:    resp.TeamName,
			Status:      resp.Status,
			Ports:       resp.Ports,
			PublicURL:   resp.PublicURL,
			CreatedAt:   resp.CreatedAt,
			ExpiresAt:   resp.ExpiresAt,
		}, nil
	}
	if resp.Message != "" {
		return nil, fmt.Errorf("spawn failed: %s", resp.Message)
	}
	return nil, fmt.Errorf("instancer returned empty spawn response")
}

// MapChallenge tells the instancer which CTFd challenge receives the
// per-team flags of its challenge id.
func (c *APIClient) MapChallenge(ctx context.Context, id string, ctfdID int) error {
	q := url.Values{"local_challenge_id": {id}, "ctfd_challenge_id": {strconv.Itoa(ctfdID)}}
	var resp struct{}
	return c.do(ctx, http.MethodPost, "/admin/api/flags/sync-challenge?"+q.Encode(), nil, &resp)
}

// Flag returns the per-team flag of an instance. The admin API has no
// per-instance flag call, so it is looked up in the full mapping. A team
// that spawns again keeps its flag, which stays recorded under its first
// instance: fall back to the owner's flag for that challenge.
func (c *APIClient) Flag(ctx context.Context, id string) (string, error) {
	var resp struct {
		Mappings []struct {
			InstanceID  string `json:"instance_id"`
			ChallengeID string `json:"local_challenge_id"`
			UserID      string `json:"user_id"`
			TeamID      string `json:"team_id"`
			FlagContent string `json:"flag_content"`
		} `json:"flag_mappings"`
	}
	if err := c.do(ctx, http.MethodGet, "/admin/api/flags", nil, &resp); err != nil {
		return "", err
	}
	for _, m := range resp.Mappings {
		if m.InstanceID == id {
			return m.FlagContent, nil
		}
	}
	instances, err := c.List(ctx)
	if err != nil {
		return "", err
	}
	for _, inst := range instances {
		if inst.InstanceID != id {
			continue
		}
		for _, m := range resp.Mappings {
			sameOwner := m.UserID == inst.UserID
			if inst.TeamID != "" {
				sameOwner = m.TeamID == inst.TeamID
			}
			if sameOwner && m.ChallengeID == inst.ChallengeID {
				return m.FlagContent, nil
			}
		}
		return "", fmt.Errorf("instance %s has no per-team flag (its challenge uses the static flag, or dynamic flags are off on the instancer)", id)
	}
	return "", fmt.Errorf("no instance with id %q on the remote instancer", id)
}

// do performs the request, sets auth headers, checks for a 2xx status, and
// decodes the JSON body into out (when non-nil).
func (c *APIClient) do(ctx context.Context, method, path string, in any, out any) error {
	if c.baseURL == "" {
		return fmt.Errorf("instancer url is not set")
	}
	if c.adminKey == "" {
		return fmt.Errorf("MCTF_INSTANCER_ADMIN_KEY is not set")
	}
	var bodyReader io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("marshal %s %s request: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Admin-Key", c.adminKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer res.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("instancer %s %s: %s", method, path, serverError(res.StatusCode, body))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s %s response: %w", method, path, err)
	}
	return nil
}

// serverError renders a readable message from a non-2xx response, preferring
// FastAPI's {"detail": ...} field, with a hint for the common auth failures.
func serverError(status int, body []byte) string {
	msg := fmt.Sprintf("HTTP %d", status)
	var parsed struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &parsed) == nil && len(parsed.Detail) > 0 {
		var s string
		if json.Unmarshal(parsed.Detail, &s) == nil && s != "" {
			msg = fmt.Sprintf("%s — %s", msg, s)
		} else {
			msg = fmt.Sprintf("%s — %s", msg, bytes.TrimSpace(parsed.Detail))
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		msg += " (check MCTF_INSTANCER_ADMIN_KEY)"
	}
	return msg
}
