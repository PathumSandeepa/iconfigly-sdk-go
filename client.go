package iconfigly

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultPollInterval      = 30 * time.Second
	defaultHeartbeatInterval = 30 * time.Second
	defaultRequestTimeout    = 5 * time.Second
	defaultClientVersion     = "1.0.0"
)

type Options struct {
	APIURL                string
	Token                 string
	Project               string
	Service               string
	Environment           string
	InstanceID            string
	Hostname              string
	ClientVersion         string
	DeploymentVersion     string
	ResolveSecrets        bool
	PollInterval          time.Duration
	HeartbeatInterval     time.Duration
	RequestTimeout        time.Duration
	HTTPClient            *http.Client
	DisableBackgroundLoop bool
	OnUpdate              func(oldBundle, newBundle *RuntimeBundle)
	OnError               func(err error)
}

type Client struct {
	opts       Options
	baseURL    string
	httpClient *http.Client
	bundle     atomic.Pointer[RuntimeBundle]
	closed     atomic.Bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

func NewClient(ctx context.Context, opts Options) (*Client, error) {
	if err := validateOptions(&opts); err != nil {
		return nil, err
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: opts.RequestTimeout}
	}

	c := &Client{
		opts:       opts,
		baseURL:    strings.TrimRight(strings.TrimSpace(opts.APIURL), "/"),
		httpClient: httpClient,
	}

	initialBundle, notModified, err := c.fetchBundle(ctx, "")
	if err != nil {
		return nil, err
	}
	if notModified || initialBundle == nil {
		return nil, errors.New("unexpected empty bundle response during NewClient")
	}

	c.bundle.Store(initialBundle)

	if _, hbErr := c.sendHeartbeat(ctx); hbErr != nil {
		c.reportError(hbErr)
	}

	if !opts.DisableBackgroundLoop {
		loopCtx, cancel := context.WithCancel(context.Background())
		c.cancel = cancel
		c.wg.Add(1)
		go c.runLoop(loopCtx)
	}

	return c, nil
}

func (c *Client) Refresh(ctx context.Context) (bool, error) {
	if c.closed.Load() {
		return false, nil
	}

	current := c.bundle.Load()
	currentETag := ""
	if current != nil {
		currentETag = current.ETag
	}

	nextBundle, notModified, err := c.fetchBundle(ctx, currentETag)
	if err != nil {
		return false, err
	}
	if notModified || nextBundle == nil {
		return false, nil
	}

	c.bundle.Store(nextBundle)
	if c.opts.OnUpdate != nil {
		c.opts.OnUpdate(current, nextBundle)
	}
	return true, nil
}

func (c *Client) GetString(key string, fallback ...string) string {
	b := c.bundle.Load()
	if b != nil {
		if val, ok := b.FlatEnv[key]; ok {
			return val
		}
		if val, ok := b.Configs[key]; ok {
			return val
		}
	}
	if len(fallback) > 0 {
		return fallback[0]
	}
	return ""
}

func (c *Client) GetInt(key string, fallback int) int {
	raw := c.GetString(key)
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return parsed
}

func (c *Client) GetBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(c.GetString(key)))
	if raw == "" {
		return fallback
	}
	if raw == "true" || raw == "1" {
		return true
	}
	if raw == "false" || raw == "0" {
		return false
	}
	return fallback
}

func (c *Client) GetSecret(key string) string {
	b := c.bundle.Load()
	if b == nil {
		return ""
	}
	return b.Secrets[key]
}

func (c *Client) GetResourceMetadata(slug string) map[string]any {
	b := c.bundle.Load()
	if b == nil {
		return nil
	}
	src, ok := b.Resources[slug]
	if !ok || src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	maps.Copy(out, src)
	return out
}

func (c *Client) ETag() string {
	b := c.bundle.Load()
	if b == nil {
		return ""
	}
	return b.ETag
}

func (c *Client) VersionVector() VersionVector {
	b := c.bundle.Load()
	if b == nil {
		return VersionVector{}
	}
	return VersionVector{
		ConfigVersion:    b.VersionVector.ConfigVersion,
		ResourceVersions: maps.Clone(b.VersionVector.ResourceVersions),
		SecretVersions:   maps.Clone(b.VersionVector.SecretVersions),
	}
}

func (c *Client) Close(ctx context.Context) error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}

	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()

	if ctx == nil {
		ctx = context.Background()
	}
	return c.deregister(ctx)
}

func (c *Client) withRequestTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, c.opts.RequestTimeout)
}

func validateOptions(opts *Options) error {
	if strings.TrimSpace(opts.APIURL) == "" {
		return errors.New("APIURL is required")
	}
	if strings.TrimSpace(opts.Token) == "" {
		return errors.New("Token is required")
	}
	if strings.TrimSpace(opts.Project) == "" {
		return errors.New("Project is required")
	}
	if strings.TrimSpace(opts.Service) == "" {
		return errors.New("Service is required")
	}
	if strings.TrimSpace(opts.Environment) == "" {
		return errors.New("Environment is required")
	}

	if strings.TrimSpace(opts.Hostname) == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			opts.Hostname = host
		} else {
			opts.Hostname = "unknown"
		}
	}
	if strings.TrimSpace(opts.InstanceID) == "" {
		buf := make([]byte, 4)
		_, _ = rand.Read(buf)
		opts.InstanceID = fmt.Sprintf("%s-%s", opts.Hostname, hex.EncodeToString(buf))
	}
	if strings.TrimSpace(opts.ClientVersion) == "" {
		opts.ClientVersion = defaultClientVersion
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultHeartbeatInterval
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = defaultRequestTimeout
	}

	return nil
}
