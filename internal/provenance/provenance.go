package provenance

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func Collect(ctx context.Context, filePath, version, hash string) map[string]any {
	metadata := map[string]any{
		"cliVersion":       version,
		"contentSha256":    hash,
		"originalFilename": filepath.Base(filePath),
	}
	directory := filepath.Dir(filePath)
	root := git(ctx, directory, "rev-parse", "--show-toplevel")
	if root != "" {
		metadata["gitBranch"] = git(ctx, root, "branch", "--show-current")
		metadata["gitCommitSha"] = git(ctx, root, "rev-parse", "HEAD")
		metadata["gitCommitSubject"] = git(ctx, root, "log", "-1", "--pretty=%s")
		if dirty, ok := worktreeDirty(ctx, root); ok {
			metadata["gitDirty"] = dirty
		}
		host, org, repo := parseRemote(git(ctx, root, "config", "--get", "remote.origin.url"))
		if repo == "" {
			repo = filepath.Base(root)
			org = filepath.Base(filepath.Dir(root))
		}
		put(metadata, "repoHost", host)
		put(metadata, "repoOrg", org)
		put(metadata, "repoName", repo)
	}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		metadata["ciProvider"] = "github-actions"
		put(metadata, "ciActor", os.Getenv("GITHUB_ACTOR"))
		server, repository, runID := os.Getenv("GITHUB_SERVER_URL"), os.Getenv("GITHUB_REPOSITORY"), os.Getenv("GITHUB_RUN_ID")
		if server != "" && repository != "" && runID != "" {
			metadata["ciRunUrl"] = strings.TrimRight(server, "/") + "/" + repository + "/actions/runs/" + runID
		}
	} else if os.Getenv("CI") != "" {
		metadata["ciProvider"] = "generic"
	}
	return metadata
}

// Repository returns the origin remote of the git repository containing
// directory, or empty values when there is none.
func Repository(ctx context.Context, directory string) (host, org, repo string) {
	root := git(ctx, directory, "rev-parse", "--show-toplevel")
	if root == "" {
		return "", "", ""
	}
	return parseRemote(git(ctx, root, "config", "--get", "remote.origin.url"))
}

func git(ctx context.Context, directory string, args ...string) string {
	output, err := runGit(ctx, directory, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(output)
}

// worktreeDirty reports whether the work tree has changes. The repository
// being published may come from someone else (an extracted archive, a
// downloaded build), so its config must not be able to run commands. Reading
// config and refs never does, but `git status` can start a core.fsmonitor
// hook or a filter.<driver>.clean/process command. The hook is overridden on
// every call; when the repository itself configures a filter driver, the
// check is skipped and the dirty state stays unknown.
func worktreeDirty(ctx context.Context, root string) (dirty, ok bool) {
	scopes, err := runGit(ctx, root, "config", "--show-scope", "--get-regexp", `^filter\.`)
	if err == nil {
		for _, line := range strings.Split(scopes, "\n") {
			scope, _, _ := strings.Cut(strings.TrimSpace(line), "\t")
			if scope == "local" || scope == "worktree" {
				return false, false
			}
		}
	} else if exitCode(err) != 1 { // 1 means no filter is configured
		return false, false
	}
	output, err := runGit(ctx, root, "status", "--porcelain", "--ignore-submodules=all", "--untracked-files=normal")
	if err != nil {
		return false, false
	}
	return strings.TrimSpace(output) != "", true
}

func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// safeGitArgs disable the repository settings that can make read-only git
// commands run programs: the fsmonitor hook and signature verification (which
// runs gpg.program). Optional index locks are skipped so a read never writes.
var safeGitArgs = []string{
	"--no-optional-locks",
	"-c", "core.fsmonitor=false",
	"-c", "log.showSignature=false",
}

func runGit(ctx context.Context, directory string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append(append([]string{}, safeGitArgs...), args...)...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	command.Stderr = nil
	output, err := command.Output()
	return string(output), err
}

func parseRemote(remote string) (host, org, repo string) {
	remote = strings.TrimSpace(strings.TrimSuffix(remote, ".git"))
	if remote == "" {
		return "", "", ""
	}
	if strings.Contains(remote, "://") {
		parsed, err := url.Parse(remote)
		if err != nil {
			return "", "", ""
		}
		host = parsed.Hostname()
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(parts) >= 2 {
			org, repo = parts[len(parts)-2], parts[len(parts)-1]
		}
		return
	}
	if at := strings.LastIndex(remote, "@"); at >= 0 {
		remote = remote[at+1:]
	}
	parts := strings.SplitN(remote, ":", 2)
	if len(parts) != 2 {
		return "", "", ""
	}
	host = parts[0]
	pathParts := strings.Split(strings.Trim(parts[1], "/"), "/")
	if len(pathParts) >= 2 {
		org, repo = pathParts[len(pathParts)-2], pathParts[len(pathParts)-1]
	}
	return
}

func put(target map[string]any, key, value string) {
	if value != "" {
		target[key] = value
	}
}
