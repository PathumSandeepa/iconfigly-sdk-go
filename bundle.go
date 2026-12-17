package iconfigly

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type VersionVector struct {
	ConfigVersion    int            `json:"config_version"`
	ResourceVersions map[string]int `json:"resource_versions"`
	SecretVersions   map[string]int `json:"secret_versions"`
}

type RuntimeBundle struct {
	ServiceID       string                    `json:"service_id"`
	EnvironmentID   string                    `json:"environment_id"`
	ProjectSlug     string                    `json:"project_slug"`
	ServiceSlug     string                    `json:"service_slug"`
	EnvironmentSlug string                    `json:"environment_slug"`
	ETag            string                    `json:"etag"`
	VersionVector   VersionVector             `json:"version_vector"`
	Configs         map[string]string         `json:"configs"`
	Resources       map[string]map[string]any `json:"resources"`
	Secrets         map[string]string         `json:"secrets"`
	FlatEnv         map[string]string         `json:"flat_env"`
	GeneratedAt     time.Time                 `json:"generated_at"`
}

type APIError struct {
	StatusCode int               `json:"status"`
	Title      string            `json:"title"`
	Detail     string            `json:"detail"`
	Fields     map[string]string `json:"errors,omitempty"`
}

func (e *APIError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("iconfigly API error %d (%s): %s", e.StatusCode, e.Title, e.Detail)
	}
	if e.Title != "" {
		return fmt.Sprintf("iconfigly API error %d (%s)", e.StatusCode, e.Title)
	}
	return fmt.Sprintf("iconfigly API error %d", e.StatusCode)
}

func (c *Client) fetchBundle(ctx context.Context, currentETag string) (*RuntimeBundle, bool, error) {
	reqCtx, cancel := c.withRequestTimeout(ctx)
	defer cancel()

	q := url.Values{}
	q.Set("project", c.opts.Project)
	q.Set("service", c.opts.Service)
	q.Set("env", c.opts.Environment)
	if c.opts.ResolveSecrets {
		q.Set("resolve_secrets", "true")
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.baseURL+"/api/v1/runtime/bundle?"+q.Encode(), nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.Token)
	req.Header.Set("Accept", "application/json")
	if trimmedETag := strings.TrimSpace(currentETag); trimmedETag != "" {
		if !strings.HasPrefix(trimmedETag, "\"") {
			trimmedETag = "\"" + trimmedETag + "\""
		}
		req.Header.Set("If-None-Match", trimmedETag)
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotModified {
		return nil, true, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, false, parseAPIError(res)
	}

	var envelope struct {
		Data *RuntimeBundle `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&envelope); err != nil {
		return nil, false, fmt.Errorf("decode runtime bundle: %w", err)
	}
	if envelope.Data == nil || envelope.Data.ETag == "" {
		return nil, false, fmt.Errorf("invalid runtime bundle response from API")
	}

	normalizeBundleMaps(envelope.Data)
	return envelope.Data, false, nil
}

func normalizeBundleMaps(b *RuntimeBundle) {
	if b.VersionVector.ResourceVersions == nil {
		b.VersionVector.ResourceVersions = make(map[string]int)
	}
	if b.VersionVector.SecretVersions == nil {
		b.VersionVector.SecretVersions = make(map[string]int)
	}
	if b.Configs == nil {
		b.Configs = make(map[string]string)
	}
	if b.Resources == nil {
		b.Resources = make(map[string]map[string]any)
	}
	if b.Secrets == nil {
		b.Secrets = make(map[string]string)
	}
	if b.FlatEnv == nil {
		b.FlatEnv = make(map[string]string)
	}
}

func parseAPIError(res *http.Response) error {
	raw, err := io.ReadAll(res.Body)
	if err != nil || len(raw) == 0 {
		return &APIError{
			StatusCode: res.StatusCode,
			Title:      http.StatusText(res.StatusCode),
		}
	}

	var apiErr APIError
	if jsonErr := json.Unmarshal(raw, &apiErr); jsonErr == nil && (apiErr.Title != "" || apiErr.Detail != "") {
		if apiErr.StatusCode == 0 {
			apiErr.StatusCode = res.StatusCode
		}
		return &apiErr
	}

	return &APIError{
		StatusCode: res.StatusCode,
		Title:      http.StatusText(res.StatusCode),
		Detail:     strings.TrimSpace(string(raw)),
	}
}
