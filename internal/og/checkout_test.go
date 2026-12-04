package og

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tta-lab/organon/internal/gitprovider"
	"github.com/tta-lab/organon/internal/ogconfig"
	"github.com/tta-lab/organon/internal/project"
)

func checkoutFixture(t *testing.T, enabled bool, script string) (string, *project.Store, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	repo := filepath.Join(dir, "repo")
	gitRun(t, dir, "init", "-q", "-b", "main", repo)
	gitRun(t, repo, "config", "user.email", "fixture@example.test")
	gitRun(t, repo, "config", "user.name", "Fixture")
	if script != "" {
		if err := os.MkdirAll(filepath.Join(repo, ".og"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, ".og", "worktree-init.sh"), []byte(script), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "tracked"), []byte("base"), 0644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-qm", "base")
	sha := gitOut(t, repo, "rev-parse", "HEAD")
	gitRun(t, repo, "update-ref", "refs/remotes/origin/main", sha)
	gitRun(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	registry := filepath.Join(dir, "projects.toml")
	data := fmt.Sprintf("[test]\npath = %q\nremote = %q\nworktree = %t\n", repo, "https://example.test/a/b.git", enabled)
	if err := os.WriteFile(registry, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return repo, project.NewStore(registry), sha
}
func countFile(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run\n")
}

//nolint:gocyclo // State validation and error handling are kept together.
func TestCheckoutInitStages(t *testing.T) {
	repo, store, base := checkoutFixture(t, true, "echo run >> invocation-count\nif [ ! -e allow ]; then touch allow; exit 1; fi\n") //nolint:lll // Fixture data is kept together.
	gitRun(t, repo, "branch", "feature/existing")
	gitRun(t, repo, "switch", "feature/existing")
	gitRun(t, repo, "commit", "--allow-empty", "-qm", "feature")
	tip := gitOut(t, repo, "rev-parse", "HEAD")
	gitRun(t, repo, "switch", "main")
	_, err := OpenCheckout(context.Background(), store, "test", "feature/existing")
	if err == nil || !strings.Contains(err.Error(), "initializer failed") {
		t.Fatalf("first: %v", err)
	}
	e, _, path, state, err := checkoutEntry(context.Background(), store, "test", "feature/existing")
	_ = e
	_ = state
	if err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, path, "rev-parse", "HEAD"); got != tip || got == base {
		t.Fatalf("existing tip moved: %s", got)
	}
	if countFile(t, filepath.Join(path, "invocation-count")) != 1 {
		t.Fatal("missing first invocation")
	}
	if _, err = ResolveCheckout(context.Background(), store, "test", "feature/existing"); err == nil {
		t.Fatal("failure resolved as ready")
	}
	result, err := OpenCheckout(context.Background(), store, "test", "feature/existing")
	if err != nil {
		t.Fatal(err)
	}
	if result.Path != path || countFile(t, filepath.Join(path, "invocation-count")) != 2 {
		t.Fatal("retry did not resume")
	}
	if _, err = OpenCheckout(context.Background(), store, "test", "feature/existing"); err != nil {
		t.Fatal(err)
	}
	if countFile(t, filepath.Join(path, "invocation-count")) != 2 {
		t.Fatal("ready replay ran initializer")
	}
	records, err := worktreeRecords(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.path == path && r.locked {
			t.Fatal("ready worktree locked")
		}
	}
}
func TestCheckoutCreationRecoveryAndForeignLock(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "echo run >> count\n")
	ctx := context.Background()
	_, _, path, state, err := checkoutEntry(ctx, store, "test", "feat/resume")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(state), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "branch", "feat/resume", "refs/remotes/origin/main")
	if err = writeCheckoutState(state, checkoutState{"feat/resume", path, "creating"}); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "worktree", "add", "--lock", "--reason", "og checkout feat/resume", path, "feat/resume")
	if _, err = OpenCheckout(ctx, store, "test", "feat/resume"); err != nil {
		t.Fatal(err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("setup count")
	}
	gitRun(t, repo, "worktree", "lock", "--reason", "admin", path)
	if err = writeCheckoutState(state, checkoutState{"feat/resume", path, "created"}); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenCheckout(ctx, store, "test", "feat/resume"); err == nil || !strings.Contains(err.Error(), "non-OG lock") { //nolint:lll // Fixture data is kept together.
		t.Fatalf("foreign lock: %v", err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("foreign lock reran setup")
	}
	records, err := worktreeRecords(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	locked := false
	for _, record := range records {
		if record.path == path {
			locked = record.locked
		}
	}
	if !locked {
		t.Fatal("foreign lock was removed")
	}
}
func TestCheckoutUnknownAndConcurrent(t *testing.T) {
	_, store, _ := checkoutFixture(t, true, "echo run >> count\nexec sleep 10\n")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := OpenCheckout(ctx, store, "test", "feat/unknown")
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown: %v", err)
	}
	_, _, path, _, err := checkoutEntry(context.Background(), store, "test", "feat/unknown")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = OpenCheckout(context.Background(), store, "test", "feat/unknown"); err == nil || !strings.Contains(err.Error(), "unknown") { //nolint:lll // Fixture data is kept together.
		t.Fatalf("retry: %v", err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("unknown reran initializer")
	}
	_, err = ResolveCheckout(context.Background(), store, "test", "feat/unknown")
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown resolve: %v", err)
	}
	_, store, _ = checkoutFixture(t, true, "echo run >> count\nsleep 0.2\n")
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := OpenCheckout(context.Background(), store, "test", "feat/concurrent")
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	_, _, path, _, err = checkoutEntry(context.Background(), store, "test", "feat/concurrent")
	if err != nil {
		t.Fatal(err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("concurrent initializer ran twice")
	}
}
func TestCheckoutStartsAtOriginDefault(t *testing.T) {
	repo, store, base := checkoutFixture(t, true, "")
	gitRun(t, repo, "switch", "-c", "different")
	gitRun(t, repo, "commit", "--allow-empty", "-qm", "other")
	if gitOut(t, repo, "rev-parse", "HEAD") == base {
		t.Fatal("fixture must differ")
	}
	out, err := OpenCheckout(context.Background(), store, "test", "new/feature")
	if err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, out.Path, "rev-parse", "HEAD"); got != base {
		t.Fatalf("got %s want origin %s", got, base)
	}
}

func TestCheckoutSuccessBeforeReadyPersistenceIsUnknown(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "echo run >> count\nchmod a-w \"$(git rev-parse --git-common-dir)/og-checkouts\"\n") //nolint:lll // Fixture data is kept together.
	_, err := OpenCheckout(context.Background(), store, "test", "success/unknown")
	_, _, path, state, stateErr := checkoutEntry(context.Background(), store, "test", "success/unknown")
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if chmodErr := os.Chmod(filepath.Dir(state), 0700); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("ready persistence failure: %v", err)
	}
	if _, err = OpenCheckout(context.Background(), store, "test", "success/unknown"); err == nil || !strings.Contains(err.Error(), "unknown") { //nolint:lll // Fixture data is kept together.
		t.Fatalf("unknown replay: %v", err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("unknown success replayed")
	}
	_ = repo
}

func TestCheckoutCreatedStageReleasesOnlyOwnLock(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "echo run >> count\n")
	ctx := context.Background()
	_, _, path, state, err := checkoutEntry(ctx, store, "test", "topic/created")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(state), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "branch", "topic/created", "refs/remotes/origin/main")
	gitRun(t, repo, "worktree", "add", "--lock", "--reason", "og checkout topic/created", path, "topic/created")
	if err = writeCheckoutState(state, checkoutState{"topic/created", path, "created"}); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenCheckout(ctx, store, "test", "topic/created"); err != nil {
		t.Fatal(err)
	}
	records, err := worktreeRecords(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.path == path && r.locked {
			t.Fatal("creation lock not released")
		}
	}
	if _, err = OpenCheckout(ctx, store, "test", "topic/created"); err != nil {
		t.Fatal(err)
	}
	if countFile(t, filepath.Join(path, "count")) != 1 {
		t.Fatal("setup repeated")
	}
}

func TestCheckoutRunsDefaultCommitInitializer(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "echo run >> trusted-count\n")
	gitRun(t, repo, "switch", "-c", "topic/trust")
	if err := os.WriteFile(filepath.Join(repo, ".og", "worktree-init.sh"), []byte("echo run >> untrusted-count\n"), 0644); err != nil { //nolint:lll // Fixture data is kept together.
		t.Fatal(err)
	}
	gitRun(t, repo, "add", ".og/worktree-init.sh")
	gitRun(t, repo, "commit", "-qm", "change initializer")
	gitRun(t, repo, "switch", "main")
	out, err := OpenCheckout(context.Background(), store, "test", "topic/trust")
	if err != nil {
		t.Fatal(err)
	}
	if countFile(t, filepath.Join(out.Path, "trusted-count")) != 1 || countFile(t, filepath.Join(out.Path, "untrusted-count")) != 0 { //nolint:lll // Fixture data is kept together.
		t.Fatal("wrong initializer")
	}
}

func TestOrdinaryCheckoutAndBusyBranch(t *testing.T) {
	repo, store, _ := checkoutFixture(t, false, "")
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(repo, "dirty"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenCheckout(ctx, store, "test", "topic/ordinary"); err == nil {
		t.Fatal("dirty switch succeeded")
	}
	if _, err := os.Stat(filepath.Join(repo, "dirty")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "dirty")); err != nil {
		t.Fatal(err)
	}
	out, err := OpenCheckout(ctx, store, "test", "topic/ordinary")
	if err != nil {
		t.Fatal(err)
	}
	if out.Path != repo {
		t.Fatalf("ordinary path = %q", out.Path)
	}
	if _, err = ResolveCheckout(ctx, store, "test", "main"); err == nil {
		t.Fatal("wrong branch resolved")
	}
	if _, err = ResolveCheckout(ctx, store, "test", "topic/ordinary"); err != nil {
		t.Fatal(err)
	}
}

//nolint:gocyclo // Exercises the complete retry and cleanup path.
func TestManagedMergeRetryAfterDetachAndBranchDeletion(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "fixture-token")
	repo, store, sha := checkoutFixture(t, true, "")
	gitRun(t, repo, "remote", "add", "origin", "https://example.test/a/b.git")
	out, err := OpenCheckout(context.Background(), store, "test", "topic/merge")
	if err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "update-ref", "refs/remotes/origin/topic/merge", sha)
	gitRun(t, out.Path, "switch", "--detach")
	gitRun(t, repo, "branch", "-D", "topic/merge")
	if _, err = ResolveCheckout(context.Background(), store, "test", "topic/merge"); err == nil {
		t.Fatal("detached checkout resolved normally")
	}
	retry, err := ResolveCheckoutForMerge(context.Background(), store, "test", "topic/merge")
	if err != nil || retry.Path != out.Path {
		t.Fatalf("retry path: %+v %v", retry, err)
	}
	merges := 0
	t.Cleanup(stubNewProvider(t, func(*repoContext) (gitprovider.Provider, error) {
		return fakeProvider{
			getPR: func(_, _ string, id int64) (*gitprovider.PullRequest, error) {
				return &gitprovider.PullRequest{Index: id, Head: "topic/merge", HeadSHA: sha, Base: "main", State: "closed", Merged: true, Mergeable: true}, nil //nolint:lll // Fixture data is kept together.
			},
			getCombinedStatus: func(_, _, _ string) (*gitprovider.CombinedStatus, error) {
				return &gitprovider.CombinedStatus{State: "success"}, nil
			},
			mergePR: func(_, _ string, _ int64, _ string) error { merges++; return nil },
		}, nil
	}))
	t.Cleanup(stubRunGitWithCreds(t, func(_ *repoContext, args ...string) error {
		if len(args) > 2 && args[0] == "push" && args[2] == "--delete" {
			gitRun(t, repo, "update-ref", "-d", "refs/remotes/origin/topic/merge")
		}
		return nil
	}))
	svc := NewServiceWithConfig(nil, store, ogconfig.Config{Forgejo: ogconfig.ForgejoConfig{AllowedBaseURLs: []string{"https://example.test"}}, Merge: ogconfig.MergeConfig{Approval: "none"}}) //nolint:lll // Fixture data is kept together.
	if _, err = svc.PRMerge(Request{WorkDir: retry.Path, Index: 7, SelectedBranch: "topic/wrong"}); err == nil || !strings.Contains(err.Error(), "does not match PR head") {                    //nolint:lll // Fixture data is kept together.
		t.Fatalf("mismatched PR head: %v", err)
	}
	resp, err := svc.PRMerge(Request{WorkDir: retry.Path, Index: 7, SelectedBranch: "topic/merge"})
	if err != nil || resp.Merge == nil || resp.Merge.CleanupError != "" || merges != 0 {
		t.Fatalf("retry: %+v %v merges=%d", resp.Merge, err, merges)
	}
	if _, err = os.Stat(out.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree remains: %v", err)
	}
	reopened, err := OpenCheckout(context.Background(), store, "test", "topic/merge")
	if err != nil || reopened.Path != out.Path {
		t.Fatalf("reopen after cleanup: %+v %v", reopened, err)
	}
}

func TestCheckoutRefusesManualBranchAndLeavesFiles(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "")
	other := filepath.Join(t.TempDir(), "manual")
	gitRun(t, repo, "worktree", "add", "-b", "manual/busy", other)
	marker := filepath.Join(other, "keep")
	if err := os.WriteFile(marker, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenCheckout(context.Background(), store, "test", "manual/busy"); err == nil || !strings.Contains(err.Error(), other) { //nolint:lll // Fixture data is kept together.
		t.Fatalf("busy branch: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "data" {
		t.Fatalf("manual files changed: %s %v", data, err)
	}
}

func TestCheckoutPendingMarkerOverridesVisibleReady(t *testing.T) {
	_, store, _ := checkoutFixture(t, true, "echo run >> count\n")
	ctx := context.Background()
	out, err := OpenCheckout(ctx, store, "test", "topic/pending")
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, state, err := checkoutEntry(ctx, store, "test", "topic/pending")
	if err != nil {
		t.Fatal(err)
	}
	// A crash or a failed directory flush after the ready rename leaves the marker.
	if err = markCheckoutInitPending(state); err != nil {
		t.Fatal(err)
	}
	_, err = ResolveCheckout(ctx, store, "test", "topic/pending")
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("resolve: %v", err)
	}
	_, err = OpenCheckout(ctx, store, "test", "topic/pending")
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("open: %v", err)
	}
	if countFile(t, filepath.Join(out.Path, "count")) != 1 {
		t.Fatal("pending initializer replayed")
	}
}

func TestOrdinaryCheckoutWithoutOriginHead(t *testing.T) {
	repo, store, base := checkoutFixture(t, false, "")
	ctx := context.Background()
	gitRun(t, repo, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	if _, err := ResolveCheckout(ctx, store, "test", "main"); err != nil {
		t.Fatalf("resolve current branch: %v", err)
	}
	if _, err := OpenCheckout(ctx, store, "test", "main"); err != nil {
		t.Fatalf("open current branch: %v", err)
	}
	gitRun(t, repo, "branch", "existing", base)
	if _, err := OpenCheckout(ctx, store, "test", "existing"); err != nil {
		t.Fatalf("open local branch: %v", err)
	}
	gitRun(t, repo, "update-ref", "refs/remotes/origin/remote-only", base)
	if _, err := OpenCheckout(ctx, store, "test", "remote-only"); err != nil {
		t.Fatalf("open tracked branch: %v", err)
	}
	_, err := OpenCheckout(ctx, store, "test", "new-branch")
	if err == nil || !strings.Contains(err.Error(), "default branch is unknown") {
		t.Fatalf("new branch: %v", err)
	}
	if got := gitOut(t, repo, "branch", "--show-current"); got != "remote-only" {
		t.Fatalf("failed open changed branch to %q", got)
	}
}

//nolint:gocyclo // Both non-start fixtures must exercise the complete retry.
func TestCheckoutInitializerShellNonStartCanRetry(t *testing.T) {
	for _, missing := range []bool{true, false} {
		t.Run(fmt.Sprintf("missing=%t", missing), func(t *testing.T) {
			_, store, _ := checkoutFixture(t, true, "echo run >> count\n")
			originalPath := os.Getenv("PATH")
			gitPath, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			if err = os.Symlink(gitPath, filepath.Join(bin, "git")); err != nil {
				t.Fatal(err)
			}
			if !missing {
				if err = os.WriteFile(filepath.Join(bin, "sh"), []byte("#!/nonexistent/og-test-shell\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			_, err = OpenCheckout(context.Background(), store, "test", "topic/shell")
			want := "shell unavailable"
			if !missing {
				want = "could not start"
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("non-start: %v, want %q", err, want)
			}
			_, _, path, _, err := checkoutEntry(context.Background(), store, "test", "topic/shell")
			if err != nil {
				t.Fatal(err)
			}
			if countFile(t, filepath.Join(path, "count")) != 0 {
				t.Fatal("initializer unexpectedly ran")
			}
			_, err = ResolveCheckout(context.Background(), store, "test", "topic/shell")
			if err == nil || strings.Contains(err.Error(), "unknown") {
				t.Fatalf("non-start should be known unready: %v", err)
			}
			t.Setenv("PATH", originalPath)
			out, err := OpenCheckout(context.Background(), store, "test", "topic/shell")
			if err != nil {
				t.Fatalf("retry: %v", err)
			}
			if out.Path != path || countFile(t, filepath.Join(path, "count")) != 1 {
				t.Fatal("retry did not run initializer once")
			}
		})
	}
}

func TestCheckoutInterruptedBeforeMaterialization(t *testing.T) {
	repo, store, _ := checkoutFixture(t, true, "echo run >> count\n")
	ctx := context.Background()
	_, _, path, state, err := checkoutEntry(ctx, store, "test", "feat/partial")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(state), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "branch", "feat/partial", "refs/remotes/origin/main")
	if err = writeCheckoutState(state, checkoutState{"feat/partial", path, checkoutCreating}); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "worktree", "add", "--no-checkout", "--lock", "--reason",
		"og checkout feat/partial", path, "feat/partial")
	if _, err = os.Stat(filepath.Join(path, "tracked")); !os.IsNotExist(err) {
		t.Fatalf("fixture tracked file exists: %v", err)
	}
	if _, err = OpenCheckout(ctx, store, "test", "feat/partial"); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("partial checkout: %v", err)
	}
	if countFile(t, filepath.Join(path, "count")) != 0 {
		t.Fatal("initializer ran on incomplete checkout")
	}
	if _, err = os.Stat(filepath.Join(path, "tracked")); !os.IsNotExist(err) {
		t.Fatalf("missing file overwritten: %v", err)
	}
	records, err := worktreeRecords(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	locked := false
	for _, r := range records {
		if r.path == path {
			locked = r.locked
		}
	}
	if !locked {
		t.Fatal("creation lock removed")
	}
}
