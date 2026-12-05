# AGENTS.md

## Project Overview

mosdns is a plugin-driven DNS forwarder/router written in Go (module `github.com/IrineSistiana/mosdns/v5`).
It receives DNS queries over UDP/TCP/DoT/DoH/DoQ, runs them through a configurable chain of
matchers and executables ("sequences"), and forwards them to upstream resolvers.
Runtime is a single static binary (`CGO_ENABLED=0`); config is YAML/TOML/JSON loaded by Viper.
Every source file carries a GPL-3.0 header — copy it into new files.

## Architecture & Module Boundaries

- `main.go` — entry point. Blank-imports `plugin` and `tools` (registration side effects), calls `coremain.Run()` (cobra).
- `coremain/` — application core.
  - `mosdns.go`: `Mosdns` struct = plugin map + chi HTTP mux + Prometheus registry + `safe_close.SafeClose`.
  - `plugin.go`: plugin type registry (`RegNewPluginFunc`), preset registry, `BP` (plugin handle: logger, `M()`, `Tag()`, `RegAPI()`).
  - `run.go`: cobra `start` command + `loadConfig` (Viper; auto-discovers a file named `config*` in cwd).
  - `config.go`: `Config{log, include, plugins, api}`. **Unknown config keys are fatal** (`ErrorUnused = true`).
  - `service.go`: `service install|uninstall|start|stop|restart|status` (kardianos/service).
- `plugin/` — all plugins. Registered by blank imports in `plugin/enabled_plugins.go`; **a new plugin dir is dead code until it is added there**. `enabled_plugin_test.go` only runs `init()` funcs.
- `pkg/` — shared libraries with no init-time registration: `query_context`, `server` (UDP/TCP/DoH/DoQ serving), `upstream` (+`transport`, `doh`, `bootstrap`), `server_handler`, `matcher/domain`, `matcher/netlist`, `cache`, `concurrent_lru`, `dnsutils`, `utils`, `safe_close`, `zone_file`, `hosts`, `rate_limiter`, `nftset_utils`.
- `tools/` — extra cobra subcommands: `probe conn-reuse|idle-timeout|pipeline`, `config gen|conv`.
- `scripts/` — Python helpers (`update_chn_ip_domain.py` needs `netaddr`+`requests`) and an OpenWrt procd init script.
- `release.py` — cross-compiles all targets into `./release/`; CI release uses it on `v*` tags.

### Plugin categories (all under `plugin/`)

- `data_provider/domain_set`, `data_provider/ip_set` — shared domain/IP matcher providers (`GetDomainMatcher`, `GetIPMatcher`).
- `matcher/*` — matchers, mostly **inline-only** (no `plugins:` entry).
- `matcher/base_domain`, `matcher/base_int`, `matcher/base_ip` — NOT plugins; shared helper bases for other matchers.
- `executable/*` — executables; some are also configurable plugins.
- `server/{udp,tcp,http,quic}_server` — listeners; each has an `entry:` pointing at an executable tag.
- `server/server_utils` — NOT a plugin; `NewHandler()` resolves entry tag → `server.Handler`.
- `mark` — both executable and matcher.

## Key Entry Points & Golden Paths

**Query lifecycle:** `plugin/server/udp_server` (or tcp/http/quic) → `server_utils.NewHandler`
→ `pkg/server_handler.EntryHandler.Handle` → `sequence.Executable.Exec(ctx, qCtx)`
→ `sequence.ChainWalker.ExecNext` → `forward` plugin → `pkg/upstream.Upstream.ExchangeContext`
→ back in `EntryHandler`: error ⇒ SERVFAIL, `qCtx.R() == nil` ⇒ REFUSED, UDP ⇒ truncate to client EDNS size.

**Sequence execution** (`plugin/executable/sequence/`): a `Sequence` is a `[]*ChainNode`;
each node has `Matches` (all must pass) plus either `E Executable` or `RE RecursiveExecutable`.
`RecursiveExecutable` gets a `ChainWalker` and decides whether to call `next.ExecNext`.
Built-ins: `accept`, `reject [rcode]`, `return`, `goto <tag>`, `jump <tag>`, `_true`, `_false`.

**Sequence string syntax** (`sequence/config.go`):

- exec: `"type args"` or `"$plugin_tag args"`.
- match: same, with `"!"` prefix to negate; `$tag` may be a `QuickConfigurableMatch`.
- Domain matcher args: `$domain_set_tag`, `&list_file`, or raw expressions.
- Default domain pattern type is `domain` (subdomain); explicit `full:`, `keyword:`, `regexp:` supported.

**Adding a plugin (canonical pattern):**

1. Create `plugin/<category>/<name>/<name>.go` with `const PluginType = "<name>"`.
2. Define `type Args struct { ... }` with **`yaml:"..."` tags**; defaults in `func (a *Args) init()` using `pkg/utils.SetDefault*`.
3. `func init()` calls `coremain.RegNewPluginFunc(PluginType, Init, func() any { return new(Args) })`.
4. `Init(bp *coremain.BP, args any) (any, error)` returns the plugin; call `bp.RegAPI(mux)` for HTTP, `bp.M().GetMetricsReg()` for metrics, `bp.L()` for logging.
5. If usable inside sequences, also register a quick-setup: `sequence.MustRegExecQuickSetup(...)` or `sequence.MustRegMatchQuickSetup(...)`.
6. Implement `sequence.Executable` / `RecursiveExecutable` / `Matcher`; add a `var _ sequence.X = (*T)(nil)` assertion.
7. Blank-import it in `plugin/enabled_plugins.go`.

**Adding a matcher:** mirror `plugin/matcher/qname` — `Args = base.Args`, `QuickSetup` delegates to `base_domain.NewMatcher(bq, base.ParseQuickSetupArgs(s), matchFn)`. Matchers are usually inline-only; do not add them to `plugins:`.

**Tests for plugins:** use `coremain.NewTestMosdnsWithPlugins(map[string]any{...})` + `sequence.NewBQ(...)` (see `sequence/sequence_test.go`, `dual_selector_test.go`).

## Commands

```bash
go build ./...                                   # type-check/build everything
go build -ldflags "-s -w -X main.version=$(git describe --tags --long --always)" -trimpath -o mosdns .
go test ./...                                    # full suite
go test -race -v ./...                           # what CI runs (.github/workflows/test.yml)
go test -race -run Test_sequence_Exec ./plugin/executable/sequence/   # single test
go test ./plugin/ -run Test_plugins_init         # smoke-test all plugin init() funcs
go vet ./...
go fmt ./...                                     # format the whole module (vendor/ is excluded)
gofmt -l . | grep -v '^vendor/'                  # list unformatted files; no linter config exists in repo

go run . start -c ./config.yaml -d .             # run from source
./mosdns start -c config.yaml -d /etc/mosdns     # run built binary
go run . config gen config.yaml                  # emit template config
python3 release.py                               # cross-platform release build
```

## Scratch Space (`tmp/`)

`tmp/` is a git-ignored scratch area for throwaway test/bench files you write and run while working.

- Before writing anything, create a sub directory with a meaningful name describing the task (e.g. `tmp/cache-evict-bench/`), and put all your files there.
- Do not add `tmp/` files to git, and do not reference them from tracked code.
- No need to track or clean up the sub directory when the task is finished — leftovers are fine.

## Legacy Gotchas & Conventions

- **Two registration systems.** `coremain.RegNewPluginFunc` = named plugin usable in `plugins:` list. `sequence.MustReg(Exec|Match)QuickSetup` = anonymous inline object only. Inline-only today: `black_hole`, `debug_print`, `drop_resp`, `forward_edns0opt`, `ipset`, `metrics_collector`, `nftset`, `query_summary`, `ttl`, all `matcher/*`, `mark`, `dual_selector`.
- **Directory name ≠ plugin type.** `plugin/executable/forward` has package `fastforward` and type `forward`; `dual_selector` registers `prefer_ipv4` / `prefer_ipv6` (no `dual_selector` type); `ecs_handler` also registers legacy inline alias `ecs`.
- **`RegNewPersetPluginFunc`** (note the typo in `coremain/plugin.go`) registers always-loaded presets with `_`-prefixed tags, e.g. `_sleep_500ms` in `plugin/executable/sleep`. Keep the `_` prefix convention.
- **`Args.init()` is a convention, not an interface** — nothing calls it automatically; each plugin calls it explicitly. Missing a call silently keeps zero values.
- **Config decoding is strict.** `utils.WeakDecode` sets `ErrorUnused: true`, so a mistyped YAML key fails plugin load. Viper config unmarshal is also `ErrorUnused: true`.
- **EDNS0 is split out of `R()`.** `qCtx.R()` must never contain an OPT; use `QOpt()`, `ClientOpt()`, `RespOpt()`, `UpstreamOpt()`.
- **`query_context.Context` is NOT concurrency-safe.** Copy with `Copy()`/`CopyTo()` before running parallel branches (see `dual_selector`, `fallback`). Per-plugin state must use `query_context.RegKey()` + `StoreValue`/`GetValue`.
- **Buffer ownership:** there is no buffer pool. `[]byte` values are plain slices; whoever allocates them owns them and Go's GC reclaims them. `Upstream.ExchangeContext` returns a fresh `[]byte` the caller may modify. Only `pkg/upstream/transport` keeps an unexported `sync.Pool` for write framing, where the buffer lifetime is bounded inside one function.
- **Shutdown:** goroutines must be attached via `m.GetSafeClose().Attach(...)`; any fatal error calls `SendCloseSignal(err)`.
- **Platform-specific files:** `//go:build linux` for nftset, ipset, UDP OOB, SO_MARK/SO_BINDTODEVICE; the `*_other.go` counterparts are **silent no-op stubs** (e.g. nftset on macOS does nothing).
- **Generated code:** `plugin/executable/cache/dump.pb.go` from `dump.proto` (protoc v4.24.3, protoc-gen-go v1.31.0). No `go:generate` directive — regenerate manually and keep versions in sync.
- **Deprecated options still in config:** `forward`'s `UpstreamConfig.MaxConns` has no effect (`TODO: (v6)`); `ecs_handler` warns that `mask` and dual-stack preset are deprecated. Don't propagate them into new code.
- **Always format after editing.** Once your edits and tests are done, run `go fmt ./...` (or `gofmt -w` on the changed files) so the whole module stays gofmt-clean. `./...` never includes `vendor/`, so no extra exclusion is needed. Verify with `gofmt -l . | grep -v '^vendor/'` — it must print nothing. CI does not enforce formatting, so this is on you.
- **Low-level packages with single consumers** (not dead, but don't "clean up"): `pkg/list` ← `pkg/lru` ← `pkg/concurrent_lru` ← `pkg/cache`; `pkg/zone_file` ← `arbitrary`; `pkg/nftset_utils` ← `nftset`; `pkg/rate_limiter` ← `rate_limiter` plugin.
