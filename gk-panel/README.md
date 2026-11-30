# gk-panel

Ultra-lightweight standalone **VS Code Source Control + Graph** panel for Windows (~7MB single binary, zero Electron bloat, `<0.3s` startup) with **1-Click MCP Server** and **Zero-Key AI Commit Messages**.

## Features
- **VS Code Dark Modern UI** with embedded `codicon.ttf` & dark scrollbars
- **Changes & Staged Changes**: Stage/Unstage/Discard per file or all, colored diff viewer
- **Commit Graph**: Multi-lane SVG commit graph, `Outgoing Changes`, branch/remote pills, right-click `Reset Soft / Mixed / Hard`, `Checkout`, `Copy SHA`
- **Apple-style Project Drawer**: Click `<project> >` in the top bar to slide out and switch or add repositories
- **Zero-Key AI Commit (`✨`)**: Generates Conventional Commit messages via local **Ollama**, installed AI CLIs (`claude`, `gemini`), or smart offline diff analysis
- **1-Click MCP Server (`MCP` button)**: Automatically installs `gk-panel --mcp` into **Cursor**, **Claude Desktop**, **Antigravity**, **Windsurf**, or **VS Code** — no terminal or JSON editing required
- **Direct GitHub Private Publish**: Creates private/public repos via `POST /user/repos` (auto-reads token from Windows Git Credential Manager or `gh`, verifies `private === true` before pushing)

## Build
```powershell
go build -ldflags="-s -w -H windowsgui" -o gk-panel.exe .
```

## Run
```powershell
.\gk-panel.exe "C:\path\to\repo"
```
