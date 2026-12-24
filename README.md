# Maibooru

A native desktop app for managing your personal media library on an [Oxibooru](https://github.com/liamw1/oxibooru) or [Szurubooru](https://github.com/rr-/szurubooru) server. Available for macOS, Windows, and Linux.

![Maibooru](docs/screenshot.webp)

## Features

- **Browse & Search**: Scroll through your library in a responsive grid with tag autocomplete, full search syntax, sorting, filters, and saved searches.
- **Tag & Organize**: Edit tags (with implications and suggestions), safety ratings, sources, descriptions, related posts, and pools—or select multiple posts to tag, rate, pool, export, or delete in bulk.
- **Media Viewer**: View images (including animated GIF/PNG, AVIF, and JPEG XL), play videos, and open PDFs or Flash posts, complete with zoom and pan, image notes, and comments.
- **Drag-and-Drop Workflows**: Import files, folders, or links by dropping or pasting them into the window, with automatic duplicate and similar-post detection. Drag posts back out into other apps, open them in your default viewer, and keep viewed files cached locally.
- **Full Server Support**: Manage tags, categories, pools, comments, favorites, users, and edit history across multiple servers.
- **Desktop Native**: Follows your system light/dark theme, stores credentials in your OS keychain, and supports optional PIN and Touch ID (macOS) app lock. Choose **Share Link…** on macOS or Windows to send a post through the system share sheet. **Copy Link** works on all platforms.

## Install

Download the latest version from [Releases](https://github.com/mudkipme/maibooru/releases):

- **macOS**: `.dmg` (Apple Silicon & Intel)
- **Windows**: Installer (`.exe`) or portable `.zip` (x64 & ARM64)
- **Linux**: `.AppImage` (x86_64 & ARM64)

Maibooru checks for updates at launch and daily while running. In **Settings → About**, you can check manually, turn off checks, or enable automatic downloads and installation. Updates take effect on restart. These controls appear when the app can update its installation.

Stable builds follow stable releases. The [nightly build](https://github.com/mudkipme/maibooru/releases/tag/nightly) follows changes on `main`. Both verify signed updates before installation.

> **Note:** Windows installers and executables lack Authenticode signatures. If SmartScreen appears, choose **More info → Run anyway**. On Linux, video playback uses GStreamer, extended formats (AVIF, JPEG XL, PDF, Flash) use WebKitGTK 4.1, and saved logins require a Secret Service keyring.

## Development

Requires [Go](https://go.dev/dl/) 1.27.4 or later.

```sh
go tool mygo dev    # run the app with live rebuild
go test ./...       # run tests
go tool mygo build  # package the app for your current platform
```

For headless desktop automation, build with `go build -tags e2e`. Set `MAIBOORU_E2E_HEADLESS` to a temporary profile directory and `MYGO_AUTOMATION` to a socket path before launching. The [CI workflow](.github/workflows/ci.yml) shows how to drive the app with MyGo’s automation client. Leave `MAIBOORU_E2E_HEADLESS` unset to test a real window and web views.

## License

[MIT](LICENSE)
