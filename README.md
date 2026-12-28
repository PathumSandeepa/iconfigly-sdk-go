<div align="center">

# iconfigly-sdk-go

**Zero-dependency idiomatic Go SDK for iconfigly with lock-free atomic bundle snapshots and ETag polling.**

[![Release](https://img.shields.io/badge/release-v1.0.2-A7F175?style=flat-square&labelColor=0e1318)](https://github.com/PathumSandeepa/iconfigly-sdk-go/releases)
[![Go](https://img.shields.io/badge/Go-1.27.2-00ADD8?style=flat-square&logo=go&logoColor=white&labelColor=0e1318)](https://go.dev/)
[![Dependencies](https://img.shields.io/badge/external_deps-0-A7F175?style=flat-square&labelColor=0e1318)](#what-it-does)
[![License: MIT](https://img.shields.io/badge/license-MIT-white?style=flat-square&labelColor=0e1318)](https://opensource.org/licenses/MIT)

[Live Docs](https://pathumsandeepa.github.io/iconfigly-docs/docs#polyglot-sdks) | [Backend API](https://github.com/PathumSandeepa/iconfigly-api) | [Releases](https://github.com/PathumSandeepa/iconfigly-sdk-go/releases)

</div>

---

## What It Does

`iconfigly-sdk-go` embeds **iconfigly** runtime configuration and fleet telemetry into Go services with zero external dependencies in `go.mod`.

- **Loads the full runtime bundle on startup**: `NewClient` fetches config items, bound resource metadata, and (optionally) resolved OpenBao secrets in one HTTP call before returning the client.
- **Serves lock-free concurrent reads**: Stores the active `*RuntimeBundle` inside an `atomic.Pointer` so HTTP handlers calling `GetString`, `GetInt`, `GetBool`, `GetSecret`, or `GetResourceMetadata` never block on a mutex.
- **Swaps snapshots safely on update**: Polls with `If-None-Match` ETags so unchanged bundles return `304 Not Modified` with zero allocations. When a new version arrives, the pointer swaps atomically and triggers your optional `OnUpdate` callback.
- **Reports live instance heartbeats**: Runs a background goroutine with +/-15% uniform jitter to report active config, resource, and secret versions to `iconfigly-api` and immediately refreshes if the API reports `reload_required`.
- **Deregisters cleanly on shutdown**: `Close(ctx)` cancels the background goroutine, waits for it to exit, and calls `POST /api/v1/telemetry/deregister` so shutting-down pods or processes are not flagged as drifted.
- **100% standard library**: Uses only `net/http`, `sync/atomic`, `context`, `encoding/json`, and `math/rand/v2`.

---

## Installation

```bash
go get github.com/PathumSandeepa/iconfigly-sdk-go@latest
```

Requires **Go `1.27.2+`**.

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
			log.Printf("bundle updated: %s -> %s", oldBundle.ETag, newBundle.ETag)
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

## Options & Methods

| Field | Required | Default | Description |
| :--- | :---: | :--- | :--- |
| `APIURL` | **Yes** | (none) | iconfigly API base URL |
| `Token` | **Yes** | (none) | Personal Access Token (`icfg_pat_...`) |
| `Project` | **Yes** | (none) | Project slug |
| `Service` | **Yes** | (none) | Service slug |
| `Environment` | **Yes** | (none) | Environment slug (`dev`, `qa`, `uat`, `prod`) |
| `InstanceID` | No | `<hostname>-<hex8>` | Unique instance identifier |
| `Hostname` | No | `os.Hostname()` | Reported hostname |
| `ClientVersion` | No | `1.0.0` | Reported SDK version |
| `DeploymentVersion` | No | `""` | Application version / Git SHA |
| `ResolveSecrets` | No | `false` | Resolve OpenBao KV v2 secrets |
| `PollInterval` | No | `30s` | Conditional bundle poll interval |
| `HeartbeatInterval` | No | `30s` | Heartbeat interval (+/-15% jitter) |
| `RequestTimeout` | No | `5s` | Per-request timeout |
| `HTTPClient` | No | default client | Custom `*http.Client` |
| `DisableBackgroundLoop` | No | `false` | Disable background goroutine |
| `OnUpdate` / `OnError` | No | `nil` | Bundle swap & background error callbacks |

---

## Testing & Verification

```bash
go vet ./...
go test -race ./...
```

Via Docker Compose (from `iconfigly-infra`):

```bash
docker compose --profile tools run --rm sdk-test
```

---

## Repository Structure

```text
bundle.go                     # RuntimeBundle, VersionVector & ETag fetch
client.go                     # Client, Options, atomic.Pointer getters & Close
heartbeat.go                  # Jittered heartbeat loop & deregister payload
client_test.go                # httptest & concurrency tests
.github/workflows/release.yml # CI vet/race tests & GitHub Release workflow
```

---

## Ecosystem

| Repository | Role |
| :--- | :--- |
| [**iconfigly-sdk-go**](https://github.com/PathumSandeepa/iconfigly-sdk-go) | Zero-dependency Go SDK (this repo) |
| [iconfigly-sdk-js](https://github.com/PathumSandeepa/iconfigly-sdk-js) | Zero-dependency Node.js / TypeScript SDK (`@iconfigly/sdk`) |
| [iconfigly-sdk-ja](https://github.com/PathumSandeepa/iconfigly-sdk-ja) | Java 21 client & Spring Boot 3.4 Starter SDK |
| [iconfigly-cli](https://github.com/PathumSandeepa/iconfigly-cli) | Cross-platform Go CLI (`iconfigly run` zero-disk injection) |
| [iconfigly-api](https://github.com/PathumSandeepa/iconfigly-api) | Go 1.27 modular monolith control-plane API |
| [iconfigly-web](https://github.com/PathumSandeepa/iconfigly-web) | Next.js 16 web console |
| [iconfigly-infra](https://github.com/PathumSandeepa/iconfigly-infra) | Docker Compose stack & tool runners |
| [iconfigly-docs](https://github.com/PathumSandeepa/iconfigly-docs) | Marketing site, docs & engineering blueprints |
| [iconfigly-operator](https://github.com/PathumSandeepa/iconfigly-operator) | Kubernetes Operator for `ServiceConfigBinding` CRDs |

---

## License

MIT License.
