package iconfigly

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeTestBundle(etag string, cfgVer int, retryCount string, secretVal string) RuntimeBundle {
	return RuntimeBundle{
		ServiceID:       "0192e226-9f44-7f1b-a951-8728d48bb703",
		EnvironmentID:   "0192e226-9f44-7f1b-a951-8728d48bb704",
		ProjectSlug:     "core-banking",
		ServiceSlug:     "payment-service",
		EnvironmentSlug: "uat",
		ETag:            etag,
		VersionVector: VersionVector{
			ConfigVersion:    cfgVer,
			ResourceVersions: map[string]int{"payments-db": 2},
			SecretVersions:   map[string]int{"DB_PASSWORD": 1},
		},
		Configs: map[string]string{
			"LOG_LEVEL":           "info",
			"PAYMENT_RETRY_COUNT": retryCount,
			"ASYNC_ENABLED":       "true",
		},
		Resources: map[string]map[string]any{
			"payments-db": {
				"host": "postgres",
				"port": float64(5432),
			},
		},
		Secrets: map[string]string{
			"DB_PASSWORD": secretVal,
		},
		FlatEnv: map[string]string{
			"LOG_LEVEL":           "info",
			"PAYMENT_RETRY_COUNT": retryCount,
			"ASYNC_ENABLED":       "true",
			"PAYMENTS_DB_HOST":    "postgres",
			"DB_PASSWORD":         secretVal,
		},
	}
}

func TestComputeJitteredDelayBounds(t *testing.T) {
	tests := []struct {
		name string
		base time.Duration
		rand float64
		want time.Duration
	}{
		{name: "min jitter -15%", base: 10 * time.Second, rand: 0, want: 8500 * time.Millisecond},
		{name: "midpoint 0%", base: 10 * time.Second, rand: 0.5, want: 10 * time.Second},
		{name: "max jitter +15%", base: 10 * time.Second, rand: 1, want: 11500 * time.Millisecond},
		{name: "zero base clamps to 1ms", base: 0, rand: 0, want: time.Millisecond},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := computeJitteredDelay(tc.base, func() float64 { return tc.rand })
			if got != tc.want {
				t.Fatalf("computeJitteredDelay(%s, %v) = %s, want %s", tc.base, tc.rand, got, tc.want)
			}
		})
	}
}

func TestClientGettersETagCachingAndClose(t *testing.T) {
	var mu sync.Mutex
	active := makeTestBundle("sha256:v1", 14, "3", "secret-v1")
	seenIfNoneMatch := make([]string, 0)
	deregisters := make([]DeregisterPayload, 0)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer icfg_pat_go" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":401,"title":"Unauthorized","detail":"invalid PAT"}`))
			return
		}

		switch r.URL.Path {
		case "/api/v1/runtime/bundle":
			mu.Lock()
			b := active
			inm := r.Header.Get("If-None-Match")
			seenIfNoneMatch = append(seenIfNoneMatch, inm)
			mu.Unlock()

			if inm == `"`+b.ETag+`"` {
				w.Header().Set("ETag", `"`+b.ETag+`"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"`+b.ETag+`"`)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": b})

		case "/api/v1/telemetry/heartbeat":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"instance_id":"go-inst-1","drift_status":"IN_SYNC","drift_reasons":[],"latest_etag":"sha256:v1","reload_required":false}}`))

		case "/api/v1/telemetry/deregister":
			var p DeregisterPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			deregisters = append(deregisters, p)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	_, err := NewClient(ctx, Options{
		APIURL:      srv.URL,
		Token:       "bad-token",
		Project:     "core-banking",
		Service:     "payment-service",
		Environment: "uat",
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 {
		t.Fatalf("expected 401 APIError on invalid token, got %v", err)
	}

	c, err := NewClient(ctx, Options{
		APIURL:                srv.URL,
		Token:                 "icfg_pat_go",
		Project:               "core-banking",
		Service:               "payment-service",
		Environment:           "uat",
		InstanceID:            "go-inst-1",
		ResolveSecrets:        true,
		DisableBackgroundLoop: true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	stringCases := []struct {
		key      string
		fallback []string
		want     string
	}{
		{key: "LOG_LEVEL", want: "info"},
		{key: "PAYMENTS_DB_HOST", want: "postgres"},
		{key: "MISSING_KEY", fallback: []string{"default-val"}, want: "default-val"},
		{key: "MISSING_NO_FALLBACK", want: ""},
	}
	for _, tc := range stringCases {
		if got := c.GetString(tc.key, tc.fallback...); got != tc.want {
			t.Fatalf("GetString(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}

	intCases := []struct {
		key      string
		fallback int
		want     int
	}{
		{key: "PAYMENT_RETRY_COUNT", fallback: 1, want: 3},
		{key: "LOG_LEVEL", fallback: 99, want: 99},
		{key: "MISSING_INT", fallback: 42, want: 42},
	}
	for _, tc := range intCases {
		if got := c.GetInt(tc.key, tc.fallback); got != tc.want {
			t.Fatalf("GetInt(%q) = %d, want %d", tc.key, got, tc.want)
		}
	}

	boolCases := []struct {
		key      string
		fallback bool
		want     bool
	}{
		{key: "ASYNC_ENABLED", fallback: false, want: true},
		{key: "LOG_LEVEL", fallback: true, want: true},
		{key: "MISSING_BOOL", fallback: false, want: false},
	}
	for _, tc := range boolCases {
		if got := c.GetBool(tc.key, tc.fallback); got != tc.want {
			t.Fatalf("GetBool(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}

	if got := c.GetSecret("DB_PASSWORD"); got != "secret-v1" {
		t.Fatalf("GetSecret(DB_PASSWORD) = %q, want secret-v1", got)
	}

	resMeta := c.GetResourceMetadata("payments-db")
	if resMeta["host"] != "postgres" {
		t.Fatalf("unexpected resource metadata: %+v", resMeta)
	}
	resMeta["host"] = "mutated"
	if c.GetResourceMetadata("payments-db")["host"] != "postgres" {
		t.Fatal("GetResourceMetadata must return a defensive copy")
	}

	updated, err := c.Refresh(ctx)
	if err != nil || updated {
		t.Fatalf("expected 304 Not Modified on Refresh, got updated=%v err=%v", updated, err)
	}
	mu.Lock()
	if len(seenIfNoneMatch) < 2 || seenIfNoneMatch[1] != `"sha256:v1"` {
		mu.Unlock()
		t.Fatalf("expected If-None-Match \"sha256:v1\", got %+v", seenIfNoneMatch)
	}
	mu.Unlock()

	if err := c.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatalf("second Close must be idempotent: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(deregisters) != 1 || deregisters[0].InstanceID != "go-inst-1" {
		t.Fatalf("expected single deregister call for go-inst-1, got %+v", deregisters)
	}
}

func TestClientBackgroundReloadAndConcurrentReads(t *testing.T) {
	var mu sync.Mutex
	active := makeTestBundle("sha256:v1", 14, "3", "secret-v1")
	reloadSignal := atomic.Bool{}
	updateTriggered := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/runtime/bundle":
			mu.Lock()
			b := active
			mu.Unlock()
			if r.Header.Get("If-None-Match") == `"`+b.ETag+`"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": b})

		case "/api/v1/telemetry/heartbeat":
			var hb HeartbeatPayload
			_ = json.NewDecoder(r.Body).Decode(&hb)
			resp := HeartbeatResponse{
				InstanceID:     hb.InstanceID,
				DriftStatus:    "IN_SYNC",
				LatestETag:     "sha256:v1",
				ReloadRequired: false,
			}
			if reloadSignal.Load() && hb.BundleChecksum == "sha256:v1" {
				resp.DriftStatus = "DRIFTED"
				resp.LatestETag = "sha256:v2"
				resp.ReloadRequired = true
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": resp})

		case "/api/v1/telemetry/deregister":
			w.WriteHeader(http.StatusNoContent)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var updatedOldETag, updatedNewETag string
	c, err := NewClient(context.Background(), Options{
		APIURL:            srv.URL,
		Token:             "icfg_pat_go",
		Project:           "core-banking",
		Service:           "payment-service",
		Environment:       "uat",
		InstanceID:        "go-race-1",
		ResolveSecrets:    true,
		PollInterval:      10 * time.Second,
		HeartbeatInterval: 20 * time.Millisecond,
		OnUpdate: func(oldB, newB *RuntimeBundle) {
			mu.Lock()
			updatedOldETag = oldB.ETag
			updatedNewETag = newB.ETag
			mu.Unlock()
			select {
			case updateTriggered <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	stopReaders := make(chan struct{})
	var readersWG sync.WaitGroup
	for range 8 {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					_ = c.GetInt("PAYMENT_RETRY_COUNT", 0)
					_ = c.GetSecret("DB_PASSWORD")
					_ = c.ETag()
				}
			}
		}()
	}

	mu.Lock()
	active = makeTestBundle("sha256:v2", 15, "9", "secret-v2")
	mu.Unlock()
	reloadSignal.Store(true)

	select {
	case <-updateTriggered:
	case <-time.After(2 * time.Second):
		close(stopReaders)
		readersWG.Wait()
		_ = c.Close(context.Background())
		t.Fatal("timed out waiting for background OnUpdate reload")
	}

	close(stopReaders)
	readersWG.Wait()

	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if c.GetInt("PAYMENT_RETRY_COUNT", 0) != 9 || c.GetSecret("DB_PASSWORD") != "secret-v2" {
		t.Fatalf("expected atomic snapshot updated to v2, got retry=%d secret=%q", c.GetInt("PAYMENT_RETRY_COUNT", 0), c.GetSecret("DB_PASSWORD"))
	}

	mu.Lock()
	defer mu.Unlock()
	if updatedOldETag != "sha256:v1" || updatedNewETag != "sha256:v2" {
		t.Fatalf("unexpected OnUpdate ETags: old=%q new=%q", updatedOldETag, updatedNewETag)
	}
}
