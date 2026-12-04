package og

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/tta-lab/organon/internal/gitutil"
	"github.com/tta-lab/organon/internal/project"
)

// Checkout is the machine-readable identity of a selected project checkout.
type Checkout struct {
	Project string `json:"project"`
	Branch  string `json:"branch"`
	Path    string `json:"path"`
}

const (
	checkoutRunning  = "running"
	checkoutFailed   = "failed"
	checkoutReady    = "ready"
	checkoutCreating = "creating"
)

type checkoutState struct {
	Branch string `json:"branch"`
	Path   string `json:"path"`
	Stage  string `json:"stage"`
}

//nolint:gocyclo // State validation and error handling are kept together.
func checkoutEntry(
	ctx context.Context, store *project.Store, ref, branch string,
) (project.Entry, string, string, string, error) {
	if ref == "" || filepath.IsAbs(ref) {
		return project.Entry{}, "", "", "", fmt.Errorf("project must be a registered project reference")
	}
	e, err := store.Resolve(ref)
	if err != nil {
		return e, "", "", "", err
	}
	if e.Archived || e.Reference {
		return e, "", "", "", fmt.Errorf("project must be active")
	}
	if branch == "" || strings.HasPrefix(branch, "-") || strings.Contains(branch, "@{") {
		return e, "", "", "", fmt.Errorf("invalid branch %q", branch)
	}
	if _, err := controlledGitOutput(ctx, e.Path, "check-ref-format", "refs/heads/"+branch); err != nil {
		return e, "", "", "", fmt.Errorf("invalid branch %q", branch)
	}
	root, err := controlledGitOutput(ctx, e.Path, "rev-parse", "--show-toplevel")
	if err != nil || !sameRealPath(root, e.Path) {
		return e, "", "", "", fmt.Errorf("registered checkout is not a Git root")
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return e, "", "", "", err
	}
	e.Path = root
	common, err := gitCommonDir(ctx, root)
	if err != nil {
		return e, "", "", "", err
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return e, "", "", "", err
	}
	base, ok := defaultBranch(ctx, root)
	if !ok {
		if e.Worktree {
			return e, "", "", "", fmt.Errorf("local origin default branch is unknown")
		}
		base = ""
	}
	sum := sha256.Sum256([]byte(branch))
	id := hex.EncodeToString(sum[:])
	path := filepath.Join(filepath.Dir(root), ".og-worktrees", filepath.Base(root)+"-"+id)
	return e, base, path, filepath.Join(common, "og-checkouts", id+".json"), nil
}

func readCheckoutState(path string) (checkoutState, error) {
	var s checkoutState
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}
func checkoutInitPending(path string) (bool, error) {
	_, err := os.Lstat(path + ".running")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
func markCheckoutInitPending(path string) error {
	f, err := os.OpenFile(path+".running", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = f.Sync()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syncCheckoutDirectory(filepath.Dir(path))
}
func clearCheckoutInitPending(path string) error {
	if err := os.Remove(path + ".running"); err != nil {
		return err
	}
	return syncCheckoutDirectory(filepath.Dir(path))
}

func writeCheckoutState(path string, s checkoutState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return syncCheckoutDirectory(filepath.Dir(path))
}

// ResolveCheckout selects an already prepared branch without mutating it.
func ResolveCheckout(ctx context.Context, store *project.Store, ref, branch string) (Checkout, error) {
	return resolveCheckout(ctx, store, ref, branch, false)
}

// ResolveCheckoutForMerge permits a detached managed root for cleanup recovery.
func ResolveCheckoutForMerge(ctx context.Context, store *project.Store, ref, branch string) (Checkout, error) {
	return resolveCheckout(ctx, store, ref, branch, true)
}

// ResolveOrdinaryMergeRecovery selects the registered default checkout after partial merge cleanup.
// The caller must verify the explicit PR is merged and its head matches branch before side effects.
func ResolveOrdinaryMergeRecovery(ctx context.Context, store *project.Store, ref, branch string) (Checkout, error) {
	e, base, _, _, err := checkoutEntry(ctx, store, ref, branch)
	if err != nil {
		return Checkout{}, err
	}
	if e.Worktree || base == "" || branch == base {
		return Checkout{}, fmt.Errorf("ordinary merge recovery requires a feature branch and known default")
	}
	current, err := controlledGitOutput(ctx, e.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || current != base {
		return Checkout{}, fmt.Errorf("registered checkout is not on the known default branch")
	}
	return Checkout{e.Alias, branch, e.Path}, nil
}

//nolint:gocyclo // State validation and error handling are kept together.
func resolveCheckout(ctx context.Context, store *project.Store, ref, branch string, detached bool) (Checkout, error) {
	e, base, path, statePath, err := checkoutEntry(ctx, store, ref, branch)
	if err != nil {
		return Checkout{}, err
	}
	if !e.Worktree || branch == base {
		path = e.Path
	} else {
		s, err := readCheckoutState(statePath)
		if err == nil && s.Branch == branch && s.Path == path {
			pending, pendingErr := checkoutInitPending(statePath)
			if pendingErr != nil {
				return Checkout{}, pendingErr
			}
			if pending || s.Stage == checkoutRunning {
				return Checkout{}, fmt.Errorf("initializer outcome unknown at %q; inspect before recovery", path)
			}
		}
		if err != nil || s.Branch != branch || s.Path != path || s.Stage != checkoutReady {
			return Checkout{}, fmt.Errorf("checkout %q is not ready at %q", branch, path)
		}
		root, owner, err := ResolveWorktree(ctx, path, store)
		if err != nil || owner.Alias != e.Alias || !sameRealPath(root, path) {
			return Checkout{}, fmt.Errorf("managed checkout %q is missing or not owned by project", path)
		}
	}
	current, err := controlledGitOutput(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || current != branch {
		if !detached || path == e.Path || err == nil {
			return Checkout{}, fmt.Errorf("checkout %q is not on branch %q", path, branch)
		}
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return Checkout{}, err
	}
	return Checkout{e.Alias, branch, path}, nil
}

// OpenCheckout prepares a checkout using only local refs and a trusted default-branch initializer.
//
//nolint:gocyclo // State validation and error handling are kept together.
func OpenCheckout(ctx context.Context, store *project.Store, ref, branch string) (Checkout, error) {
	e, base, path, statePath, err := checkoutEntry(ctx, store, ref, branch)
	if err != nil {
		return Checkout{}, err
	}
	if err = os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		return Checkout{}, err
	}
	unlock, err := lockCheckout(ctx, filepath.Join(filepath.Dir(statePath), "open.lock"))
	if err != nil {
		return Checkout{}, err
	}
	defer unlock()
	if !e.Worktree || branch == base {
		cur, _ := controlledGitOutput(ctx, e.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
		if cur != branch {
			status, err := controlledGitOutput(ctx, e.Path, "status", "--porcelain", "--untracked-files=all")
			if err != nil {
				return Checkout{}, err
			}
			if status != "" {
				return Checkout{}, fmt.Errorf("registered checkout has uncommitted changes")
			}
			if err = prepareBranch(ctx, e.Path, branch, base); err != nil {
				return Checkout{}, err
			}
			if err = runGit(ctx, e.Path, "switch", "--", branch); err != nil {
				return Checkout{}, err
			}
		}
		return ResolveCheckout(ctx, store, ref, branch)
	}
	s, err := readCheckoutState(statePath)
	if errors.Is(err, os.ErrNotExist) {
		records, err := worktreeRecords(ctx, e.Path)
		if err != nil {
			return Checkout{}, err
		}
		for _, r := range records {
			if r.branch == "refs/heads/"+branch {
				return Checkout{}, fmt.Errorf("branch %q is checked out in %q", branch, r.path)
			}
		}
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return Checkout{}, fmt.Errorf("managed path %q already exists", path)
		}
		s = checkoutState{branch, path, checkoutCreating}
		if err = writeCheckoutState(statePath, s); err != nil {
			return Checkout{}, err
		}
	} else if err != nil {
		return Checkout{}, err
	} else if s.Branch != branch || s.Path != path {
		return Checkout{}, fmt.Errorf("invalid checkout ownership record")
	}
	pending, pendingErr := checkoutInitPending(statePath)
	if pendingErr != nil {
		return Checkout{}, pendingErr
	}
	if pending {
		return Checkout{}, fmt.Errorf("initializer outcome unknown at %q; inspect before recovery", path)
	}
	if s.Stage == checkoutReady {
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			records, recordErr := worktreeRecords(ctx, e.Path)
			if recordErr != nil {
				return Checkout{}, recordErr
			}
			for _, record := range records {
				if record.path == path || record.branch == "refs/heads/"+branch {
					return Checkout{}, fmt.Errorf("checkout or branch still recorded in %q", record.path)
				}
			}
			s.Stage = checkoutCreating
			if err = writeCheckoutState(statePath, s); err != nil {
				return Checkout{}, err
			}
		} else if statErr != nil {
			return Checkout{}, statErr
		}
	}
	if s.Stage == checkoutCreating {
		// The OG lock proves ownership if interrupted before the next stage.
		records, err := worktreeRecords(ctx, e.Path)
		if err != nil {
			return Checkout{}, err
		}
		found := false
		for _, r := range records {
			if r.branch == "refs/heads/"+branch && r.path != path {
				return Checkout{}, fmt.Errorf("branch %q is checked out in %q", branch, r.path)
			}
			if r.path == path {
				found = true
			}
		}
		if found {
			root, owner, resolveErr := ResolveWorktree(ctx, path, store)
			if resolveErr != nil || owner.Alias != e.Alias || !sameRealPath(root, path) {
				return Checkout{}, fmt.Errorf("checkout creation outcome at %q is unknown", path)
			}
			current, branchErr := controlledGitOutput(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD")
			status, statusErr := controlledGitOutput(ctx, path, "status", "--porcelain",
				"--untracked-files=all", "--ignore-submodules=none")
			if branchErr != nil || current != branch || statusErr != nil || status != "" {
				return Checkout{}, fmt.Errorf(
					"checkout creation outcome at %q is unknown; checkout is incomplete or modified", path)
			}
			reason, err := os.ReadFile(filepath.Join(gitDirForWorktree(ctx, path), "locked"))
			if err != nil || strings.TrimSuffix(string(reason), "\n") != "og checkout "+branch {
				return Checkout{}, fmt.Errorf("checkout creation outcome at %q is unknown", path)
			}
		} else {
			if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return Checkout{}, fmt.Errorf("managed path %q already exists", path)
			}
			if err = prepareBranch(ctx, e.Path, branch, base); err != nil {
				return Checkout{}, err
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return Checkout{}, err
			}
			err = runGit(ctx, e.Path, "worktree", "add", "--lock", "--reason", "og checkout "+branch, "--", path, branch)
			if err != nil {
				return Checkout{}, err
			}
		}
		s.Stage = "created"
		if err = writeCheckoutState(statePath, s); err != nil {
			return Checkout{}, err
		}
	}
	if s.Stage == "created" || s.Stage == checkoutFailed {
		if _, _, err = ResolveWorktree(ctx, path, store); err != nil {
			return Checkout{}, err
		}
		current, branchErr := controlledGitOutput(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD")
		if branchErr != nil || current != branch {
			return Checkout{}, fmt.Errorf("checkout %q is not on branch %q", path, branch)
		}
		// Unlock before initialization; state remains sufficient to resume a known pre-init interruption.
		if err = unlockCheckoutCreation(ctx, e.Path, path, branch); err != nil {
			return Checkout{}, err
		}
		script, err := checkoutInitScript(ctx, e.Path, base)
		if err != nil {
			return Checkout{}, err
		}
		if script != nil {
			shell, lookupErr := exec.LookPath("sh")
			if lookupErr != nil {
				return Checkout{}, fmt.Errorf("initializer shell unavailable at %q: %w", path, lookupErr)
			}
			s.Stage = checkoutRunning
			if err = writeCheckoutState(statePath, s); err != nil {
				return Checkout{}, err
			}
			if err = markCheckoutInitPending(statePath); err != nil {
				return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, err)
			}
			cmd := exec.CommandContext(ctx, shell)
			cmd.Dir = path
			cmd.Stdin = bytes.NewReader(script)
			var out limitedOutput
			cmd.Stdout = &out
			cmd.Stderr = &out
			if startErr := cmd.Start(); startErr != nil {
				s.Stage = checkoutFailed
				if stateErr := writeCheckoutState(statePath, s); stateErr != nil {
					return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, stateErr)
				}
				if clearErr := clearCheckoutInitPending(statePath); clearErr != nil {
					return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, clearErr)
				}
				return Checkout{}, fmt.Errorf("initializer could not start at %q: %w", path, startErr)
			}
			err = cmd.Wait()
			if err != nil {
				if ctx.Err() != nil {
					return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, ctx.Err())
				}
				var exit *exec.ExitError
				if errors.As(err, &exit) && exit.Exited() {
					s.Stage = checkoutFailed
					if e := writeCheckoutState(statePath, s); e != nil {
						return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, e)
					}
					if clearErr := clearCheckoutInitPending(statePath); clearErr != nil {
						return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, clearErr)
					}
					return Checkout{}, fmt.Errorf("initializer failed at %q: %w: %s", path, err, out.String())
				}
				return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, err)
			}
		}
		s.Stage = checkoutReady
		if err = writeCheckoutState(statePath, s); err != nil {
			return Checkout{}, fmt.Errorf("initializer outcome unknown at %q: %w", path, err)
		}
		if script != nil {
			if err = clearCheckoutInitPending(statePath); err != nil {
				return Checkout{}, fmt.Errorf("initializer completion at %q requires inspection: %w", path, err)
			}
		}
	}
	if s.Stage == checkoutRunning {
		return Checkout{}, fmt.Errorf("initializer outcome unknown at %q; inspect before recovery", path)
	}
	return ResolveCheckout(ctx, store, ref, branch)
}
func gitDirForWorktree(ctx context.Context, path string) string {
	p, _ := controlledGitOutput(ctx, path, "rev-parse", "--path-format=absolute", "--git-dir")
	return p
}
func prepareBranch(ctx context.Context, dir, branch, base string) error {
	if _, err := controlledGitOutput(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return nil
	}
	start := "refs/remotes/origin/" + branch
	if _, err := controlledGitOutput(ctx, dir, "show-ref", "--verify", "--quiet", start); err != nil {
		if base == "" {
			return fmt.Errorf("local origin default branch is unknown")
		}
		start = "refs/remotes/origin/" + base
	}
	if _, err := controlledGitOutput(ctx, dir, "rev-parse", "--verify", start+"^{commit}"); err != nil {
		return fmt.Errorf("local starting ref %q unavailable", start)
	}
	return runGit(ctx, dir, "branch", "--no-track", "--", branch, start)
}
func checkoutInitScript(ctx context.Context, dir, base string) ([]byte, error) {
	ref := "refs/remotes/origin/" + base
	commit, err := controlledGitOutput(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return nil, err
	}
	line, err := controlledGitOutput(ctx, dir, "ls-tree", commit, "--", ".og/worktree-init.sh")
	if err != nil {
		return nil, err
	}
	if line == "" {
		return nil, nil
	}
	if !strings.HasPrefix(line, "100644 blob ") && !strings.HasPrefix(line, "100755 blob ") {
		return nil, fmt.Errorf("initializer in %s must be a regular file", ref)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "show", commit+":.og/worktree-init.sh")
	cmd.Env = gitutil.AnonymousGitEnv(os.Environ())
	return cmd.Output()
}

type limitedOutput struct{ bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len() < 8192 {
		k := 8192 - b.Len()
		if len(p) > k {
			p = p[:k]
		}
		_, _ = b.Buffer.Write(p)
	}
	return n, nil
}

func unlockCheckoutCreation(ctx context.Context, repo, path, branch string) error {
	records, err := worktreeRecords(ctx, repo)
	if err != nil {
		return err
	}
	for _, r := range records {
		if sameRealPath(r.path, path) {
			if !r.locked {
				return nil
			}
			reason, err := os.ReadFile(filepath.Join(gitDirForWorktree(ctx, path), "locked"))
			if err != nil || strings.TrimSuffix(string(reason), "\n") != "og checkout "+branch {
				return fmt.Errorf("worktree %q has a non-OG lock; inspect it before continuing", path)
			}
			return runGit(ctx, repo, "worktree", "unlock", path)
		}
	}
	return fmt.Errorf("worktree %q is missing from Git records", path)
}

// RequireDefaultCheckout guards implicit branch operations in worktree mode.
func RequireDefaultCheckout(ctx context.Context, entry project.Entry) error {
	if !entry.Worktree {
		return nil
	}
	base, ok := defaultBranch(ctx, entry.Path)
	if !ok {
		return fmt.Errorf("local origin default branch is unknown")
	}
	current, err := controlledGitOutput(ctx, entry.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || current != base {
		return fmt.Errorf("project %q requires an explicit branch for feature checkout operations", entry.Alias)
	}
	return nil
}
