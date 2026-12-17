package iconfigly

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"
)

const jitterFraction = 0.15

type DriftReason struct {
	Dimension string `json:"dimension"`
	Key       string `json:"key"`
	Expected  int    `json:"expected"`
	Actual    int    `json:"actual"`
}

type HeartbeatPayload struct {
	Project                string         `json:"project"`
	Service                string         `json:"service"`
	Environment            string         `json:"environment"`
	InstanceID             string         `json:"instance_id"`
	Hostname               string         `json:"hostname"`
	ClientType             string         `json:"client_type"`
	ClientVersion          string         `json:"client_version"`
	DeploymentVersion      string         `json:"deployment_version,omitempty"`
	ActiveConfigVersion    int            `json:"active_config_version"`
	ActiveResourceVersions map[string]int `json:"active_resource_versions"`
	ActiveSecretVersions   map[string]int `json:"active_secret_versions"`
	BundleChecksum         string         `json:"bundle_checksum"`
}

type HeartbeatResponse struct {
	InstanceID     string        `json:"instance_id"`
	DriftStatus    string        `json:"drift_status"`
	DriftReasons   []DriftReason `json:"drift_reasons"`
	LatestETag     string        `json:"latest_etag"`
	ReloadRequired bool          `json:"reload_required"`
}

type DeregisterPayload struct {
	Project     string `json:"project"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	InstanceID  string `json:"instance_id"`
}

func computeJitteredDelay(base time.Duration, randomFloat func() float64) time.Duration {
	if base <= 0 {
		return time.Millisecond
	}
	if randomFloat == nil {
		randomFloat = rand.Float64
	}
	offset := (randomFloat()*2 - 1) * jitterFraction * float64(base)
	delay := time.Duration(float64(base) + offset)
	if delay < time.Millisecond {
		return time.Millisecond
	}
	return delay
}

func (c *Client) sendHeartbeat(ctx context.Context) (*HeartbeatResponse, error) {
	current := c.bundle.Load()
	if current == nil {
		return nil, fmt.Errorf("cannot send heartbeat before runtime bundle is loaded")
	}

	reqCtx, cancel := c.withRequestTimeout(ctx)
	defer cancel()

	payload := HeartbeatPayload{
		Project:                c.opts.Project,
		Service:                c.opts.Service,
		Environment:            c.opts.Environment,
		InstanceID:             c.opts.InstanceID,
		Hostname:               c.opts.Hostname,
		ClientType:             "SDK_GO",
		ClientVersion:          c.opts.ClientVersion,
		DeploymentVersion:      c.opts.DeploymentVersion,
		ActiveConfigVersion:    current.VersionVector.ConfigVersion,
		ActiveResourceVersions: current.VersionVector.ResourceVersions,
		ActiveSecretVersions:   current.VersionVector.SecretVersions,
		BundleChecksum:         current.ETag,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal heartbeat payload: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/api/v1/telemetry/heartbeat", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, parseAPIError(res)
	}

	var envelope struct {
		Data *HeartbeatResponse `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decode heartbeat response: %w", err)
	}
	if envelope.Data == nil {
		return nil, fmt.Errorf("invalid heartbeat response from API")
	}

	return envelope.Data, nil
}

func (c *Client) deregister(ctx context.Context) error {
	reqCtx, cancel := c.withRequestTimeout(ctx)
	defer cancel()

	payload := DeregisterPayload{
		Project:     c.opts.Project,
		Service:     c.opts.Service,
		Environment: c.opts.Environment,
		InstanceID:  c.opts.InstanceID,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal deregister payload: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/api/v1/telemetry/deregister", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.opts.Token)
	req.Header.Set("Content-Type", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return parseAPIError(res)
	}

	return nil
}

func (c *Client) runLoop(ctx context.Context) {
	defer c.wg.Done()

	lastPoll := time.Now()
	for {
		delay := computeJitteredDelay(c.opts.HeartbeatInterval, nil)
		timer := time.NewTimer(delay)

		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		current := c.bundle.Load()
		if current == nil {
			continue
		}

		shouldPoll := time.Since(lastPoll) >= c.opts.PollInterval
		resp, err := c.sendHeartbeat(ctx)
		if err != nil {
			c.reportError(err)
		} else if resp.ReloadRequired || (resp.LatestETag != "" && resp.LatestETag != current.ETag) {
			shouldPoll = true
		}

		if !shouldPoll {
			continue
		}

		lastPoll = time.Now()
		if _, err := c.Refresh(ctx); err != nil {
			c.reportError(err)
		}
	}
}

func (c *Client) reportError(err error) {
	if err == nil || c.opts.OnError == nil {
		return
	}
	c.opts.OnError(err)
}
