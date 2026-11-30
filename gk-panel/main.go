package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

//go:embed ui.html codicon.ttf
var uiFS embed.FS

type FileChange struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Dir    string `json:"dir"`
	Status string `json:"status"`
}

type CommitInfo struct {
	SHA     string   `json:"sha"`
	Short   string   `json:"short"`
	Parents []string `json:"parents"`
	Author  string   `json:"author"`
	RelDate string   `json:"relDate"`
	Subject string   `json:"subject"`
	Refs    []string `json:"refs"`
}

type RepoState struct {
	RepoPath    string       `json:"repoPath"`
	RepoName    string       `json:"repoName"`
	IsGitRepo   bool         `json:"isGitRepo"`
	HasRemote   bool         `json:"hasRemote"`
	RemoteURL   string       `json:"remoteUrl"`
	Branch      string       `json:"branch"`
	Ahead       int          `json:"ahead"`
	Behind      int          `json:"behind"`
	Staged      []FileChange `json:"staged"`
	Changes     []FileChange `json:"changes"`
	Branches    []string     `json:"branches"`
	Commits     []CommitInfo `json:"commits"`
	RecentRepos []string     `json:"recentRepos"`
}

type App struct {
	mu          sync.RWMutex
	repoPath    string
	recentRepos []string
	configPath  string
	clients     atomic.Int32
	hadClient   atomic.Bool
	exitTimerMu sync.Mutex
	exitTimer   *time.Timer
}

func newApp(initialPath string) *App {
	appData, _ := os.UserConfigDir()
	cfgDir := filepath.Join(appData, "gk-panel")
	_ = os.MkdirAll(cfgDir, 0755)
	cfgPath := filepath.Join(cfgDir, "recent.json")

	a := &App{
		configPath: cfgPath,
	}
	a.loadRecent()

	if initialPath != "" {
		if abs, err := filepath.Abs(initialPath); err == nil {
			a.setRepo(abs)
			return a
		}
	}
	if len(a.recentRepos) > 0 {
		if _, err := os.Stat(a.recentRepos[0]); err == nil {
			a.repoPath = a.recentRepos[0]
			return a
		}
	}
	cwd, _ := os.Getwd()
	a.setRepo(cwd)
	return a
}

func (a *App) loadRecent() {
	b, err := os.ReadFile(a.configPath)
	if err != nil {
		return
	}
	var list []string
	if json.Unmarshal(b, &list) == nil {
		a.recentRepos = list
	}
}

func (a *App) saveRecent() {
	b, _ := json.MarshalIndent(a.recentRepos, "", "  ")
	_ = os.WriteFile(a.configPath, b, 0644)
}

func (a *App) setRepo(p string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.repoPath = p
	out := []string{p}
	for _, r := range a.recentRepos {
		if !strings.EqualFold(r, p) {
			out = append(out, r)
		}
		if len(out) >= 12 {
			break
		}
	}
	a.recentRepos = out
	a.saveRecent()
}

func (a *App) removeRecent(p string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, r := range a.recentRepos {
		if !strings.EqualFold(r, p) {
			out = append(out, r)
		}
	}
	a.recentRepos = out
	a.saveRecent()
}

func (a *App) getRepo() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.repoPath
}

func runCmd(dir, name string, args ...string) (string, string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func runGit(dir string, args ...string) (string, error) {
	out, errOut, err := runCmd(dir, "git", args...)
	if err != nil {
		msg := strings.TrimSpace(errOut)
		if msg == "" {
			msg = strings.TrimSpace(out)
		}
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(msg)
	}
	return out, nil
}

func splitNameDir(p string) (string, string) {
	p = strings.Trim(p, `"`)
	slash := filepath.ToSlash(p)
	idx := strings.LastIndex(slash, "/")
	if idx == -1 {
		return slash, ""
	}
	return slash[idx+1:], slash[:idx]
}

func (a *App) collectState() RepoState {
	repo := a.getRepo()
	a.mu.RLock()
	recent := append([]string(nil), a.recentRepos...)
	a.mu.RUnlock()

	st := RepoState{
		RepoPath:    repo,
		RepoName:    filepath.Base(repo),
		Staged:      []FileChange{},
		Changes:     []FileChange{},
		Branches:    []string{},
		Commits:     []CommitInfo{},
		RecentRepos: recent,
	}

	top, err := runGit(repo, "rev-parse", "--show-toplevel")
	if err != nil {
		return st
	}
	top = strings.TrimSpace(top)
	if top != "" {
		st.RepoPath = filepath.FromSlash(top)
		st.RepoName = filepath.Base(st.RepoPath)
	}
	st.IsGitRepo = true

	// Remote
	if remOut, err := runGit(st.RepoPath, "remote", "get-url", "origin"); err == nil {
		st.HasRemote = true
		st.RemoteURL = strings.TrimSpace(remOut)
	} else if remList, err := runGit(st.RepoPath, "remote"); err == nil && strings.TrimSpace(remList) != "" {
		first := strings.Fields(remList)[0]
		if u, err := runGit(st.RepoPath, "remote", "get-url", first); err == nil {
			st.HasRemote = true
			st.RemoteURL = strings.TrimSpace(u)
		}
	}

	// Porcelain v2 status with NUL-delimited entries (-z) to handle spaces/quotes/unicode safely
	statusOut, err := runGit(st.RepoPath, "status", "--porcelain=v2", "--branch", "-uall", "-z")
	if err == nil {
		tokens := strings.Split(statusOut, "\x00")
		for i := 0; i < len(tokens); i++ {
			line := tokens[i]
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "# branch.head ") {
				st.Branch = strings.TrimPrefix(line, "# branch.head ")
				continue
			}
			if strings.HasPrefix(line, "# branch.ab ") {
				ab := strings.TrimPrefix(line, "# branch.ab ")
				for _, p := range strings.Fields(ab) {
					if strings.HasPrefix(p, "+") {
						st.Ahead, _ = strconv.Atoi(p[1:])
					} else if strings.HasPrefix(p, "-") {
						st.Behind, _ = strconv.Atoi(p[1:])
					}
				}
				continue
			}
			if strings.HasPrefix(line, "# ") {
				continue
			}
			if strings.HasPrefix(line, "? ") {
				p := line[2:]
				name, dir := splitNameDir(p)
				st.Changes = append(st.Changes, FileChange{Path: p, Name: name, Dir: dir, Status: "U"})
				continue
			}
			if strings.HasPrefix(line, "u ") {
				// Unmerged (conflict): u XY sub m1 m2 m3 mW h1 h2 h3 path
				fields := strings.SplitN(line, " ", 11)
				if len(fields) == 11 {
					p := fields[10]
					name, dir := splitNameDir(p)
					st.Changes = append(st.Changes, FileChange{Path: p, Name: name, Dir: dir, Status: "C"})
				}
				continue
			}
			if strings.HasPrefix(line, "1 ") || strings.HasPrefix(line, "2 ") {
				// 1 XY sub mH mI mW hH hI path
				// 2 XY sub mH mI mW hH hI Xscore path\0origPath
				var xy, p string
				if strings.HasPrefix(line, "1 ") {
					fields := strings.SplitN(line, " ", 9)
					if len(fields) < 9 {
						continue
					}
					xy, p = fields[1], fields[8]
				} else {
					fields := strings.SplitN(line, " ", 10)
					if len(fields) < 10 {
						continue
					}
					xy, p = fields[1], fields[9]
					i++ // skip origPath token
				}
				if len(xy) < 2 {
					continue
				}
				name, dir := splitNameDir(p)
				if xy[0] != '.' {
					st.Staged = append(st.Staged, FileChange{Path: p, Name: name, Dir: dir, Status: string(xy[0])})
				}
				if xy[1] != '.' {
					st.Changes = append(st.Changes, FileChange{Path: p, Name: name, Dir: dir, Status: string(xy[1])})
				}
			}
		}
	}

	// Branches (include current branch if unborn repo)
	if brOut, err := runGit(st.RepoPath, "branch", "--format=%(refname:short)"); err == nil {
		for _, b := range strings.Split(strings.TrimSpace(brOut), "\n") {
			b = strings.TrimSpace(b)
			if b != "" {
				st.Branches = append(st.Branches, b)
			}
		}
	}
	if len(st.Branches) == 0 && st.Branch != "" && !strings.HasPrefix(st.Branch, "(") {
		st.Branches = append(st.Branches, st.Branch)
	}

	// Commits for Graph (last 80)
	logOut, err := runGit(
		st.RepoPath,
		"log",
		"--all",
		"--topo-order",
		"-n", "80",
		"--pretty=format:%H%x1f%h%x1f%P%x1f%an%x1f%cr%x1f%s%x1f%D",
	)
	if err == nil && strings.TrimSpace(logOut) != "" {
		for _, line := range strings.Split(strings.TrimRight(logOut, "\r\n"), "\n") {
			parts := strings.Split(line, "\x1f")
			if len(parts) < 7 {
				continue
			}
			var parents []string
			if strings.TrimSpace(parts[2]) != "" {
				parents = strings.Fields(parts[2])
			} else {
				parents = []string{}
			}
			var refs []string
			if strings.TrimSpace(parts[6]) != "" {
				for _, r := range strings.Split(parts[6], ",") {
					r = strings.TrimSpace(r)
					if r != "" {
						refs = append(refs, r)
					}
				}
			} else {
				refs = []string{}
			}
			st.Commits = append(st.Commits, CommitInfo{
				SHA:     parts[0],
				Short:   parts[1],
				Parents: parents,
				Author:  parts[3],
				RelDate: parts[4],
				Subject: parts[5],
				Refs:    refs,
			})
		}
	}

	return st
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
}

func decodeBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(dst)
}

func (a *App) scheduleExitIfIdle() {
	a.exitTimerMu.Lock()
	defer a.exitTimerMu.Unlock()
	if a.exitTimer != nil {
		a.exitTimer.Stop()
	}
	if a.clients.Load() == 0 && a.hadClient.Load() {
		a.exitTimer = time.AfterFunc(2500*time.Millisecond, func() {
			if a.clients.Load() == 0 {
				os.Exit(0)
			}
		})
	}
}

func (a *App) cancelExit() {
	a.exitTimerMu.Lock()
	defer a.exitTimerMu.Unlock()
	if a.exitTimer != nil {
		a.exitTimer.Stop()
		a.exitTimer = nil
	}
}

func getGitHubToken(dir, override string) string {
	if t := strings.TrimSpace(override); t != "" {
		return t
	}
	// 1. Try gh auth token
	if out, _, err := runCmd(dir, "gh", "auth", "token"); err == nil {
		if t := strings.TrimSpace(out); t != "" {
			return t
		}
	}
	// 2. Try Git Credential Manager (git credential fill)
	cmd := exec.Command("git", "credential", "fill")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if cmd.Run() == nil {
		for _, line := range strings.Split(stdout.String(), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "password=") {
				if t := strings.TrimPrefix(line, "password="); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

func githubAPI(method, endpoint, token string, body any, out any) (int, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "https://api.github.com"+endpoint, rdr)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "gk-panel")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		var ghErr struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(raw, &ghErr)
		msg := ghErr.Message
		if len(ghErr.Errors) > 0 && ghErr.Errors[0].Message != "" {
			msg += ": " + ghErr.Errors[0].Message
		}
		if msg == "" {
			msg = fmt.Sprintf("GitHub API HTTP %d", resp.StatusCode)
		}
		return resp.StatusCode, errors.New(msg)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func generateCommitMsg(repo string, st RepoState) (string, string) {
	diff, _ := runGit(repo, "diff", "--cached")
	if strings.TrimSpace(diff) == "" {
		diff, _ = runGit(repo, "diff")
	}
	var files []string
	for _, f := range st.Staged {
		files = append(files, f.Status+":"+f.Path)
	}
	if len(files) == 0 {
		for _, f := range st.Changes {
			files = append(files, f.Status+":"+f.Path)
		}
	}
	if len(files) == 0 {
		return "", "no changes"
	}
	if len(diff) > 6000 {
		diff = diff[:6000]
	}
	prompt := "Write a concise single-line Conventional Commit message (e.g. feat: ..., fix: ..., chore: ...) for these changes. Output ONLY the commit message, no quotes or markdown.\nFiles: " + strings.Join(files, ", ") + "\nDiff:\n" + diff

	// 1. Try local Ollama
	if resp, err := (&http.Client{Timeout: 1200 * time.Millisecond}).Get("http://127.0.0.1:11434/api/tags"); err == nil {
		var tags struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if json.Unmarshal(raw, &tags) == nil && len(tags.Models) > 0 {
			model := tags.Models[0].Name
			body, _ := json.Marshal(map[string]any{
				"model":  model,
				"prompt": prompt,
				"stream": false,
			})
			if r2, err2 := (&http.Client{Timeout: 15 * time.Second}).Post("http://127.0.0.1:11434/api/generate", "application/json", bytes.NewReader(body)); err2 == nil {
				var gen struct {
					Response string `json:"response"`
				}
				b2, _ := io.ReadAll(r2.Body)
				r2.Body.Close()
				if json.Unmarshal(b2, &gen) == nil {
					line := strings.TrimSpace(strings.Split(gen.Response, "\n")[0])
					line = strings.Trim(line, "`\"'")
					if line != "" {
						return line, "ollama:" + model
					}
				}
			}
		}
	}

	// 2. Smart deterministic offline fallback (instant)
	var names []string
	allNew, allDel := true, true
	srcList := st.Staged
	if len(srcList) == 0 {
		srcList = st.Changes
	}
	for i, f := range srcList {
		if i < 3 {
			names = append(names, f.Name)
		}
		if f.Status != "U" && f.Status != "A" {
			allNew = false
		}
		if f.Status != "D" {
			allDel = false
		}
	}
	prefix := "chore"
	if allNew {
		prefix = "feat"
	} else if allDel {
		prefix = "refactor"
	} else if strings.Contains(strings.ToLower(diff), "fix") || strings.Contains(strings.ToLower(diff), "err") {
		prefix = "fix"
	} else {
		prefix = "update"
	}
	summary := strings.Join(names, ", ")
	if len(srcList) > 3 {
		summary += fmt.Sprintf(" (+%d files)", len(srcList)-3)
	}
	return fmt.Sprintf("%s: %s", prefix, summary), "local"
}

func launchEdgeApp(url string) {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Microsoft", "Edge", "Application", "msedge.exe"),
	}
	userData := filepath.Join(os.TempDir(), "gk-panel-edge")
	for _, exe := range candidates {
		if exe == "" {
			continue
		}
		if _, err := os.Stat(exe); err == nil {
			cmd := exec.Command(exe,
				"--app="+url,
				"--window-size=420,780",
				"--user-data-dir="+userData,
				"--no-first-run",
				"--disable-extensions",
			)
			if err := cmd.Start(); err == nil {
				return
			}
		}
	}
	// Fallback to default browser
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func main() {
	isMCP := false
	initial := ""
	for _, arg := range os.Args[1:] {
		if arg == "--mcp" {
			isMCP = true
		} else if initial == "" {
			initial = arg
		}
	}
	if isMCP {
		runMCPServer(initial)
		return
	}
	app := newApp(initial)

	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, err := uiFS.ReadFile("ui.html")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	})

	mux.HandleFunc("/codicon.ttf", func(w http.ResponseWriter, r *http.Request) {
		b, err := uiFS.ReadFile("codicon.ttf")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "font/ttf")
		w.Header().Set("Cache-Control", "public, max-age=31536000")
		_, _ = w.Write(b)
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		app.clients.Add(1)
		app.hadClient.Store(true)
		app.cancelExit()
		defer func() {
			app.clients.Add(-1)
			app.scheduleExitIfIdle()
		}()

		_, _ = fmt.Fprintf(w, "data: connected\n\n")
		flusher.Flush()

		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = fmt.Fprintf(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, app.collectState())
	})

	mux.HandleFunc("/api/repo/open", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		info, err := os.Stat(req.Path)
		if err != nil || !info.IsDir() {
			writeErr(w, fmt.Errorf("invalid folder: %s", req.Path))
			return
		}
		app.setRepo(req.Path)
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/repo/remove", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		app.removeRecent(req.Path)
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimSpace(r.URL.Query().Get("path"))
		if p == "" {
			p = filepath.Dir(app.getRepo())
		}
		if _, err := os.Stat(p); err != nil {
			home, _ := os.UserHomeDir()
			p = home
		}
		abs, err := filepath.Abs(p)
		if err == nil {
			p = abs
		}

		type FsEntry struct {
			Name  string `json:"name"`
			Path  string `json:"path"`
			IsGit bool   `json:"isGit"`
		}
		entries := []FsEntry{}
		if dirEntries, err := os.ReadDir(p); err == nil {
			for _, de := range dirEntries {
				if !de.IsDir() {
					continue
				}
				name := de.Name()
				if strings.HasPrefix(name, ".") || strings.EqualFold(name, "$RECYCLE.BIN") || strings.EqualFold(name, "System Volume Information") {
					continue
				}
				full := filepath.Join(p, name)
				_, gitErr := os.Stat(filepath.Join(full, ".git"))
				entries = append(entries, FsEntry{
					Name:  name,
					Path:  full,
					IsGit: gitErr == nil,
				})
			}
		}

		parent := filepath.Dir(p)
		if parent == p {
			parent = ""
		}

		type QuickRoot struct {
			Name string `json:"name"`
			Path string `json:"path"`
		}
		roots := []QuickRoot{}
		if home, err := os.UserHomeDir(); err == nil {
			desk := filepath.Join(home, "Desktop")
			if _, err := os.Stat(desk); err == nil {
				roots = append(roots, QuickRoot{Name: "Desktop", Path: desk})
			}
			roots = append(roots, QuickRoot{Name: "Home", Path: home})
		}
		for c := 'C'; c <= 'Z'; c++ {
			drv := fmt.Sprintf("%c:\\", c)
			if _, err := os.Stat(drv); err == nil {
				roots = append(roots, QuickRoot{Name: fmt.Sprintf("%c:", c), Path: drv})
			}
		}

		writeJSON(w, 200, map[string]any{
			"ok":      true,
			"path":    p,
			"parent":  parent,
			"roots":   roots,
			"entries": entries,
		})
	})

	mux.HandleFunc("/api/repo/pick", func(w http.ResponseWriter, r *http.Request) {
		ps := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.FolderBrowserDialog; $f.SelectedPath = '` + strings.ReplaceAll(app.getRepo(), `'`, `''`) + `'; if ($f.ShowDialog() -eq 'OK') { Write-Output $f.SelectedPath }`
		out, _, err := runCmd(app.getRepo(), "powershell", "-NoProfile", "-STA", "-Command", ps)
		if err != nil {
			writeErr(w, err)
			return
		}
		chosen := strings.TrimSpace(out)
		if chosen != "" {
			app.setRepo(chosen)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "chosen": chosen, "state": app.collectState()})
	})

	mux.HandleFunc("/api/repo/init", func(w http.ResponseWriter, r *http.Request) {
		if _, err := runGit(app.getRepo(), "init"); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/stage", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Paths []string `json:"paths"`
		}
		_ = decodeBody(r, &req)
		args := []string{"add", "-A"}
		if len(req.Paths) > 0 {
			args = append([]string{"add", "--"}, req.Paths...)
		}
		if _, err := runGit(app.getRepo(), args...); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/unstage", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Paths []string `json:"paths"`
		}
		_ = decodeBody(r, &req)
		repo := app.getRepo()
		_, headErr := runGit(repo, "rev-parse", "--verify", "HEAD")
		var args []string
		if headErr != nil {
			// Unborn repo (no commits yet)
			args = []string{"rm", "--cached", "-r", "."}
			if len(req.Paths) > 0 {
				args = append([]string{"rm", "--cached", "-r", "--"}, req.Paths...)
			}
		} else {
			args = []string{"reset", "HEAD"}
			if len(req.Paths) > 0 {
				args = append([]string{"reset", "HEAD", "--"}, req.Paths...)
			}
		}
		if _, err := runGit(repo, args...); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/discard", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Paths []string `json:"paths"`
			All   bool     `json:"all"`
		}
		_ = decodeBody(r, &req)
		repo := app.getRepo()
		if req.All {
			_, _ = runGit(repo, "checkout", "--", ".")
			_, _ = runGit(repo, "clean", "-fd")
		} else if len(req.Paths) > 0 {
			for _, p := range req.Paths {
				if err := func() error {
					if _, err := runGit(repo, "checkout", "--", p); err != nil {
						// Might be untracked
						if _, err2 := runGit(repo, "clean", "-fd", "--", p); err2 != nil {
							return err
						}
					}
					return nil
				}(); err != nil {
					writeErr(w, err)
					return
				}
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/commit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Message string `json:"message"`
			Amend   bool   `json:"amend"`
			Push    bool   `json:"push"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		repo := app.getRepo()
		st := app.collectState()
		if len(st.Staged) == 0 && len(st.Changes) > 0 {
			if _, err := runGit(repo, "add", "-A"); err != nil {
				writeErr(w, err)
				return
			}
		}
		args := []string{"commit", "-m", req.Message}
		if req.Amend {
			args = append(args, "--amend")
		}
		if _, err := runGit(repo, args...); err != nil {
			writeErr(w, err)
			return
		}
		if req.Push {
			if _, err := runGit(repo, "push"); err != nil {
				// try setting upstream if first push
				if st.Branch != "" {
					if _, err2 := runGit(repo, "push", "-u", "origin", st.Branch); err2 != nil {
						writeErr(w, err2)
						return
					}
				} else {
					writeErr(w, err)
					return
				}
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/push", func(w http.ResponseWriter, r *http.Request) {
		repo := app.getRepo()
		if _, err := runGit(repo, "push"); err != nil {
			st := app.collectState()
			if st.Branch != "" {
				if _, err2 := runGit(repo, "push", "-u", "origin", st.Branch); err2 != nil {
					writeErr(w, err2)
					return
				}
			} else {
				writeErr(w, err)
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/pull", func(w http.ResponseWriter, r *http.Request) {
		if _, err := runGit(app.getRepo(), "pull"); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/fetch", func(w http.ResponseWriter, r *http.Request) {
		if _, err := runGit(app.getRepo(), "fetch", "--all", "--prune"); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/sync", func(w http.ResponseWriter, r *http.Request) {
		repo := app.getRepo()
		st := app.collectState()
		if !st.HasRemote {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"needPublish": true,
				"error":       "No remote repository configured",
			})
			return
		}
		if _, err := runGit(repo, "rev-parse", "--abbrev-ref", "@{u}"); err != nil {
			// No upstream tracking branch yet -> push -u origin <branch>
			if st.Branch == "" || strings.HasPrefix(st.Branch, "(") {
				writeErr(w, errors.New("nothing to push yet — commit first"))
				return
			}
			if _, err2 := runGit(repo, "push", "-u", "origin", st.Branch); err2 != nil {
				writeErr(w, err2)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
			return
		}
		if _, err := runGit(repo, "pull", "--rebase"); err != nil {
			writeErr(w, err)
			return
		}
		if _, err := runGit(repo, "push"); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/reset", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SHA  string `json:"sha"`
			Mode string `json:"mode"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		flag := "--mixed"
		switch req.Mode {
		case "soft":
			flag = "--soft"
		case "hard":
			flag = "--hard"
		}
		if _, err := runGit(app.getRepo(), "reset", flag, req.SHA); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/checkout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ref    string `json:"ref"`
			Create bool   `json:"create"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		args := []string{"checkout"}
		if req.Create {
			args = append(args, "-b")
		}
		args = append(args, req.Ref)
		if _, err := runGit(app.getRepo(), args...); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/stash", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
		}
		_ = decodeBody(r, &req)
		args := []string{"stash", "push", "-u"}
		if req.Action == "pop" {
			args = []string{"stash", "pop"}
		}
		if _, err := runGit(app.getRepo(), args...); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.collectState()})
	})

	mux.HandleFunc("/api/mcp/clients", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "clients": detectMCPClients()})
	})

	mux.HandleFunc("/api/mcp/install", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string `json:"id"`
			Remove bool   `json:"remove"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		if err := installMCPClient(req.ID, req.Remove); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "clients": detectMCPClients()})
	})

	mux.HandleFunc("/api/ai/commit", func(w http.ResponseWriter, r *http.Request) {
		st := app.collectState()
		if !st.IsGitRepo {
			writeErr(w, errors.New("not a git repository"))
			return
		}
		msg, src := generateCommitMsg(app.getRepo(), st)
		if msg == "" {
			writeErr(w, errors.New("no changes to summarize"))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "source": src})
	})

	mux.HandleFunc("/api/github/status", func(w http.ResponseWriter, r *http.Request) {
		tok := getGitHubToken(app.getRepo(), "")
		if tok == "" {
			writeJSON(w, 200, map[string]any{"ok": true, "hasToken": false, "login": ""})
			return
		}
		var user struct {
			Login string `json:"login"`
		}
		if _, err := githubAPI("GET", "/user", tok, nil, &user); err != nil {
			writeJSON(w, 200, map[string]any{"ok": true, "hasToken": true, "login": "", "warn": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "hasToken": true, "login": user.Login})
	})

	mux.HandleFunc("/api/publish", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name    string `json:"name"`
			Private bool   `json:"private"`
			Token   string `json:"token"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		repo := app.getRepo()
		tok := getGitHubToken(repo, req.Token)
		if tok == "" {
			writeErr(w, errors.New("GitHub token not found — paste a PAT or run `gh auth login`"))
			return
		}

		// Ensure at least one commit exists before pushing
		if _, err := runGit(repo, "rev-parse", "--verify", "HEAD"); err != nil {
			writeErr(w, errors.New("Repository has no commits yet — commit your files first"))
			return
		}

		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = filepath.Base(repo)
		}

		var created struct {
			CloneURL string `json:"clone_url"`
			Private  bool   `json:"private"`
			FullName string `json:"full_name"`
		}
		_, err := githubAPI("POST", "/user/repos", tok, map[string]any{
			"name":      name,
			"private":   req.Private,
			"auto_init": false,
		}, &created)
		if err != nil {
			writeErr(w, err)
			return
		}

		// Hard safety invariant: never push if visibility does not match requested Private flag
		if created.Private != req.Private {
			writeErr(w, fmt.Errorf("visibility mismatch on %s (got private=%v, expected %v) — aborted push", created.FullName, created.Private, req.Private))
			return
		}

		if _, err := runGit(repo, "remote", "get-url", "origin"); err == nil {
			if _, err := runGit(repo, "remote", "set-url", "origin", created.CloneURL); err != nil {
				writeErr(w, err)
				return
			}
		} else {
			if _, err := runGit(repo, "remote", "add", "origin", created.CloneURL); err != nil {
				writeErr(w, err)
				return
			}
		}

		st := app.collectState()
		branch := st.Branch
		if branch == "" || strings.HasPrefix(branch, "(") {
			branch = "main"
		}
		if _, err := runGit(repo, "push", "-u", "origin", branch); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok":       true,
			"fullName": created.FullName,
			"private":  created.Private,
			"state":    app.collectState(),
		})
	})

	mux.HandleFunc("/api/diff", func(w http.ResponseWriter, r *http.Request) {
		repo := app.getRepo()
		p := r.URL.Query().Get("path")
		staged := r.URL.Query().Get("staged") == "1"
		sha := r.URL.Query().Get("sha")
		var out string
		var err error
		if sha != "" {
			out, err = runGit(repo, "show", "--stat", "--patch", sha)
		} else if staged {
			out, err = runGit(repo, "diff", "--cached", "--", p)
		} else {
			out, err = runGit(repo, "diff", "--", p)
			if err == nil && strings.TrimSpace(out) == "" {
				// Untracked preview
				full := filepath.Join(repo, p)
				if b, rErr := os.ReadFile(full); rErr == nil {
					if len(b) > 32768 {
						b = b[:32768]
					}
					out = string(b)
				}
			}
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "diff": out})
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	url := fmt.Sprintf("http://%s", ln.Addr().String())
	go launchEdgeApp(url)

	if err := http.Serve(ln, mux); err != nil {
		panic(err)
	}
}
