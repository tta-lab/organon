# organon

Structure-aware tools for AI agents, plus small workflow CLIs used in the tta-lab workspace.

Organon provides commands that give [logos](https://github.com/tta-lab/logos) agents structured perception of code, running inside a [temenos](https://github.com/tta-lab/temenos) sandbox.

```
$ src main.go --tree
├── [aE] func main()               [L1-L15]
├── [bK] func handleRequest()      [L17-L45]
└── [c3] type Config struct        [L47-L55]

$ src main.go -s bK
func handleRequest(w http.ResponseWriter, r *http.Request) {
    ...
}

$ src replace main.go -s bK <<'EOF'
func handleRequest(w http.ResponseWriter, r *http.Request) {
    ctx := r.Context()
    // new implementation
}
EOF
```

## Commands

### `src` — Source files

Read and edit code, config, and docs by symbol. Tree-sitter parses the file into an AST, assigns each symbol a 2-char ID, and you reference symbols by ID — no text matching, no multiline quoting problems.

```bash
src main.go --tree                      # symbol tree with IDs and line ranges
src main.go -s bK                       # read a symbol by ID
src replace main.go -s bK <<'EOF'       # replace a symbol (stdin)
...
EOF
src insert main.go --after bK <<'EOF'   # insert after a symbol (stdin)
...
EOF
src delete main.go -s c3                # delete a symbol
cat <<'EDIT' | src edit config.yaml     # text replace (===BEFORE===/===AFTER===)
===BEFORE===
old text
===AFTER===
new text
EDIT
```

Supports symbol-aware extraction for Go, Rust, TypeScript, TSX, Python, C, C++, Java, Ruby, JavaScript, and many more via auto-inference. Language is detected from file extension. Markdown uses heading-based sections.

`src edit` is a text-based escape hatch for files where symbol editing is overkill (config files, unsupported languages, quick edits). It uses exact match with whitespace normalization fallbacks and works on any text file regardless of language support.

### `skill` — Skill discovery

List, find, and read agent skills from project-local and global skill directories.

```bash
skill list
skill find "review and repair pull requests" --limit 3
skill get organon-src
```

### `nd-playlist` — Navidrome playlists as code

Create, update, diff, and export Navidrome playlists through the Subsonic/OpenSubsonic API.

```bash
nd-playlist ping
nd-playlist search --json "小半 陈粒"
nd-playlist resolve playlists/navidrome/night.yaml
nd-playlist diff playlists/navidrome/night.yaml
nd-playlist apply --dry-run playlists/navidrome/night.yaml
nd-playlist apply --yes playlists/navidrome/night.yaml
nd-playlist export "Mandopop: Soft Night" > playlists/navidrome/mandopop-soft-night.yaml
nd-playlist export-all --output playlists/navidrome
nd-playlist radio diff playlists/navidrome/radios/cliamp.yaml
nd-playlist radio apply --yes playlists/navidrome/radios/cliamp.yaml
nd-playlist radio export > playlists/navidrome/radios/stations.yaml
```

Default config lives at `~/.config/nd-playlist/config.toml`:

```toml
server = "https://music.example"
username = "ooneil"
password = "..."
```

`--server`, `--username`, `--password`, `NAVIDROME_URL`, `NAVIDROME_USER`, and
`NAVIDROME_PASS` override local config. If no password source is configured and
stdin is a terminal, `nd-playlist` prompts for the password. Playlist YAML
exports include song IDs but never include secrets.

Radio YAML uses `name`, `stream_url`, and optional `homepage_url`. `radio diff`
matches stations by stream URL and `radio apply --yes` creates only missing
stations. Keep machine-owned station files under `playlists/navidrome/`, which
is ignored by Git. Navidrome requires an admin account for this global change.

### `og` — guarded forge operations

Enable feature worktrees per active project in `projects.toml`:

```toml
[example]
path = "/absolute/path/to/checkout"
remote = "https://example.com/team/repo.git"
worktree = true
```

Omitting `worktree` or setting it to false uses the registered checkout. Open
or resolve a branch locally:

```sh
og project checkout-open example feature/x
og project checkout-resolve example feature/x
# {"project":"example","branch":"feature/x","path":"/physical/checkout/root"}
```

Both commands emit only that JSON object on success and diagnostics on stderr
on failure. Open uses local branches, origin-tracking refs and the locally known
origin default branch, without fetching. Ordinary mode switches only a clean
registered checkout. In worktree mode the default branch uses the registered
checkout and feature branches use managed linked worktrees. Resolve never creates
or switches a checkout. Branches checked out elsewhere are refused.

For a new managed worktree, `.og/worktree-init.sh` is read from the tracked
regular file in the local origin default commit and run with the worktree as
its current directory. It must tolerate partial output after a failed run. A
successful initialization runs once. A confirmed failure keeps the directory;
a later explicit open retries it. If the outcome is unknown (for example an
interrupted script), open and resolve report an unready checkout; inspect the
worktree and its Git metadata before recovery, rather than blindly rerunning the
script. The repository serializes opens; read-only selection does not wait for
or start initialization. The state records are under `og-checkouts` in the Git
common directory (`git rev-parse --git-common-dir`). For an unknown outcome,
inspect the matching record and worktree, including any partial script output.
Only after determining the outcome, an operator can set its `stage` to `ready`
if initialization completed, or `failed` if a deliberate rerun is safe. After
setting the stage, remove the matching `.running` marker if present, with no OG
open in progress. Do not remove a lock belonging to another operator.

Run `og pull`, `og push`, or `og pr find` inside a linked worktree or its
subdirectories to use that worktree's branch. From elsewhere, use
`og --worktree /absolute/path/to/feature push`. The project must have worktree
mode enabled and the worktree must belong to a registered local repository. Use `--project <reference>` to select its registered
checkout. Linked-worktree pulls only fast-forward the selected branch.

For a local, read-only ownership query, pass an existing absolute directory in
an active registered project's linked worktree (including inside a nested repo):

```bash
og project resolve-worktree /absolute/path/to/feature/subdirectory
# {"project":"canonical-alias","worktree":"/canonical/path/to/feature"}
```

The JSON contains the canonical project alias and physical worktree root. The
command exits nonzero for invalid paths, registered checkouts, independent
clones, stale or unverifiable worktrees, and archived or ambiguous ownership.
It needs no forge access or credentials.

`og issue` reads GitHub and Forgejo repository issues without depending on the
checkout branch:

```bash
og --project organon issue list --state open --page 1 --per-page 30
og --project organon issue search "credential broker" --state all
og --project organon issue get 42 --json
og --project organon issue comments 42 --page 2
```

Writes are typed-MCP-only: `issue_create`, `issue_update_title`,
`issue_replace_body`, `issue_edit_body`, and `issue_comment`. Creation requires
both title and body (the body may be empty); title, whole body, exact batch body
edits, and comments are independent. Exact edits match each old text once in
the body just fetched, reject duplicate/missing/ambiguous/overlapping or no-op
edits before one body update, and preserve all other Markdown bytes. They do
not provide remote compare-and-swap: a simultaneous remote edit can race.
List defaults to open, search to all; pagination defaults to page 1 / 30 items
and accepts at most 100. Comments are oldest first. Provider search ranking and
tokenization differ, and neither uncertain creates nor comments are retried.

`pr_edit_body` is the typed MCP counterpart to `issue_edit_body`, using the
same exact `oldText`/`newText` batch envelope:

```json
{
  "project": "orga",
  "pr_id": 123,
  "edits": [
    {"oldText": "Old paragraph\n", "newText": "New paragraph\n"},
    {"oldText": "Obsolete paragraph\n", "newText": ""}
  ]
}
```

For an issue, call `issue_edit_body` with `issue_id` instead of `pr_id`.
Omit `pr_id` to target the current branch's PR; an explicit positive ID works
without a current branch. Both tools require a nonempty batch and nonempty,
unique original-body matches; empty `newText` deletes. PR edits preserve the
title and comments. An uncertain write is not automatically retried; a
provider error after writing does not guarantee rollback.

`og` uses the execution user's Git credential helper for GitHub. Forgejo uses
its token environment variables and provides merge and CI status. Use Woodpecker
for CI logs and failure details.

For a proxy path with HTTP/2 framing failures, set the transport version in
the execution user's Git configuration. `og` honors `HTTP/1.1` and `HTTP/2`.

```bash
git config --global http.version HTTP/1.1
```

This is a transport preference for HTTP/2 framing failures, not a fix for TCP
443, TLS handshake, proxy-node, routing, or forge availability failures. No
API/MCP schema, deployment, or secret-handling behavior changes with this
exception.

Pull-request merging honors the global operator-owned `merge.approval` policy
in `~/.config/ttal/og.toml` through both CLI and typed MCP. Omitted policy defaults
to `impri`; `impri`, `none`, and `deny` apply to Forgejo, with no per-project
overrides. GitHub merge is always rejected, including dry-run. To reject merge requests, including dry-run,
before contacting Impri or a forge, configure:

```toml
[merge]
approval = "deny"
```

The rejection is non-retryable while `deny` remains configured. No Impri section
is required; if present, it is still validated. This policy governs merges
requested through `og`; forge permissions remain separate.

For direct execution, configure:

```toml
[merge]
approval = "none"
```

Under `none`, requesting a merge immediately runs the existing guards and
expected-head squash operation without initializing or contacting Impri. No
Impri section or credentials are required, and no notifications are sent. An
explicit Impri section is still validated as part of the complete config file.
`--wait` and `--timeout` retain their argument validation but do not wait under
`none`; they control approval waiting only under `impri`.

Direct results identify `approval_policy=none`. `blocked` is retryable with
`next_action=retry_same_request` for pending or unverifiable CI and temporary
provider/checkout failures. CI `failure`/`error`, a closed-unmerged or
nonmergeable PR, or identity changes during the request return terminal `failed`
with `next_action=none`; resolve the reported condition before a fresh request.
CI `success` or `not_configured` permits execution. Remote trust, provider
support, immutable expected head, forge protections, and safe checkout checks
still apply. A subsequent request snapshots the current PR anew.

An `executed` direct result has no action ID, inbox, or receipt. If cleanup
fails, it stays `executed` with `cleanup_error` and
`next_action=retry_same_request`. Retry with the same checkout selector,
**explicit PR ID**, and mode. A confirmed merge resumes cleanup without a
second forge merge, including after an uncertain provider response. Completion
requires `executed` with no cleanup error. Direct dry-run uses the existing mock executor
without forge mutation or checkout switch, pull, or deletion; it is not an
expanded preflight check.

Under the default `impri` policy, merging is approval-gated. Configure the optional
operator-owned section in the existing `~/.config/ttal/og.toml`; the API key is
never accepted by a tool request or shown in output:

```toml
[impri]
base_url = "http://impri.localhost:17480"
api_key = "im_..."
```

Organon reads this optional section only from `og.toml`; there is no Impri
environment-variable fallback or second configuration file.

`og pr merge --dry-run --pr-id 123 --json` submits an immutable `git.merge_pr`
action containing the provider, forge, repository, PR number, head branch, head
SHA, base branch, squash method, and execution mode. The structured result includes the
action ID and Impri inbox URL. An operator approves or rejects the card in the
web inbox; agents may use `--wait --timeout 30s` and repeat the same
checkout selector, explicit PR ID, and mode to recover the action. The returned
action ID identifies the action for audit and in the web inbox.
Dry-run approval records a mock merge without changing the forge. Real mode
uses the same gate, then refetches the PR and CI and requires an open,
mergeable PR at the approved head SHA with CI state `success` or
`not_configured` before a squash merge. `pr_checks` exposes that machine state;
for `not_configured` it also explains that merge policy allows proceeding
without checks. Pending, rejected,
expired, timed-out, malformed, stale, and failed actions do not merge.
Provider/network/API availability failures leave an approved action retryable;
repeat the same request without new approval. Deterministic guard or executor
failures end the approved action as terminal `execute_failed`; this does not
mean the PR can never merge, only that a later attempt needs new approval. A
rejected or expired action is automatically replaced when the same request is
repeated, even if the immutable PR snapshot is unchanged. A successful attempt is reported as
`executed`. Real mode records the receipt and runs checkout cleanup. Dry-run
leaves the forge and checkout intact. If receipt reporting fails, the response
identifies the merged outcome and a repeated request repairs the receipt.
If cleanup fails after the receipt, the response remains `executed` with a
secret-free `cleanup_error`, `retryable=true`, and `next_action=retry_same_request`.
Repeat with the same checkout selector, explicit PR ID, and mode to continue
cleanup. Completion requires the executed receipt and successful checkout
cleanup. If Impri approval GET or wait polling is temporarily unavailable, the result is
the local `unavailable` state: no forge call was made, and the same request is
retryable. If an `execute_failed` receipt cannot be recorded, the result stays
approved and retryable; repeating the request revalidates and reports the
deterministic failure rather than pretending Impri accepted it.

Real cleanup removes only local and `origin` head refs that still match the
approved SHA. In the registered checkout, it also fast-forwards the default
branch. From a linked feature worktree, it detaches at the merged PR head,
cleans up the matching branch refs, then removes the directory. The registered
checkout stays on its current branch and commit. Git protects tracked edits and
ordinary untracked files. Ignored files, including local configuration and build
output, can be removed with the directory. If cleanup fails after the merge, use
the same project, branch, explicit PR ID, and mode to resume through MCP (or the
same worktree path through the CLI). If the directory is
already gone and the response was lost, inspect the PR by canonical project
alias and PR ID. `og pull` keeps its guarded closed-PR workflow in the
registered checkout. Telegram, webhooks, a daemon, and Impri API-key
provisioning or rotation are outside this version. The final operator PoC uses
the configured deployed Impri instance, a web-approved dry-run card, and no
real merge.

### GitHub authentication setup

Configure the Git credential helper and sign in for GitHub HTTPS as the same
user who runs `og` or launches `og mcp`. Set up the helper in the user's Git
configuration. Store or rotate the token through that helper. [Git credential helpers](https://git-scm.com/docs/gitcredentials)

Remove the retired `[github_pat]` and `[github_app]` sections from any existing
`og.toml`. `og --project <alias> auth status` reports `git-credential` for GitHub.
To verify that the credential grants access, run the operation you need or try
a permitted read such as `og --project <alias> pr get <number>`.

If you use a fine-grained PAT, open GitHub **Settings → Developer settings →
Personal access tokens → Fine-grained tokens → Generate new token**. Choose a
name and expiration, select the organization or user as **Resource owner**,
and select only the repositories og needs. Request the repository permissions
below. The token cannot exceed the creator's own repository access. An
organization may block PATs, restrict expiration, or require owner approval; a
pending token can only read public resources until approved. See GitHub's
[token instructions](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)
and [organization policy](https://docs.github.com/en/organizations/managing-programmatic-access-to-your-organization/setting-a-personal-access-token-policy-for-your-organization).

| Repository permission | Read-only use | Write use |
| --- | --- | --- |
| Contents | Read for clone and pull | Read and write for push and tags |
| Pull requests | Read for PR lookup and details, and for private active non-default-branch pulls | Read and write for PR creation and edits |
| Issues | Read for issue lookup and comments | Read and write for issue writes and comments; PR comments use the issues API |
| Workflows | Not needed | Read and write only when pushing changes to `.github/workflows` |
| Metadata | Read (automatically included) | Read (automatically included) |

For a private repository, pulling the default branch requires Contents read.
Pulling an active non-default branch also requires Pull requests read: og looks
up the branch's PR to detect a closed PR before pulling or cleaning up. GitHub's
[PR list](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests) and
[PRs associated with a commit](https://docs.github.com/en/rest/commits/commits#list-pull-requests-associated-with-a-commit)
endpoints both require that permission for private resources.
GitHub's [fine-grained REST permission table](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)
documents the endpoint requirements. Checks and Actions permissions are not
needed by og. If an operation is unused, omit its permission. Branch rules and
organization policy still govern writes.

A 401 or 403, or a private repository appearing absent, can mean expiry,
revocation, missing repository access, or organization approval. Check the
helper's selected account and the credential's repository access and permissions.

Clone URLs through og so destination, authentication, and registration share one
boundary: `og clone <registered-alias>` or `og clone --reference
https://github.com/owner/repo.git`. Registered project remotes are verified
against Git's effective fetch and push URLs before credentials are resolved.
Archived projects can read and fast-forward their known default branch but cannot
push, tag, mutate PRs, or perform branch cleanup.

## MCP servers

`og` and `skill` provide typed stdio MCP servers. `og mcp` combines local
project discovery, read-only source search/inspection, and guarded forge
workflows. Project discovery and source inspection work without forge credentials
or network availability:

```json
{
  "mcpServers": {
    "organon-og": { "command": "og", "args": ["mcp"] },
    "organon-skill": { "command": "skill", "args": ["mcp"] }
  }
}
```

Use `project_get` or `project_list` to discover the configured project record,
including `worktree`. MCP `checkout_open({"project":"example","branch":"feature/x"})`
prepares a checkout. Push, pull, PR operations, source tools, and current-checkout
repository inspection accept required `project` and optional `branch`; a branch
selects only an already prepared checkout. Without it they use the registered
checkout. Explicit PR IDs and commit comparisons remain project-scoped. In
worktree mode `pr_merge` requires an explicit branch; a linked `pr_merge` also
requires `pr_id`. Repeat `project`, `branch`, `pr_id`, and the same
mode for cleanup or receipt recovery. Its branch must match the PR head. Source
paths remain contained within the selected checkout. The MCP server initializes
forge configuration on its first forge call and retains that result for its lifetime.

`skill mcp` exposes `skill_list`, `skill_find`, and `skill_get`. With no project
argument it searches only global skill directories. With an exact registered
alias, project-local skills take priority over global skills. Results use stable
source labels such as `project:.agents` instead of discovery-root paths.
`skill_find` accepts one natural-language `query` and an optional `limit`, then
ranks token matches across skill names, descriptions, and categories.
The CLI `skill find` command uses the same query validation, defaults, limits,
and ranking behavior.
Individual `SKILL.md` files larger than 1 MiB are rejected before parsing.

`og mcp` exposes typed project discovery, read-only `source_list`,
`source_search`, `source_symbols`, `source_read`, `repo_status`,
`repo_commits`, `repo_compare`, and `repo_diff`, plus auth, clone, push, pull, PR
create/find, PR get/modify/comment/checks/log/failures, and policy-controlled
`pr_merge`. `source_search(project, pattern, limit?)` accepts a ripgrep
regular-expression pattern as one argument; Organon controls all rg flags and
the registered checkout root. `repo_diff(project, path?)` returns the tracked
unified diff from the local default-branch merge base through the working tree,
along with file summaries and untracked paths. It does not fetch, and it bounds
the patch to the standard tool-output limit. `source_list` browses direct
children of a directory; `repo_status` separates staged, unstaged, untracked,
and conflicted paths. `repo_commits` lists HEAD or local origin default-branch
history, and `repo_compare` compares two full commit IDs without including
working-tree changes. Create and modify are typed MCP-only because their
user-controlled title/body fields may contain multiline free text; exposing
those bodies through shell CLI arguments would reintroduce quoting and
escaping ambiguity. `pr_merge` remains available through both typed MCP and
`og pr merge` because its inputs are structured short scalar flags; agents
should default to MCP, and both adapters call the identical shared merge domain operation.

Merge callers consume `approval_policy` independently of `snapshot.execution_mode`,
and the structured result fields `status`, `retryable`,
`next_action`, `completion`, `detail`, `action_id`, `inbox_url`,
`receipt_error`, `cleanup_error`, and
`snapshot`. Direct policy omits approval metadata and uses `blocked`, `failed`,
and `executed` as described above. The remaining approval lifecycle guidance
applies to `approval_policy=impri`. The `action_id` is audit/web identification only. Surface the inbox
and wait for pending actions; `retry_same_request` means repeat the exact same
project, PR ID, and mode request; treat executed with no receipt or cleanup
error as complete. Repeating the same request after rejection or expiry creates
a replacement approval, while terminal execution failure ends only that
approval action and needs new approval for a later merge attempt. The local
`unavailable` status means approval state is unknown, no forge call was made,
and the same request is retryable. An executed result with `receipt_error` uses
`repair_receipt` and is repeated only to repair the Impri receipt, never to
merge again. An executed result with `cleanup_error` uses
`retry_same_request`; it reports that the forge merge is complete and cleanup
must finish without another forge call. Completion means executed with neither
receipt nor cleanup error.
MCP current-
branch workflows use the registered checkout's current branch. Force push uses
force-with-lease and is rejected on the default branch. Pull retains the CLI's
guarded closed-PR branch cleanup. A positive PR ID selects a branch-free remote
operation; `pr_get`, modify, comment, checks, log, and failures use the current
branch when the ID is omitted. Tag remains CLI-only. Start a new `og` process after
changing `og.toml`. Run
`<tool> mcp --help` for each server's tool list and configuration details.

## Pi extensions

Pi's only native Organon package is `@tta-lab/pi-src`, which replaces Pi's
built-in `read` and `edit` with symbol-aware operations and exact multi-edit
batches. Pi accesses project discovery and forge workflows through its existing
`og mcp` integration; Organon does not ship a Pi bridge for those tools. See
[`pi/README.md`](pi/README.md) for pi-src installation, platforms, development,
and release guidance.

## Why

AI agents that work via shell commands (like logos) can't do multiline file edits. Every existing edit tool uses structured JSON parameters — `{"path":"file","edits":[{"oldText":"...","newText":"..."}]}` — which requires a tool-calling protocol, not shell.

Organon solves this by replacing text matching with **symbol targeting**. The LLM doesn't need to reproduce the old code — it asks for the symbol tree, picks an ID, and pipes the new code via a single heredoc. One stdin arg instead of two JSON fields.

## Install

`og mcp` source search and `make test` require ripgrep (`rg`) on `PATH`.
Install it with `brew install ripgrep` on macOS or `sudo apt-get install ripgrep`
on Debian/Ubuntu.

### Homebrew

```bash
brew install tta-lab/ttal/organon
```

### From source

```bash
CGO_ENABLED=0 go install github.com/tta-lab/organon/cmd/src@latest
CGO_ENABLED=0 go install github.com/tta-lab/organon/cmd/skill@latest
CGO_ENABLED=0 go install github.com/tta-lab/organon/cmd/og@latest
CGO_ENABLED=0 go install github.com/tta-lab/organon/cmd/nd-playlist@latest
```

### From release

Download binaries from [GitHub Releases](https://github.com/tta-lab/organon/releases).

On Windows x64, extract `og.exe` from the Windows ZIP and make Git for Windows
and `rg.exe` available on `PATH`. Use the Windows user's
`%USERPROFILE%\.config\ttal\projects.toml` for the project registry, with Windows
checkout paths. Configure your MCP client to run `og.exe` with the `mcp` argument.

## How it fits

```
temenos (sandbox)
├── organon tools (pre-installed)
│   ├── src    ← structure-aware file read/edit
│   ├── skill  ← skill discovery
│   └── og     ← project discovery plus guarded Git and forge operations
├── standard tools (cat, ls, grep)
└── user code

logos (agent loop)
├── LLM writes: $ src main.go --tree
├── temenos executes in sandbox
├── output fed back to LLM
└── LLM writes: $ src replace main.go -s bK <<'EOF' ... EOF
```

## Design

- **Small cores, thin adapters** — CLI and MCP commands share typed internal
  services instead of duplicating business rules. Most commands parse, act,
  and exit; `og` composes its credentials and policy in the calling process.
- **Stdin for content** — new code goes through heredoc. One multiline arg, not two.
- **2-char IDs** — base62 identifiers for symbols/sections, same system as [flicknote](https://github.com/tta-lab/flicknote).
- **Tree-sitter** — syntax-level AST parsing. No LSP server needed.
- **Language detection** — from file extension. No `--language` flag.

## The name

Aristotle's *Organon* (ὄργανον, "instrument") was his collected works on logic — the toolkit that made reasoning possible. These tools are the instruments through which logos reasons about code.

| Project | Role |
|---------|------|
| [temenos](https://github.com/tta-lab/temenos) | The boundary — sandbox isolation |
| [logos](https://github.com/tta-lab/logos) | The reason — agent loop |
| **organon** | The instruments — perception and action |

## License

Apache-2.0
