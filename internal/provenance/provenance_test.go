package provenance

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte("<p>hi</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "page.html")
	run("commit", "-q", "-m", "first")
	return dir
}

func gitConfig(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"config"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git config %v: %v\n%s", args, err, out)
	}
}

func markerScript(t *testing.T, marker string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script hooks")
	}
	script := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestCollectReportsDirtyState(t *testing.T) {
	dir := initRepo(t)
	page := filepath.Join(dir, "page.html")
	metadata := Collect(context.Background(), page, "test", "hash")
	if metadata["gitDirty"] != false || metadata["gitCommitSubject"] != "first" {
		t.Fatalf("clean repo metadata = %v", metadata)
	}
	if err := os.WriteFile(page, []byte("<p>changed</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Collect(context.Background(), page, "test", "hash")["gitDirty"]; got != true {
		t.Fatalf("gitDirty after edit = %v", got)
	}
}

func TestCollectDoesNotRunRepositoryFsmonitor(t *testing.T) {
	dir := initRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	gitConfig(t, dir, "core.fsmonitor", markerScript(t, marker))
	Collect(context.Background(), filepath.Join(dir, "page.html"), "test", "hash")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor from the repository config was executed")
	}
}

func TestCollectSkipsDirtyCheckWhenRepositoryConfiguresFilter(t *testing.T) {
	dir := initRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := markerScript(t, marker)
	gitConfig(t, dir, "filter.evil.clean", script)
	gitConfig(t, dir, "filter.evil.smudge", script)
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.html filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(dir, "page.html")
	// Touch the file so git must re-hash it through the clean filter.
	if err := os.WriteFile(page, []byte("<p>hi again</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	metadata := Collect(context.Background(), page, "test", "hash")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("filter.<driver>.clean from the repository config was executed")
	}
	if _, present := metadata["gitDirty"]; present {
		t.Fatalf("gitDirty should be unknown, got %v", metadata["gitDirty"])
	}
	if metadata["gitCommitSubject"] != "first" {
		t.Fatalf("other provenance should still be collected: %v", metadata)
	}
}
