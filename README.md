<div align="center">

# iconfigly-sdk-go

**Zero-dependency idiomatic Go SDK for iconfigly with lock-free atomic bundle snapshots and ETag polling.**

[![Release](https://img.shields.io/badge/release-v1.0.1-A7F175?style=flat-square&labelColor=0e1318)](https://github.com/PathumSandeepa/iconfigly-sdk-go/releases)
[![Go](https://img.shields.io/badge/Go-1.27.2-00ADD8?style=flat-square&logo=go&logoColor=white&labelColor=0e1318)](https://go.dev/)
[![Dependencies](https://img.shields.io/badge/external_deps-0-A7F175?style=flat-square&labelColor=0e1318)](#key-features)
[![License: MIT](https://img.shields.io/badge/license-MIT-white?style=flat-square&labelColor=0e1318)](https://opensource.org/licenses/MIT)

[Live Docs](https://pathumsandeepa.github.io/iconfigly-docs/docs#polyglot-sdks) &middot; [Backend API](https://github.com/PathumSandeepa/iconfigly-api) &middot; [Releases](https://github.com/PathumSandeepa/iconfigly-sdk-go/releases)

</div>

---

## Overview

`iconfigly-sdk-go` brings live configuration delivery and fleet telemetry to Go microservices with **zero external dependencies**. Active bundles are held in an `atomic.Pointer[RuntimeBundle]` for lock-free concurrent reads, polled via conditional `If-None-Match` ETags (`304 Not Modified`), and paired with ±15% jittered heartbeats and graceful deregistration.

---

## Key Features

- **100% Go Standard Library**: Zero third-party modules in `go.mod` (`net/http`, `sync/atomic`, `context`, `encoding/json`, `math/rand/v2`).
- **Lock-Free Snapshot Reads**: Hot-path calls (`GetString`, `GetInt`, `GetBool`, `GetSecret`) read directly from `atomic.Pointer[RuntimeBundle]`.
- **Conditional `ETag` Caching**: Unchanged polls return `304 Not Modified` with zero OpenBao calls and zero allocations.
- **Thundering-Herd Jitter**: Uniform ±15% randomization spreads heartbeat and poll traffic across restarted fleets.
- **Context-Aware Shutdown**: `Close(ctx)` cancels background goroutines cleanly, waits for exit, and invokes `POST /api/v1/telemetry/deregister`.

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
| `APIURL` | **Yes** | — | iconfigly API base URL |
| `Token` | **Yes** | — | Personal Access Token (`icfg_pat_...`) |
| `Project` | **Yes** | — | Project slug |
| `Service` | **Yes** | — | Service slug |
| `Environment` | **Yes** | — | Environment slug (`dev`, `qa`, `uat`, `prod`) |
| `InstanceID` | No | `<hostname>-<hex8>` | Unique instance identifier |
| `Hostname` | No | `os.Hostname()` | Reported hostname |
| `ClientVersion` | No | `1.0.0` | Reported SDK version |
| `DeploymentVersion` | No | `""` | Application version / Git SHA |
| `ResolveSecrets` | No | `false` | Resolve OpenBao KV v2 secrets |
| `PollInterval` | No | `30s` | Conditional bundle poll interval |
| `HeartbeatInterval` | No | `30s` | Heartbeat interval (±15% jitter) |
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
| [**iconfigly-sdk-go**](https://github.com/PathumSandeepa/iconfigly-sdk-go) | Zero-dependency Go SDK *(this repo)* |
| [iconfigly-sdk-js](https://github.com/PathumSandeepa/iconfigly-sdk-js) | Zero-dependency Node.js / TypeScript SDK (`@iconfigly/sdk`) |
| [iconfigly-sdk-ja](https://github.com/PathumSandeepa/iconfigly-sdk-ja) | Java 21 & Spring Boot 3.4 Starter SDK |
| [iconfigly-cli](https://github.com/PathumSandeepa/iconfigly-cli) | Cross-platform Go CLI |
| [iconfigly-api](https://github.com/PathumSandeepa/iconfigly-api) | Go 1.27 modular monolith control-plane API |
| [iconfigly-web](https://github.com/PathumSandeepa/iconfigly-web) | Next.js 16 web console |
| [iconfigly-infra](https://github.com/PathumSandeepa/iconfigly-infra) | Docker Compose stack & tool runners |
| [iconfigly-docs](https://github.com/PathumSandeepa/iconfigly-docs) | Marketing site, docs & 9-phase blueprints |
| [iconfigly-operator](https://github.com/PathumSandeepa/iconfigly-operator) | Kubernetes Operator (Phase 5) |

---

## License

MIT License.
