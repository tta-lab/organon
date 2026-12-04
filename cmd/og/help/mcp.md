Serve typed project discovery and forge tools over stdio MCP. Project discovery
uses local registry/reference state and does not require forge credentials or
network availability. Repository operations accept a
case-insensitive project reference: canonical alias, checkout basename, or
remote repository basename. Exact alias matches take priority; ambiguous and
unknown references fail safely and point to `og project find` or `og project list`.
`clone` accepts exactly one of a registered project reference or an HTTP(S) URL.
URL mode may use an optional new `alias` or the `reference` flag. `checkout_open`
prepares a project and branch. Push, pull, PR operations, source tools, and
current-checkout repository inspection use required `project` and optional
`branch`; a supplied branch selects an already prepared checkout without switching.
In worktree mode a merge requires an explicit branch. For a linked merge supply
an explicit PR ID and repeat project, branch, PR ID,
and mode for recovery. The branch must match the PR head.

Source tools are strictly read-only and closed-world. Their `project` selector
accepts a registered reference or the exact absolute path of a registered
checkout. `path` is repository-relative and cannot escape through `..` or a
symlink. Search takes a `pattern` in ripgrep regex syntax and returns path,
line, column, and text for at most 50 matches by default (maximum 200). It reports
`truncated` when more matches exist. Results use ripgrep traversal order without
a global path sort. An empty match list is success.
`source_list` returns direct children of the current checkout, including
untracked and ignored entries, in name order. It omits the root `.git` entry
and returns at most 200 entries with `truncated` if more exist. Symlinks are
identified but not followed in the listing; explicit paths still cannot
escape the registered checkout.
`source_read` is text-only; image and binary files produce errors (the `src`
JSON CLI retains its Pi media result). It uses one-indexed line `offset` and
optional `limit`, with `next_offset` for continuation; returned content is capped by the shared
2,000-line/50-KB read window.

The MCP server loads the local project registry at startup. It initializes forge
configuration and service state on the first forge tool call, then retains that
result (including an initialization error) for its lifetime. Get, modify,
comment, checks, and merge accept an optional positive PR ID. An omitted ID
uses the selected checkout's current branch. Structured results return the canonical alias.
Unlike the shell `og pr` command, this typed interface also exposes
`pr_create` and `pr_modify` for pull-request mutations.

Tools:

  checkout_open           # prepare a project branch checkout
  project_list            # list registered projects, optionally archived
  project_find            # find active projects and local references
  project_get             # get one registered project by exact reference

  source_search           # bounded ripgrep regex search in a registered checkout
  source_list             # direct children of a checkout directory
  source_symbols          # depth-two code symbols or Markdown headings with opaque IDs
  source_read             # bounded text read by path or symbol/section ID

  repo_status             # branch, HEAD, and staged/unstaged/untracked/conflicted paths
  repo_commits            # recent commits from HEAD or local origin default branch
  repo_compare            # bounded patch and file summary between exact commit IDs
  repo_diff               # default-branch merge-base through current working tree

  auth_status             # inspect secret-free forge authentication state
  clone                   # clone registered project reference or URL
  push                    # push current branch; optional force-with-lease
  pull                    # run the complete guarded CLI pull workflow
  pr_create               # push current branch and create its pull request
  pr_find                 # find a pull request for the current branch
  pr_get                  # get by ID, or view current branch PR (CI only for Forgejo)
  pr_modify               # replace title and/or body
  pr_edit_body            # exact oldText/newText body edits
  pr_comment              # create a pull request comment
  pr_checks               # inspect Forgejo pull request checks
  pr_merge                # request a policy-controlled squash merge
  issue_list              # list issues (open by default)
  issue_search            # search repository issues (all states by default)
  issue_get               # get an explicit issue ID
  issue_comments          # page issue comments, oldest first
  issue_create            # create with required title and body
  issue_update_title      # replace only a title
  issue_replace_body      # replace only a body (empty clears it)
  issue_edit_body         # exact oldText/newText body edits
  issue_comment           # add an issue comment

Push, pull, create, find, and `pr_get` without an ID operate on the selected
checkout's current named branch. Force push is rejected on the default branch
and otherwise uses `--force-with-lease`. Pull fast-forwards the branch in a
linked worktree. The registered checkout also supports guarded closed-PR branch
cleanup.

Archived aliases remain readable. Their pull is restricted to fast-forwarding
the known default branch; push, tag, PR mutation/comment, and branch cleanup are
blocked. Registry additions are visible on the next tool call without
restarting this MCP process.

GitHub merge and CI are unsupported; Forgejo retains merge and CI status.
Logs and failure details are outside og.

The global `[merge]` setting in `~/.config/ttal/og.toml` selects approval policy:

```toml
[merge]
approval = "none" # direct execution; omitted or "impri" requires web approval
```

`impri`, `none`, and `deny` govern Forgejo, with no per-project
overrides. `deny` rejects all merge requests, including dry-run, before contacting
Impri or a forge. Neither `deny` nor direct policy needs Impri configuration.
Direct policy makes no Impri requests and sends no notifications. A configured
Impri section still receives whole-file validation.
Both transports share eligibility checks and expected-head squash execution.
CI `success` or `not_configured` permits real execution; pending or unverifiable
CI returns `blocked`, `retryable=true`, and `next_action=retry_same_request`
immediately. CI `failure`/`error`, closed-unmerged/nonmergeable PRs, and changed
identity return `failed` with `next_action=none`. Resolve the condition before a
fresh request. Remote trust, forge protections, supported providers, and safe
checkout guards remain enforced.

Read `approval_policy` separately from `snapshot.execution_mode`. Direct results
have no action ID, inbox URL, or receipt. `--wait`/timeout retain validation but
wait only for Impri approval. Under `impri` and `none`, dry-run uses the
non-destructive mock without forge mutation or checkout changes. Real merge
removes matching local and origin head refs. It pulls the default branch in the
registered checkout. From a linked feature worktree, it removes the worktree
directory, including ignored files, and leaves the registered checkout alone.
For an `executed` result with `cleanup_error`, repeat the request with the same
checkout selector, **explicit PR ID**, and mode to finish cleanup. An observed
merged PR resumes cleanup, including after an uncertain provider response. Completion requires executed
with no receipt or cleanup error. Follow `next_action`, `completion`, and `detail`.

Under default `impri`, `pr_merge` requires an Impri web decision. Its input
takes a checkout selector, optional PR ID, dry-run flag,
and wait/timeout controls. The structured result
contains the immutable approved snapshot, action ID, status, and inbox URL; the
action ID is informational for audit/web identification, not an input.
Agents must show that URL and wait for approval rather than invoking forge
tooling directly. Follow the structured `next_action` and `completion` fields:
pending waits, an approved temporary failure repeats the same request,
executed is complete only when `receipt_error` and `cleanup_error` are absent,
an executed `cleanup_error` means the forge merge and receipt are complete but
checkout cleanup remains, and the same request is safe to repeat without a
second forge merge. An `unavailable` result means Impri state is unknown and
the same request retries without a forge call. Repeating after terminal
rejection or expiry creates a replacement approval even if the PR is unchanged;
terminal execution failure ends only that approval and needs new approval for a
later attempt. `receipt_error` retries only to repair the receipt. If
an execute_failed receipt write fails, the result remains approved and repetition
revalidates/reports it. Real mode is
squash-only and permits CI state `success` or `not_configured`; pending remains
retryable and unknown/unverifiable CI fails closed. The CLI also supports merge because
its flags are short scalars; create/modify remain typed MCP-only to avoid
multiline shell quoting ambiguity, and both merge adapters share this gate.

Tag and raw provider access are not exposed. Telegram, webhooks, a daemon,
and API-key provisioning/rotation are outside this version. Real merge
performs its cleanup automatically.

Issue operations support GitHub and Forgejo only; generic remotes fail before a
provider request. Every explicit issue ID rejects pull requests. Issue writes
are MCP-only and do not retry uncertain create/comment requests. `issue_edit_body`
and `pr_edit_body` share the `edits: [{"oldText": "old", "newText": "new"}]`
envelope. Both read the current body then require every `oldText` to match
exactly once in that same body; duplicate, missing, ambiguous, nested, overlapping, and no-op
edits fail before one body write. The batch and every `oldText` must be nonempty;
empty `newText` deletes. Matching preserves whitespace and line endings exactly.
For `pr_edit_body`, omit `pr_id` to use the current branch or supply a positive
ID independently of the branch. The PR title and comments stay unchanged.
Uncertain writes are not automatically retried; an error after an attempted
write does not guarantee rollback. Concurrent remote body edits can still race.

For GitHub, `auth_status` reports the credential source as `git-credential`.
Use an authorized read to verify access to the repository.

Example MCP client configuration:

```json
{
  "mcpServers": {
    "organon-og": {
      "command": "og",
      "args": ["mcp"]
    }
  }
}
```
