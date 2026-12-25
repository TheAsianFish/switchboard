# Contributing

This file is the contributor guide and the first thing to read before working
on the repository. PLAN.md is the source of truth for scope and milestones;
RESULTS.md (from M1) records every measured number.

## Setup

- Go 1.27 (the `go` directive in `go.mod`; `GOTOOLCHAIN=auto` downloads it on
  an older install; if that download is blocked, lower the directive to the
  installed version, nothing in the code needs a newer language level).
- Docker with Compose v2 (Redis 8, Ollama, Jaeger, Prometheus, the fleet).
- Node 22 and npm for `web/` (from M6) and `site/` (from M16).
- `golangci-lint` v2 (`make tools` installs it into `./bin`).
- Optional for the evals: a local Ollama with `all-minilm` and
  `nomic-embed-text` pulled; `ANTHROPIC_API_KEY` in the environment for live
  runs (never in a file, never printed, never committed).

```sh
git clone https://github.com/TheAsianFish/switchboard
cd switchboard
make tools
make check
```

## Commands

| Command | What it does | Where it runs |
|---------|--------------|---------------|
| `make check` | `gofmt`, `go vet`, `golangci-lint`, `go test -race ./...` (offline, under 2 minutes) | every PR |
| `make test-integration` | Lua, vector-index and LOADING-degrade tests against a real `redis:8` (`$SWITCHBOARD_TEST_REDIS_URL`, or throwaway containers from `scripts/with-redis.sh`) | every PR |
| `make ui-check` | typecheck, lint and Vitest for `web/` | every PR from M6 |
| `make dev` | `docker compose up` with one replica and Ollama (Redis from M2, Jaeger and Prometheus from M4) | local |
| `make fleet` | the same with three replicas behind the load balancer | local |
| `make sdk-smoke` | unmodified OpenAI and Anthropic Python SDKs stream through the gateway from Ollama (and Claude with a key) | local |
| `make record-fixtures` | re-capture the provider fixtures from Ollama (`scripts/record-fixtures.sh anthropic` for Claude) | local |
| `make bench` | overhead benchmark (Q1) through the fake provider | local, manual workflow |
| `make test-limits` | multi-replica over-admission and shared-budget test in compose (Q2, about 12 minutes) | local, manual workflow |
| `make eval-cache` | semantic cache threshold sweep and FLAT vs HNSW check (Q3); needs Ollama with `all-minilm` and `nomic-embed-text`, and Docker | local, manual workflow |
| `make eval-cache-data` | rebuild the Q3 pair sets in `eval/cache/data/` (about 2.5 h; needs Ollama with `qwen2.5:3b`) | local |
| `make eval-cache-port` | M14: Q3's pairs embedded by the fp32, fp16 and int8 ONNX exports of all-MiniLM-L6-v2, in the wasm runtime under Node and natively, and by Ollama again (about 6 minutes; Node 22 and Docker, or `OLLAMA_URL`) | local, manual workflow |
| `make bench-cache-trace` | M14: one seeded, repeat-heavy streaming load through one gateway with the exact cache off, on, and off again, recorded per request (about 4 minutes; Docker for Redis) | local, manual workflow |
| `make bench-outside` | M15: Q1's passthrough load through Switchboard and the LiteLLM proxy (image pinned by digest) on the same two CPUs, with the generator and fake provider on the other two (about an hour on an otherwise idle machine; Docker, four CPUs, a 2.5 GB image) | local, manual workflow |
| `make site-data` | M16: generate the showcase page's data (`site/public/data/`) and its tests' expected answers from `eval/results/`; a Go test fails when they are stale | after a result the page shows changes |
| `make site` / `make site-check` | M16: build the showcase page into `site/dist` (Go to WebAssembly, Vite, the 45 MB embedding model) / the same, then typecheck, lint and Playwright in Chromium with the real model | PRs that touch the page, its data or the Go code it compiles (`site.yml`); `pages.yml` repeats it on `main` and deploys |
| `make bench-site` | M16: the page's download sizes, and the page's 32 pairs, then the 20 of M14's nearest the threshold, embedded by the page in Chromium (about half a minute after the build) | local |
| `make bench-hedge` | hedging benchmark (Q4); live part needs a key | local, manual workflow |
| `make eval-router` | router frontier (Q5): 5-fold cross-validation from the committed recordings and embeddings, offline, $0; writes the shipped weights | local, manual workflow |
| `make eval-router-label` | Q5 labels: every candidate answers the 600 questions through the gateway (local ladder on Ollama by default, about 3 h on a laptop CPU; `MODELS=claude-...` with a key); resumes | local |
| `make eval-router-embed` / `make eval-router-data` | re-embed the eval prompts (Ollama with `nomic-embed-text`) / rebuild the eval set from GSM8K and MMLU | local |
| `make bench-stall` | M10: a stalled provider through one gateway, before (gateway built from the pre-M10 commit) and after a 2 s first-token timeout (about 6 minutes) | local, manual workflow |
| `make sim-budget` | M11, re-run in M12: seeded fault schedules against the budget ledger (three `Degrading` over `miniredis`, seven faults), as written and with a planted bug, into `eval/results/m12-budget-sim/`; `SEEDS=100000` (the committed run) takes about 30 minutes on four cores. Seeds 0 to 199 of both arms re-run in `make check` against the committed M12 records | local, manual workflow |
| `make chaos` | the phased kill run (Q6) | local, manual workflow |
| `make chaos-persist` | M9: the Q6 schedule once per Redis append-only mode, `none`, `everysec` and `always` (about 10 minutes; `MODES=` to pick) | local |
| `make bench-persist` | M9: Q1's limits-and-budget configuration at 200 requests per second against Redis with each append-only mode (about 11 minutes) | local |
| `make chaos-flap RUN=before\|after` | M8: Redis cut off and reconnected eight times with its state kept, a replica killed while degraded, budget reconciled against the provider's ledger (about 4 minutes) | local, manual workflow |
| `make chaos-orphan RUN=before\|after` | M12: a replica killed with streamed budget requests in flight and Redis up, the provider's ledger reconciled against `spent` past a 30 s hold TTL; `before` runs replicas built from `BEFORE_REF` (default `c22dd75`) (about 3 minutes) | local, manual workflow |
| `make chaos-probe RUN=before\|after` | M13: M8's flap schedule with every store call over 50 ms logged and each slow request attributed to a component and a burst (`switchboard chaos outage`); `before` runs replicas built from `BEFORE_REF` (default `42f5f0c`) (about 5 minutes) | local, manual workflow |
| `make chaos-retry` | M13: the Q6 schedule with `REDIS_PERSIST=everysec` at `RETRY_INTERVAL=1s` and `250ms`, three runs each, interleaved (about 30 minutes; `RUNS=`, `INTERVALS=`) | local, manual workflow |
| `make results` | re-render RESULTS.md and the README results table from `eval/results/` | after any of the above |
| `make dist` | release archives (linux/darwin × amd64/arm64) and `SHA256SUMS` in `dist/`; `VERSION=v1.2.3` stamps the binaries | local, release workflow |
| `make check-install` | `go install` from a bare copy of the repo in a clean `golang:1.27` container, then one request to the installed binary (`REF=` a commit) | local, before a release |

Per-PR CI runs only the first three. Benchmarks, evals and chaos are `make`
targets and a `workflow_dispatch` workflow; they never run on push.
`release.yml` runs on `v*` tags (and by hand as a dry run that publishes
nothing); RELEASE.md has the steps.

## Layout and conventions

- `cmd/switchboard` is the only `main` a user runs; `site/wasm` is the
  showcase page's. Everything else is under `internal/`
  and reachable through the subcommands `serve`, `bench`, `fake-provider`,
  `eval` and `chaos`.
- Canonical types live in `internal/core`; front ends and providers translate
  at the edges and never leak wire-format types inward.
- Every provider, store and embedder is an interface with a fake. Unit tests
  use fakes and `miniredis`; nothing in `go test ./...` touches the network.
- Errors: wrap with `fmt.Errorf("...: %w", err)`; sentinel errors in the
  package that owns them; HTTP status mapping only in the front ends.
- Context first argument everywhere; every outbound call has a deadline.
- Logging: `log/slog`, JSON in production, text in `make dev`; request id and
  trace id on every line; never log request bodies or keys.
- Config: `SWITCHBOARD_*` environment variables override `switchboard.yaml`.
  Secrets only from the environment.
- Tests: table-driven, `t.Parallel()` where safe, `-race` always. Recorded
  provider streams are fixtures under `internal/provider/testdata/` and are
  real captures, never hand-written.
- Measured numbers: a harness writes raw JSON under `eval/results/<name>/`,
  `make results` renders RESULTS.md. No number is typed into RESULTS.md or the
  README by hand. Every live run records model, sample size, dollars and
  hardware.
- Showcase page (`site/`): TypeScript `strict`, Vite, no framework, no
  backend. It decides nothing itself: `internal/demo` calls the gateway's
  cache and router, and every measured number comes from `make site-data`.
- Frontend (`web/`): React 19, TypeScript `strict`, Vite, Vitest; data from
  the admin API only; no state library until it is needed.

## Quality gates

A PR is mergeable when:

1. `make check`, `make test-integration` and (from M6) `make ui-check` are
   green in CI.
2. The milestone's definition of done in PLAN.md is met and its checkbox is
   ticked in the same PR.
3. Any new number in RESULTS.md comes from a committed raw result file and
   names the command that produced it.
4. No secrets, no `.env` files, no generated binaries, no `node_modules`.

## Commits and pull requests

- One logical step per commit, imperative subject under 72 characters, a body
  only when the why is not obvious. No "WIP" or "fix typo" commits on a
  branch that is up for review: fold them in.
- Branch per milestone (`dev/m1`, `dev/m2`, ...), PR against `main`, squash
  never: the history is the record.
- The PR body says what was built, how it was verified (commands and their
  output) and what is left under "To measure" or "Known problems".
