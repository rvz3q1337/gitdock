# gitdock

Ultra-lightweight standalone **VS Code Source Control + Graph** dock for Windows (~7MB single binary, zero Electron bloat, `<0.3s` startup).

## Features
- **VS Code Dark Modern UI** with embedded `codicon.ttf` & dark scrollbars
- **Changes & Staged Changes**: Stage/Unstage/Discard per file or all, colored diff viewer
- **Commit Graph + Inline Commit Inspector**: Multi-lane SVG commit graph, `Outgoing Changes`, branch/remote pills, click commit to expand changed files & actions (`Reset Soft / Mixed / Hard`, `Checkout`, `Patch`, `Copy SHA`), click any file for diff
- **Apple-style Project Drawer**: Click `<project> >` in the top bar to slide out and switch or add repositories via dark folder picker
- **Direct GitHub Private Publish**: Creates private/public repos via `POST /user/repos` (auto-reads token from Windows Git Credential Manager or `gh`, verifies `private === true` before pushing)

## Build
```powershell
go build -ldflags="-s -w -H windowsgui" -o gitdock.exe .
```

## Run
```powershell
.\gitdock.exe "C:\path\to\repo"
```
