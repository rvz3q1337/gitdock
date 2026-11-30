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

func TestCommitFilesAndDiff(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(dir, "init"); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(dir, "config", "user.email", "test@example.com")
	_, _ = runGit(dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "main.c"), []byte("int main(){return 0;}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(dir, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(dir, "commit", "-m", "root commit"); err != nil {
		t.Fatal(err)
	}
	out, err := runGit(dir, "diff-tree", "--no-commit-id", "--name-status", "-r", "--root", "-z", "HEAD")
	if err != nil || out == "" {
		t.Fatalf("diff-tree failed: err=%v out=%q", err, out)
	}
}
