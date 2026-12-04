# CLAUDE.md

## Project Overview

Organon is a Go monorepo producing CLI tools for AI agents: `src` (tree-sitter source editing), `skill` (filesystem-based skill discovery), `token` (LLM token counting), `og` (project discovery and guarded forge workflows), and `goal` (Lenos session goal file management).

## Essential Commands

```bash
make all          # fmt, vet, tidy, build
make test         # CGO_ENABLED=0 go test -v ./...
make build        # CGO_ENABLED=0 go build ./cmd/...
make install      # CGO_ENABLED=0 go install ./cmd/...
make ci           # fmt, vet, lint, test, build
make ci-scope SCOPE_CMD=og SCOPE_PACKAGES='./cmd/og ./internal/og ./internal/project ./internal/config'
                  # scoped format check, vet, lint, test, and binary build
```

## Local Impri

Use `/home/neil/code/projects/birdmanmandbir/impri` for Impri changes. Its
Kubernetes deployment configuration and `just impri-*` operations are in
`/home/neil/code/projects/tta-lab/kosmos`.

## Architecture

### Binaries
- `cmd/src/` — tree-sitter symbol-aware file reading/editing with local path resolution and `--json` output for Pi extension adapters
- `cmd/skill/` — filesystem-based skill discovery plus read-only MCP
- `cmd/token/` — LLM token counting using tiktoken-go with cl100k_base tokenizer (Claude / GPT-4)
- `cmd/og/` — registered-project discovery, read-only source MCP adapters, and guarded Git, forge, and issue workflows
- `cmd/goal/` — Lenos session goal file CLI: add/update/append/get/status via `$LENOS_GOAL`

### Shared Packages
- `internal/id/` — base62 ID generation and collision resolution
- `internal/tree/` — generic box-drawing tree renderer
- `internal/indent/` — file indent-style detection (layered: hardcoded table for opinionated languages, per-file majority scan for open languages) and reindent transform
- `internal/skill/` — filesystem-based skill discovery, frontmatter parsing, and shared CLI/MCP search behavior
- `internal/token/` — LLM token counting with tiktoken-go; sync.OnceValues lazy init, regex fallback
- `internal/srcview/` — source outlines and bounded read windows shared by CLI/Pi and og MCP, plus project-contained file access and lexical search for og MCP
- `internal/truncate/` — Pi-equivalent head truncation (2,000 lines / 50 KB) for CLI JSON output

### Tool-Specific Packages
- `internal/treesitter/` — tree-sitter parsing, symbol extraction, query files
- `internal/srcop/` — src file operations (replace, insert, delete, comment)
- `internal/markdown/` — heading parsing and section navigation via goldmark
- `internal/project/` — hot, archive-aware path and canonical-remote registry shared by CLI, MCP, and og
- `internal/og/` — direct Git/forge policy, configuration, and typed domain operations
- `internal/ogconfig/` — whole-file og configuration and remote trust classification

### CLI and MCP Parity

When a capability is exposed through both CLI and MCP, keep its domain behavior
the same unless the transport requires a documented difference. Put discovery,
normalization, validation, defaults and limits, ordering, and error semantics in
a shared `internal/` package. Keep `cmd/` handlers thin: parse transport-specific
inputs, call the shared behavior, and render transport-specific outputs.

When changing a capability available in both transports, update the shared
core so both adapters inherit the change. MCP-only capabilities follow the
transport boundary under CLI Design below. Project aliases versus CLI
filesystem paths, structured MCP results versus human CLI output, and process
lifecycle are valid adapter differences; search or mutation semantics are not.

Prefer small tool-specific services over a generic CLI-to-MCP bridge. Keep MCP
results typed and structured; do not implement MCP by spawning the CLI or
parsing human-readable output. Extract shared adapter helpers only after the
same protocol boilerplate repeats across multiple tools without erasing their
different schemas, safety annotations, or targeting rules.

Use the execution user's Git credential helper for GitHub authentication. See
the README for setup and permissions. Forgejo is the provider for og merge and
CI status. Use Woodpecker for CI logs.

The shared Forgejo merge domain operation honors global operator-owned
`merge.approval` in og.toml: omitted or `impri` uses Impri web approval; `none`
directly executes an eligible merge; `deny` rejects merge requests, including
dry-run. Typed MCP is the agent default; structured-flag CLI calls the same
service. Tools never accept an Impri API key. Use this domain operation rather
than invoking forge merge tooling directly.

For branch-selected work, use MCP `checkout_open` with `project` and `branch`
to prepare a checkout, then pass the same project and branch to checkout-based
tools. See the [README](README.md#og--guarded-forge-operations) for project
opt-in and initializer recovery. For a linked MCP merge, supply `project`,
`branch`, and an explicit `pr_id`.

Read `approval_policy` independently of `snapshot.execution_mode`. Under `none`,
there is no Impri action, inbox, approval decision, receipt, or notification.
`blocked` with `retry_same_request` means repeat the same checkout selector,
explicit PR ID, and mode after CI or another temporary condition settles.
Pending and unverifiable CI return immediately; `--wait`/timeout wait only under `impri`.
`failed` is terminal for that request: resolve the condition before another
attempt. An `executed` result with `cleanup_error` retries only checkout cleanup;
an observed merged PR never invokes forge merge again, including recovery from
an uncertain provider response. Executed with no cleanup error is complete.
Direct dry-run is a non-destructive mock without checkout cleanup.

The following approval lifecycle guidance applies to `approval_policy=impri`.
Agents must treat `PRMergeResult` as the merge feedback contract. Every retry
uses the same MCP `project` and any supplied `branch`, or the same CLI
checkout selector, with the explicit PR ID and mode.
The returned `action_id` is informational for audit and the web inbox. Surface
`inbox_url` for `status=pending` and wait. For an approved temporary failure or
local `status=unavailable` (approval state unknown; no
forge call), use `next_action=retry_same_request` and repeat that request
without new approval. `status=executed` with no receipt or cleanup error is
complete; rejected, expired, and
`execute_failed` are terminal and require new approval for another attempt.
If a deterministic `execute_failed` receipt could not be recorded, the result
stays approved and `retry_same_request` revalidates/reports it. An executed
result with `receipt_error` uses `next_action=repair_receipt`: repeat the same
request only to repair the receipt; it must not merge again. An executed result
with `cleanup_error` uses `next_action=retry_same_request`: the forge merge and
receipt are complete, so repeat the exact request to finish checkout cleanup and
never invoke the forge merge again. Follow `next_action`, `completion`, and
`detail` as the machine/readable contract and consider the operation complete
only when executed has neither receipt nor cleanup error. Impri provider/API
availability failures remain approved and retryable. For real execution, CI
state `success` or `not_configured` permits the forge gate; `pending` is
retryable, `failure`/`error` is terminal, and unknown or unverifiable state
fails closed. Real merge removes matching approved local and origin head refs.
In the registered checkout it also pulls the default branch. For a linked
feature worktree it removes the directory, including ignored files. Successful
cleanup completes the workflow. Dry-run leaves the checkout intact.

For new capabilities, the CLI Design rules below govern the CLI/MCP transport
boundary; README guidance describes existing adapters. `og pull` remains available for its existing guarded closed-PR
workflow, while successful real merge cleanup is automatic.
Telegram, webhooks, a daemon, and Impri key provisioning or rotation are
outside this version.

## Testing

Fixture files live in `testdata/`. Tests include both unit tests and CLI integration tests.

For a change confined to one CLI, do not run the full repository test suite locally. Run
`make ci-scope` with that binary and every directly changed or behaviorally affected Go
package. This avoids unrelated CLI tests and external integrations while retaining the
relevant format, vet, lint, test, and build gates.

Use full `make ci` only when the change spans multiple CLIs, changes shared behavior used
by multiple CLIs, changes repository-wide build/module tooling, or the user explicitly
requests it. Remote PR CI may still run the full suite.

```bash
make test                            # gotestsum with go test fallback
make ci-scope SCOPE_CMD=og \
  SCOPE_PACKAGES='./cmd/og ./internal/og ./internal/project ./internal/config'
CGO_ENABLED=0 go test ./internal/id/...
CGO_ENABLED=0 go test -v -run TestSymbols ./internal/treesitter/...
```

## CLI Design

Implement all future capabilities that accept potentially multiline content
only as typed MCP tools. Do not add CLI adapters for those capabilities,
including stdin, file, positional, or flag-based payload inputs. This rule
concerns input; CLI read operations may return multiline output.

All issue write operations are MCP-only, including single-line title updates.
Issue read operations are available through both CLI and MCP. When designing
or implementing issue operations, read `docs/adr/0001-issue-transport-boundary.md`.

## Package Documentation

Every `internal/` package has a `doc.go` with a plane annotation:

```go
// Package <name> <description>.
//
// Plane: shared
package <name>
```

When creating new packages, add a `doc.go` with the appropriate plane tag.

## Common Pitfalls

1. **No cgo** — this project uses gotreesitter (pure Go). Never set `CGO_ENABLED=1`.
2. **Pushing directly to main** — branch protection requires a PR with passing CI.
3. **gotreesitter API** — use `grammars.DetectLanguage(filename)` to get a `*LangEntry`,
   then `entry.Language()` for the language and `entry.TokenSourceFactory(src, lang)` for the
   token source. Use `parser.ParseWithTokenSource(source, ts)` to parse.
