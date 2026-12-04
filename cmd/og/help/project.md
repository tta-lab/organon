Manage registered projects and discover local reference repositories.

  og project list
  og project find <query>...
  og project get <project-reference>
  og project resolve <project-reference-or-path>
  og project checkout-open <project> <branch>
  og project checkout-resolve <project> <branch>
  og project resolve-worktree <absolute-directory>
  og project jump <project-reference|org/repo>

Successful registered-project results use the canonical configured alias.
`resolve` outputs structured JSON identity/path data and `jump` emits only a
path suitable for shell navigation. `og project` never clones a repository.

`checkout-open` prepares a branch from local refs; `checkout-resolve` only selects
a ready branch. Both emit one JSON object with project, branch and physical path.
Worktree mode is configured per project, and may run `.og/worktree-init.sh` from
the local origin default commit. Failed or unknown initialization preserves the
checkout for inspection; only a confirmed failure is retried on explicit open.
