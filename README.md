# gitdock

> **VS Code Source Control + Graph** as a standalone **~7 MB** Windows dock — **zero Electron**, **<0.3s startup**, **direct GitHub private/public publish**.

![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?style=flat-square&logo=go&logoColor=white)
![Platform](https://img.shields.io/badge/Windows-10%2F11-0078D6?style=flat-square&logo=windows&logoColor=white)
![Size](https://img.shields.io/badge/Binary-~7%20MB-73c991?style=flat-square)
![License](https://img.shields.io/badge/License-MIT-blue?style=flat-square)

---

## Why gitdock?

Most Git GUIs ship a 400–600 MB Electron runtime or lock private repositories behind a subscription.  
**gitdock** gives you the exact **VS Code Dark Modern Source Control + Graph** workflow in a single ~7 MB Go binary powered by Edge App Mode + your local `git`.

## Screenshots

| Source Control & Graph | Project Switcher Drawer | Dark Folder Picker |
| :---: | :---: | :---: |
| ![Main Panel](docs/screenshots/main.png) | ![Project Drawer](docs/screenshots/drawer.png) | ![Folder Picker](docs/screenshots/folder-picker.png) |

## Features

- **1-to-1 VS Code Dark Modern UI** with embedded `codicon.ttf` and custom dark scrollbars
- **Changes & Staged Changes**: Stage / Unstage / Discard per file or all, colored diff viewer, `Ctrl+Enter` commit, `Commit & Push`, `Commit (Amend)`
- **Commit Graph + Inline Inspector**: Multi-lane SVG commit graph, `Outgoing Changes`, branch & remote pills, click any commit to expand changed files and run `Reset Soft / Mixed / Hard`, `Checkout`, `Patch`, or `Copy SHA`
- **Slide-Out Project Drawer**: Click `<project> >` in the top bar to switch or add repositories with a built-in dark folder picker
- **GitHub OAuth Device Flow + 2FA**: Sign in via browser (`github.com/login/device`, supports 2FA authenticator) or PAT — displays your GitHub avatar & `@username` in the status bar
- **Direct GitHub Private Publish**: Creates private or public repositories via `POST /user/repos` and verifies visibility before pushing

## Build from Source

```powershell
go build -ldflags="-s -w -H windowsgui" -o gitdock.exe .
```

## Usage

```powershell
.\gitdock.exe "C:\path\to\your\repo"
```

## License

[MIT](LICENSE)
