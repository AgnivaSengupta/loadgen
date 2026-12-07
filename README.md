# loadgen

A fast local HTTP load generator written in Go, using only the standard library.

- **Closed model** (N virtual users loop) or **open model** (fixed arrival rate, latency measured from the *intended* start, so no coordinated omission)
- **Weighted request mix**, e.g. 70% reads / 25% writes / 5% health
- **Flows**: sequential steps, with **parallel** fan-out steps and **value extraction** (login → use token)
- **Ramp stages** for clients or req/s, **think time**, **CSV data feeds**
- **Templated** URLs, headers and bodies: `{{uuid}}`, `{{randInt 1 100}}`, `{{var.token}}`, `{{data.email}}`, …
- Latency percentiles (p50…p99.9) from an HDR-style histogram, per-request and per-flow breakdown, status codes, classified errors
- **Thresholds** with exit codes for CI, JSON report with a per-second timeline
- Built-in test server (`loadgen serve`) with injectable latency and errors
- **Interactive TUI** (`loadgen tui`): edit scenarios, watch live charts, and change load mid-run

## Install

```bash
go install ./cmd/loadgen        # puts `loadgen` on your PATH (Go's bin dir)
```

Requires Go 1.24+. Then, from any folder:

```bash
loadgen --demo                  # one terminal: TUI + built-in test server, press r to run
loadgen                         # open the TUI with a new scenario
loadgen my-test.json            # open (or create) a scenario in the TUI
```

## Quick start

```bash
loadgen serve &                                          # local target on :8080
loadgen run -u localhost:8080/health -c 50 -d 15s        # 50 concurrent clients
loadgen run -u localhost:8080/orders -X POST \
  -H 'Content-Type: application/json' \
  -b '{"id":"{{uuid}}","qty":{{randInt 1 5}}}' -r 500 -d 30s   # 500 req/s, open model

loadgen init                     # writes an example scenario.json
loadgen validate scenario.json   # checks it and prints the request mix
loadgen run scenario.json --out report.json
```

Flags override the scenario file: `loadgen run scenario.json -c 200 -d 1m`.

## Interactive TUI

```bash
loadgen examples/shop-mix.json         # edit, then press r to run ("tui" is optional)
loadgen tui new-test.json              # start a new scenario (created on first save)
loadgen run scenario.json --tui        # jump straight to the live dashboard
```

![Live dashboard](docs/tui-running.png)

**Editor.** It has three panels: run settings, requests and flows.
- Settings edit inline. `enter` edits a value and toggles flip with `enter` or `←→`.
- Requests and flows open a form with a live preview: the rendered example URL for a request, or the step-by-step plan for a flow.
- `+`/`-` changes an item's weight while showing each item's share of traffic, which is the quickest way to tune the request mix.
- Complex fields use compact one-line formats:

| Field | Format |
|---|---|
| Stages | `10s:50, 30s:50, 5s:0` |
| Thresholds | `p95<200ms p99<500ms errors<1% rps>100` |
| Headers | `Content-Type: application/json \| Authorization: Bearer {{var.token}}` |
| Flow steps | `login{token=$.access_token} > [cart, recs] ~200ms > checkout` |

**Live dashboard.** It shows stat cards with sparklines, braille charts of throughput (with errors) and latency (p50, p95, p99), a per-endpoint table, status codes and errors. You can change the load while it runs:

| Key | Action |
|---|---|
| `↑` / `↓` | ±1 client (closed model) or ±10 req/s (open model) |
| `+` / `-` | ±10% |
| `p` | pause or resume |
| `q` | stop gracefully and show results |

**Results.** It shows pass or fail for each threshold, the full timeline, and per-request percentiles. `s` saves the JSON report, `r` runs again, and `e` goes back to the editor.

Press `?` in the editor for every key. The TUI is built on the standard library alone: raw terminal mode through termios/ioctl on Unix and the console API on Windows, plus a line-diffing renderer with synchronized updates.

## Scenario file

```jsonc
{
  "name": "shop-mix",
  "base_url": "http://localhost:8080",
  "model": "closed",            // "closed" (clients) | "open" (rate); default: open if rate is set
  "clients": 50,                // closed: concurrent virtual users
  "rate": 0,                    // open: iterations started per second
  "duration": "30s",
  "max_iterations": 0,          // optional: stop after N iterations
  "timeout": "5s",              // per request
  "think_time": "0s",           // closed: pause between a client's iterations
  "max_in_flight": 10000,       // open: cap; excess is reported as "dropped"
  "stages": [                   // optional ramp; replaces duration (target = clients or req/s)
    { "duration": "10s", "target": 100 },
    { "duration": "30s", "target": 100 },
    { "duration": "5s",  "target": 0 }
  ],
  "headers": { "User-Agent": "loadgen" },       // sent with every request
  "http": { "http2": false, "disable_keepalive": false, "insecure_tls": false },
  "data": { "file": "users.csv", "mode": "sequential" },  // one row per iteration → {{data.col}}

  "requests": [
    { "name": "get_product", "path": "/products/{{randInt 1 10000}}", "weight": 60 },
    { "name": "login", "method": "POST", "path": "/login",
      "headers": { "Content-Type": "application/json" },
      "body": "{\"email\":\"{{data.email}}\"}",       // or "body_file": "payload.json"
      "expect_status": [200] },                          // default: any 2xx/3xx is success
    { "name": "cart", "path": "/cart", "headers": { "Authorization": "Bearer {{var.token}}" } },
    { "name": "recs", "path": "/recommendations" },
    { "name": "checkout", "method": "POST", "path": "/orders", "body": "{\"id\":\"{{uuid}}\"}" }
  ],

  "flows": [
    { "name": "buy", "weight": 40, "steps": [
      { "request": "login", "extract": { "token": "$.access_token" } },
      { "parallel": ["cart", "recs"], "think_time": "200ms" },
      { "request": "checkout" }
    ] }
  ],

  "thresholds": { "p99": "500ms", "p95": "200ms", "error_rate": 0.01, "min_rps": 100 }
}
```

### How the composition works

| Concept | Meaning |
|---|---|
| `clients` / `rate` | How much runs **in parallel** overall |
| `weight` | Share of iterations. Requests and flows with a weight are both in the mix (60 + 40 above → 60% `get_product`, 40% `buy`). Requests with no weight are only used as flow steps. |
| flow `steps` | Run **sequentially** within one virtual user |
| `parallel` step | Fires its requests **concurrently**, then waits for all of them |
| `extract` | JSON path from a step's response → `{{var.NAME}}` in later steps of the same iteration |

A flow stops at the first failed step, and the flow is counted as failed. Variables reset every iteration.

### Templates

`{{uuid}}` `{{seq}}` `{{now}}` (unix ms) `{{timestamp}}` (RFC 3339) `{{randInt MIN MAX}}` `{{randString N}}` `{{randChoice A B C}}` `{{var.NAME}}` `{{data.COLUMN}}` `{{env.NAME}}`

Templates are compiled once at startup, so rendering does no parsing on the hot path.

## Output

Live progress on stderr (rps, p50/p99 for the last second, errors), then a report like:

```
Latency
                  min    mean     p50     p90     p95     p99    p99.9      max
  all requests  2.16ms  4.17ms  4.13ms  5.34ms  5.73ms  6.11ms  11.58ms  13.38ms

Per request
  name             count  req/s  errors     p50     p95     p99      max
  get_product      3,118    624      0%  4.13ms  5.73ms  6.30ms  12.56ms
  ...
Thresholds
  PASS  p99        < 500ms      actual 6.11ms
```

`--out report.json` (or `--json`) writes the full report, including a per-second `timeline`.

**Exit codes:** `0` OK · `1` setup error or every request failed · `2` a threshold failed.

## Design notes

- **Closed vs open.** In the closed model a slow server slows the generator down, which hides latency. The open model keeps starting iterations on schedule and measures from the *scheduled* start time, so queueing shows up in the percentiles. When `max_in_flight` is hit, iterations are counted as `dropped` rather than silently delayed.
- **No locks on the hot path.** Workers send results over a buffered channel to a single collector goroutine that owns every histogram.
- **Histogram.** Log-linear buckets (HDR-style): constant memory, O(1) record, under 1% error on percentiles.
- **Graceful stop.** When the duration ends, in-flight requests and flows are allowed to finish (bounded by the timeout). The first Ctrl+C prints partial results; a second one exits immediately.
- **Connections.** Keep-alive is on and the idle pool is sized to the concurrency. The open-file limit is raised automatically on Unix. Env proxies are ignored.
- **Safety.** It asks before targeting a non-local host (`--yes` skips the prompt). Only test systems you own or are allowed to test.

## Project layout

```
cmd/loadgen/          CLI: flags, progress, subcommands
internal/term/        raw mode, key decoding, ANSI-aware text, diff renderer
internal/tui/         editor, live dashboard, results, charts, forms
internal/scenario/    scenario model, defaults, validation
internal/tmpl/        template compiler and JSON-path extraction
internal/engine/      closed/open executors, stages, flows, HTTP client
internal/stats/       histogram, collector, report model
internal/report/      thresholds and text/JSON rendering
internal/testserver/  local target for experiments
examples/             ready-to-run scenarios
```

## Roadmap ideas

YAML scenarios · cURL/HAR import · comparing two reports in the TUI · mouse support · Prometheus push · WebSocket/gRPC · distributed mode (coordinator + agents)
