package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type MCPClientInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Config    string `json:"configPath"`
	Exists    bool   `json:"appExists"`
	Connected bool   `json:"connected"`
}

func mcpTargets() []struct {
	id      string
	name    string
	rootKey string
	cfgPath string
	appDir  string
} {
	home, _ := os.UserHomeDir()
	appData, _ := os.UserConfigDir()
	return []struct {
		id      string
		name    string
		rootKey string
		cfgPath string
		appDir  string
	}{
		{"cursor", "Cursor", "mcpServers", filepath.Join(home, ".cursor", "mcp.json"), filepath.Join(home, ".cursor")},
		{"claude", "Claude Desktop", "mcpServers", filepath.Join(appData, "Claude", "claude_desktop_config.json"), filepath.Join(appData, "Claude")},
		{"antigravity", "Antigravity", "mcpServers", filepath.Join(home, ".gemini", "antigravity", "mcp_config.json"), filepath.Join(home, ".gemini", "antigravity")},
		{"windsurf", "Windsurf", "mcpServers", filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), filepath.Join(home, ".codeium", "windsurf")},
		{"vscode", "VS Code", "servers", filepath.Join(appData, "Code", "User", "mcp.json"), filepath.Join(appData, "Code", "User")},
	}
}

func detectMCPClients() []MCPClientInfo {
	out := []MCPClientInfo{}
	for _, t := range mcpTargets() {
		_, dirErr := os.Stat(t.appDir)
		connected := false
		if b, err := os.ReadFile(t.cfgPath); err == nil {
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				if m, ok := doc[t.rootKey].(map[string]any); ok {
					if _, has := m["gk-panel"]; has {
						connected = true
					}
				}
			}
		}
		out = append(out, MCPClientInfo{
			ID:        t.id,
			Name:      t.name,
			Config:    t.cfgPath,
			Exists:    dirErr == nil,
			Connected: connected,
		})
	}
	return out
}

func installMCPClient(id string, remove bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, t := range mcpTargets() {
		if t.id != id {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(t.cfgPath), 0755); err != nil {
			return err
		}
		doc := map[string]any{}
		if b, err := os.ReadFile(t.cfgPath); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			if err := json.Unmarshal(b, &doc); err != nil {
				return fmt.Errorf("invalid JSON in %s: %w", t.cfgPath, err)
			}
		}
		servers, ok := doc[t.rootKey].(map[string]any)
		if !ok || servers == nil {
			servers = map[string]any{}
		}
		if remove {
			delete(servers, "gk-panel")
		} else {
			entry := map[string]any{
				"command": exe,
				"args":    []string{"--mcp"},
			}
			if t.id == "vscode" {
				entry["type"] = "stdio"
			}
			servers["gk-panel"] = entry
		}
		doc[t.rootKey] = servers
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(t.cfgPath, out, 0644)
	}
	return fmt.Errorf("unknown MCP client: %s", id)
}

// --- Stdio MCP Server (JSON-RPC 2.0) ---

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func writeRPC(id any, result any, rpcErr *map[string]any) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
	}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	b, _ := json.Marshal(resp)
	fmt.Println(string(b))
}

func mcpToolDefs() []map[string]any {
	strProp := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	boolProp := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
	return []map[string]any{
		{
			"name":        "git_status",
			"description": "Get current branch, ahead/behind, staged and unstaged files for a repository.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"repo_path": strProp("Optional path to repository")}},
		},
		{
			"name":        "git_diff",
			"description": "Get staged or unstaged git diff.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
				"repo_path": strProp("Optional path to repository"),
				"staged":    boolProp("If true, show staged diff (--cached)"),
				"path":      strProp("Optional file path"),
			}},
		},
		{
			"name":        "git_log",
			"description": "Get recent commits.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"repo_path": strProp("Optional path to repository")}},
		},
		{
			"name":        "git_commit",
			"description": "Stage all (if nothing staged) and commit with message.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"message"},
				"properties": map[string]any{
					"repo_path": strProp("Optional path to repository"),
					"message":   strProp("Commit message"),
					"push":      boolProp("Push after commit"),
				},
			},
		},
		{
			"name":        "git_reset",
			"description": "Reset HEAD to a commit SHA (soft, mixed, or hard).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"sha", "mode"},
				"properties": map[string]any{
					"repo_path": strProp("Optional path to repository"),
					"sha":       strProp("Target commit SHA"),
					"mode":      strProp("soft | mixed | hard"),
				},
			},
		},
		{
			"name":        "github_publish_private",
			"description": "Create a private GitHub repository via GCM token (verified private) and push.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": strProp("Optional path to repository"),
					"name":      strProp("Repository name (defaults to folder name)"),
				},
			},
		},
	}
}

func runMCPServer(initialRepo string) {
	app := newApp(initialRepo)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcReq
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		if req.ID == nil {
			// notification
			continue
		}

		switch req.Method {
		case "initialize":
			writeRPC(req.ID, map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "gk-panel", "version": "1.0.0"},
			}, nil)
		case "tools/list":
			writeRPC(req.ID, map[string]any{"tools": mcpToolDefs()}, nil)
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if rp, ok := p.Arguments["repo_path"].(string); ok && strings.TrimSpace(rp) != "" {
				app.setRepo(rp)
			}
			text, isErr := execMCPTool(app, p.Name, p.Arguments)
			writeRPC(req.ID, map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isErr,
			}, nil)
		default:
			e := map[string]any{"code": -32601, "message": "Method not found"}
			writeRPC(req.ID, nil, &e)
		}
	}
}

func execMCPTool(app *App, name string, args map[string]any) (string, bool) {
	repo := app.getRepo()
	str := func(k string) string {
		v, _ := args[k].(string)
		return v
	}
	boo := func(k string) bool {
		v, _ := args[k].(bool)
		return v
	}

	switch name {
	case "git_status":
		b, _ := json.MarshalIndent(app.collectState(), "", "  ")
		return string(b), false
	case "git_diff":
		gArgs := []string{"diff"}
		if boo("staged") {
			gArgs = append(gArgs, "--cached")
		}
		if p := str("path"); p != "" {
			gArgs = append(gArgs, "--", p)
		}
		out, err := runGit(repo, gArgs...)
		if err != nil {
			return err.Error(), true
		}
		return out, false
	case "git_log":
		st := app.collectState()
		b, _ := json.MarshalIndent(st.Commits, "", "  ")
		return string(b), false
	case "git_commit":
		msg := strings.TrimSpace(str("message"))
		if msg == "" {
			return "message is required", true
		}
		st := app.collectState()
		if len(st.Staged) == 0 && len(st.Changes) > 0 {
			if _, err := runGit(repo, "add", "-A"); err != nil {
				return err.Error(), true
			}
		}
		if _, err := runGit(repo, "commit", "-m", msg); err != nil {
			return err.Error(), true
		}
		if boo("push") {
			if _, err := runGit(repo, "push"); err != nil {
				return err.Error(), true
			}
		}
		return "Committed: " + msg, false
	case "git_reset":
		mode := str("mode")
		flag := "--mixed"
		if mode == "soft" {
			flag = "--soft"
		} else if mode == "hard" {
			flag = "--hard"
		}
		if _, err := runGit(repo, "reset", flag, str("sha")); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Reset %s to %s", flag, str("sha")), false
	case "github_publish_private":
		tok := getGitHubToken(repo, "")
		if tok == "" {
			return "GitHub token not found in GCM or gh", true
		}
		rName := strings.TrimSpace(str("name"))
		if rName == "" {
			rName = filepath.Base(repo)
		}
		var created struct {
			CloneURL string `json:"clone_url"`
			Private  bool   `json:"private"`
			FullName string `json:"full_name"`
		}
		if _, err := githubAPI("POST", "/user/repos", tok, map[string]any{
			"name":      rName,
			"private":   true,
			"auto_init": false,
		}, &created); err != nil {
			return err.Error(), true
		}
		if !created.Private {
			return "Aborted: created repo was not private", true
		}
		_, _ = runGit(repo, "remote", "remove", "origin")
		if _, err := runGit(repo, "remote", "add", "origin", created.CloneURL); err != nil {
			return err.Error(), true
		}
		st := app.collectState()
		br := st.Branch
		if br == "" || strings.HasPrefix(br, "(") {
			br = "main"
		}
		if _, err := runGit(repo, "push", "-u", "origin", br); err != nil {
			return err.Error(), true
		}
		return "Published private repo: " + created.FullName, false
	default:
		return "unknown tool: " + name, true
	}
}
