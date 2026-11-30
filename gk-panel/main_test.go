package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitWorkflowAndSpaces(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(dir, "init"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	_, _ = runGit(dir, "config", "user.email", "test@example.com")
	_, _ = runGit(dir, "config", "user.name", "Test")

	app := newApp(dir)

	// Create file with spaces in name
	fPath := filepath.Join(dir, "my file.cpp")
	if err := os.WriteFile(fPath, []byte("int main() { return 0; }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	st := app.collectState()
	if !st.IsGitRepo {
		t.Fatal("expected IsGitRepo=true")
	}
	if len(st.Branches) != 1 || st.Branches[0] == "" {
		t.Fatalf("expected current unborn branch in Branches, got %+v", st.Branches)
	}
	if len(st.Changes) != 1 || st.Changes[0].Path != "my file.cpp" || st.Changes[0].Status != "U" {
		t.Fatalf("unexpected changes: %+v", st.Changes)
	}

	// Stage on unborn HEAD
	if _, err := runGit(dir, "add", "--", "my file.cpp"); err != nil {
		t.Fatalf("git add: %v", err)
	}
	st = app.collectState()
	if len(st.Staged) != 1 || st.Staged[0].Path != "my file.cpp" {
		t.Fatalf("expected 1 staged file, got %+v", st.Staged)
	}

	// Unstage on unborn HEAD
	if _, err := runGit(dir, "rm", "--cached", "-r", "--", "my file.cpp"); err != nil {
		t.Fatalf("unborn unstage: %v", err)
	}
	st = app.collectState()
	if len(st.Staged) != 0 || len(st.Changes) != 1 {
		t.Fatalf("expected 0 staged and 1 unstaged, got staged=%+v changes=%+v", st.Staged, st.Changes)
	}

	// Commit
	if _, err := runGit(dir, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(dir, "commit", "-m", "initial commit"); err != nil {
		t.Fatal(err)
	}
	st = app.collectState()
	if len(st.Commits) != 1 || st.Commits[0].Subject != "initial commit" {
		t.Fatalf("unexpected commits: %+v", st.Commits)
	}
}

func TestGitHubAuthFromGCM(t *testing.T) {
	tok := getGitHubToken(".", "")
	if tok == "" {
		t.Skip("no GitHub token in GCM/gh")
	}
	var user struct {
		Login string `json:"login"`
	}
	if _, err := githubAPI("GET", "/user", tok, nil, &user); err != nil {
		t.Fatalf("GitHub /user failed: %v", err)
	}
	if user.Login == "" {
		t.Fatal("empty GitHub login")
	}
	t.Logf("Authenticated GitHub user via GCM: %s", user.Login)
}

func TestMCPToolsAndAICommit(t *testing.T) {
	dir := t.TempDir()
	_, _ = runGit(dir, "init")
	_, _ = runGit(dir, "config", "user.email", "test@example.com")
	_, _ = runGit(dir, "config", "user.name", "Test")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package main\n"), 0644)

	app := newApp(dir)
	st := app.collectState()
	msg, src := generateCommitMsg(dir, st)
	if msg == "" || src == "" {
		t.Fatalf("expected non-empty commit msg, got %q (%q)", msg, src)
	}

	out, isErr := execMCPTool(app, "git_status", map[string]any{})
	if isErr || out == "" {
		t.Fatalf("git_status MCP failed: err=%v out=%s", isErr, out)
	}

	out, isErr = execMCPTool(app, "git_commit", map[string]any{"message": "feat: init"})
	if isErr {
		t.Fatalf("git_commit MCP failed: %s", out)
	}
}
