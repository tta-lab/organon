package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tta-lab/organon/internal/og"
	"github.com/tta-lab/organon/internal/ogconfig"
	"github.com/tta-lab/organon/internal/project"
)

//nolint:gocyclo // One fixture proves the original failure and the safe retry end to end.
func TestMCPOrdinaryMergeRecoveryAfterDefaultSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("FORGEJO_TOKEN", "fixture-token")
	var merged atomic.Bool
	var merges atomic.Int32
	var mismatch atomic.Bool
	var headSHA atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"9.0.0"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/o/r/pulls/7":
			state := "open"
			if merged.Load() {
				state = "closed"
			}
			w.Header().Set("Content-Type", "application/json")
			head := "feature/merge"
			if mismatch.Load() {
				head = "feature/other"
			}
			fmt.Fprintf(w, `{"number":7,"state":%q,"merged":%t,"mergeable":true,`+
				`"html_url":"http://%s/o/r/pulls/7","head":{"label":%q,"sha":%q},`+
				`"base":{"label":"main"}}`, state, merged.Load(), r.Host, head, headSHA.Load().(string))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/repos/o/r/commits/"):
			_, _ = w.Write([]byte(`{"state":"success","total_count":0,"statuses":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/o/r/pulls/7/merge":
			merges.Add(1)
			merged.Store(true)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected forge request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	remote := server.URL + "/o/r.git"
	repo := writeConfiguredProject(t, home, remote)
	runConfiguredGit(t, repo, "remote", "add", "origin", remote)
	base := repoMCPGitOutput(t, repo, "rev-parse", "HEAD")
	runConfiguredGit(t, repo, "update-ref", "refs/remotes/origin/main", base)
	runConfiguredGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runConfiguredGit(t, repo, "switch", "-c", "feature/merge")
	runConfiguredGit(t, repo, "commit", "--allow-empty", "-m", "feature")
	headSHA.Store(repoMCPGitOutput(t, repo, "rev-parse", "HEAD"))
	runConfiguredGit(t, repo, "update-ref", "refs/remotes/origin/feature/merge", headSHA.Load().(string))
	runConfiguredGit(t, repo, "switch", "main")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "pull-failed")
	shim := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "-C" ] && [ "$2" = "$OG_FIXTURE_REPO" ]; then
 dir="$2"; shift 2
 case "$1" in
  fetch) exit 0 ;;
  pull) if [ ! -e "$OG_FIXTURE_MARKER" ]; then : > "$OG_FIXTURE_MARKER"; exit 1; fi; exit 0 ;;
  push) exec %q -C "$dir" update-ref -d refs/remotes/origin/feature/merge ;;
 esac
 exec %q -C "$dir" "$@"
fi
exec %q "$@"
`, realGit, realGit, realGit)
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OG_FIXTURE_REPO", repo)
	t.Setenv("OG_FIXTURE_MARKER", marker)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	projects := project.NewStore(filepath.Join(home, ".config", "ttal", "projects.toml"))
	service := og.NewServiceWithConfig(nil, projects, ogconfig.Config{
		Forgejo: ogconfig.ForgejoConfig{AllowedBaseURLs: []string{server.URL}},
		Merge:   ogconfig.MergeConfig{Approval: "none"},
	})
	session := connectDirectMCP(t, service, projects)
	args := map[string]any{"project": "ko", "branch": "feature/merge", "pr_id": 7}
	if _, bad := sourceCall(t, session, "pr_merge", args); !bad || merges.Load() != 0 {
		t.Fatalf("open PR recovery attempted merge: bad=%v merges=%d", bad, merges.Load())
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("open PR recovery touched git pull: %v", err)
	}
	merged.Store(true)
	mismatch.Store(true)
	if _, bad := sourceCall(t, session, "pr_merge", args); !bad || merges.Load() != 0 {
		t.Fatalf("wrong PR head recovery: bad=%v merges=%d", bad, merges.Load())
	}
	merged.Store(false)
	mismatch.Store(false)
	runConfiguredGit(t, repo, "switch", "feature/merge")
	if _, bad := sourceCall(t, session, "pr_merge", args); !bad || merges.Load() != 1 {
		t.Fatalf("first merge: bad=%v merges=%d", bad, merges.Load())
	}
	if branch := repoMCPGitOutput(t, repo, "branch", "--show-current"); branch != "main" {
		t.Fatalf("cleanup did not switch to main: %q", branch)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatalf("expected pull failure: %v", err)
	}
	result, bad := sourceCall(t, session, "pr_merge", args)
	if bad || merges.Load() != 1 {
		t.Fatalf("recovery: %v bad=%v merges=%d", result, bad, merges.Load())
	}
	if branch := repoMCPGitOutput(t, repo, "branch", "--list", "feature/merge"); branch != "" {
		t.Fatalf("feature branch remains: %q", branch)
	}
}
