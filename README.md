# iconfigly-sdk-go

Zero-dependency, idiomatic Go SDK for **iconfigly** — load atomic runtime configuration bundles into a lock-free `atomic.Pointer[RuntimeBundle]`, poll with conditional HTTP `ETag` (`304 Not Modified`), and report jittered instance heartbeats with graceful deregistration.

---

## Features

- **100% Standard Library**: Zero external dependencies in `go.mod` (`net/http`, `sync/atomic`, `context`, `encoding/json`, `math/rand/v2`).
- **Lock-Free Atomic Reads**: Stores the active `*RuntimeBundle` inside `atomic.Pointer` so hot-path reads (`GetString`, `GetInt`, `GetBool`) incur zero mutex contention.
- **Conditional ETag Caching**: Uses `If-None-Match` so steady-state polls receive `304 Not Modified` without reloading secrets or allocating new bundles.
- **Uniform ±15% Jitter**: Spreads heartbeat and poll timers across restarted microservice fleets to prevent thundering-herd spikes.
- **Context-Aware Lifecycle**: Background loop cancels cleanly on `Close(ctx)` and sends `POST /api/v1/telemetry/deregister`.

---

## Requirements

- **Go**: `1.27.2+` (module `github.com/PathumSandeepa/iconfigly-sdk-go`)

---

## Installation

```bash
go get github.com/PathumSandeepa/iconfigly-sdk-go@latest
```

---

## Quick Start

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	iconfigly "github.com/PathumSandeepa/iconfigly-sdk-go"
)

func main() {
	ctx := context.Background()

	client, err := iconfigly.NewClient(ctx, iconfigly.Options{
		APIURL:            "http://localhost:8080",
		Token:             os.Getenv("ICONFIGLY_TOKEN"),
		Project:           "core-banking",
		Service:           "payment-service",
		Environment:       "uat",
		DeploymentVersion: "2.8.4",
		ResolveSecrets:    true,
		PollInterval:      30 * time.Second,
		HeartbeatInterval: 30 * time.Second,
		OnUpdate: func(oldBundle, newBundle *iconfigly.RuntimeBundle) {
			log.Printf("runtime bundle updated: %s -> %s", oldBundle.ETag, newBundle.ETag)
		},
		OnError: func(err error) {
			log.Printf("iconfigly sdk error: %v", err)
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Close(shutdownCtx)
	}()

	logLevel := client.GetString("LOG_LEVEL", "info")
	retries := client.GetInt("PAYMENT_RETRY_COUNT", 3)
	enabled := client.GetBool("ENABLE_INSTANT_REFUNDS", false)
	dbMeta := client.GetResourceMetadata("payments-db")
	dbPassword := client.GetSecret("DB_PASSWORD")

	fmt.Println(logLevel, retries, enabled, dbMeta["host"], len(dbPassword) > 0)
}
```

---

## API Overview

### `Options`

| Field | Required | Default | Description |
| :--- | :--- | :--- | :--- |
| `APIURL` | Yes | — | iconfigly API base URL |
| `Token` | Yes | — | Personal Access Token (`icfg_pat_...`) |
| `Project` | Yes | — | Project slug |
| `Service` | Yes | — | Service slug |
| `Environment` | Yes | — | Environment slug (`dev`, `qa`, `uat`, `prod`) |
| `InstanceID` | No | `<hostname>-<hex8>` | Unique instance identifier |
| `Hostname` | No | `os.Hostname()` | Reported hostname |
| `ClientVersion` | No | `1.0.0` | Reported SDK version |
| `DeploymentVersion` | No | `""` | Application version / Git SHA |
| `ResolveSecrets` | No | `false` | Request resolved OpenBao KV v2 secrets |
| `PollInterval` | No | `30s` | Conditional bundle poll interval |
| `HeartbeatInterval` | No | `30s` | Heartbeat interval (±15% jitter) |
| `RequestTimeout` | No | `5s` | Per-request HTTP timeout |
| `HTTPClient` | No | default client | Custom `*http.Client` |
| `DisableBackgroundLoop` | No | `false` | Disable automatic heartbeat/poll goroutine |
| `OnUpdate` | No | `nil` | Callback fired after bundle swap |
| `OnError` | No | `nil` | Callback fired on background errors |

### Methods

- `NewClient(ctx, opts)` — Validates options, loads the initial bundle, sends the initial heartbeat, and starts the background loop.
- `Refresh(ctx)` — Performs a conditional `If-None-Match` bundle fetch and swaps the atomic snapshot if modified.
- `GetString(key, fallback...)`, `GetInt(key, fallback)`, `GetBool(key, fallback)` — Lock-free typed lookups over `FlatEnv` / `Configs`.
- `GetSecret(key)` — Returns a resolved secret value from the active snapshot.
- `GetResourceMetadata(slug)` — Returns a cloned map of bound resource metadata.
- `ETag()`, `VersionVector()` — Returns snapshot ETag and cloned `VersionVector`.
- `Close(ctx)` — Cancels the background loop, waits for exit, and deregisters the instance.

---

## Testing

```bash
go vet ./...
go test -race ./...
```

Or run inside Docker from `iconfigly-infra`:

```bash
docker compose --profile tools run --rm sdk-test
```

---

## Repository Structure

```text
bundle.go                    # RuntimeBundle, VersionVector & ETag conditional fetch
client.go                    # Client, Options, atomic.Pointer getters & Close
heartbeat.go                 # Jittered heartbeat loop & deregister payload
client_test.go               # httptest & concurrency unit tests
.github/workflows/release.yml
```

---

## License

MIT License.
