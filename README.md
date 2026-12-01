# AI Touch Tracker

A local web page showing every file Claude Code touched: writes, edits, reads,
shell commands and the files those commands changed. A single Go binary with
the page built in. Runs on Linux, macOS and Windows and binds to 127.0.0.1 (or run it on a server with [Docker](#docker)).

**[Live demo](https://ryan6795.github.io/ai-touches/)** with made-up history ·
[Download](https://github.com/Ryan6795/ai-touches/releases/latest)

## Build

    go build -ldflags="-s -w" ./cmd/ai-touches                              # this machine
    GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" ./cmd/ai-touches    # Windows (.exe)
    GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" ./cmd/ai-touches    # Apple silicon
    go test ./...

Then run `ai-touches` (or double-click `ai-touches.exe`). Running it again
just opens the copy that's already running.

Flags: `-config FILE`, `-check` (validate the config and exit), `-port N`
(or `AI_TOUCHES_PORT`), `-listen ADDR` (or `AI_TOUCHES_LISTEN`),
`-allow-host NAME` (or `AI_TOUCHES_ALLOWED_HOSTS`, comma-separated), `-no-browser`, `-no-local`, `-sync-interval 15s`,
`-source NAME=SPEC`. Flags win over the config file.

## Config

Everything else lives in `config.json` in your config folder
(`~/.config/ai-touch-tracker/` on Linux, `%AppData%\ai-touch-tracker\` on
Windows, `~/Library/Application Support/ai-touch-tracker/` on macOS). All
fields are optional; unknown fields are errors, so typos don't fail silently.
Run `ai-touches -check` after editing.

```json
{
  "port": 8765,
  "listen": "127.0.0.1",
  "allowedHosts": [],
  "openBrowser": true,
  "syncInterval": "15s",
  "refreshSeconds": 5,
  "local": true,
  "claudeDir": "~/.claude",
  "sources": [
    {"name": "laptop", "ssh": "ryan@laptop"},
    {"name": "nas", "path": "/mnt/nas/backup/.claude/projects", "home": "/home/ryan"}
  ],
  "rules": [
    {"name": "noise", "paths": ["**/node_modules/**", "**/.git/**", "/tmp/**"], "hide": true},
    {"name": "secrets", "paths": ["~/.ssh", "**/.env*", "*.pem"], "actions": ["modify"],
     "flag": "secrets", "severity": "high"},
    {"name": "system", "paths": ["/etc", "/usr"], "actions": ["modify"], "flag": "system files", "severity": "high"},
    {"name": "force", "command": "rm\\s+-\\w*r\\w*f|push\\s+--force", "flag": "destructive"},
    {"paths": ["~/git/work"], "tag": "work"}
  ],
  "commands": [
    {"command": "mytool clean", "action": "delete"},
    {"command": "deploy", "action": "write", "args": "last"}
  ]
}
```

### Rules

A rule matches an event when **every** matcher it gives matches, then applies
its effects. Rules apply to events from every machine.

| Matcher | Matches |
|---|---|
| `paths` | any of these patterns. `*` and `?` stay within a folder, `**` spans folders, `~` is that machine's home. No slash means a file name anywhere (`*.pem`). A folder also matches everything inside it. Windows paths ignore case. |
| `actions` | `write`, `edit`, `read`, `create`, `delete`, `move`, `copy`, `append`, `chmod`, `link`, `command`, `git …`, or `modify` for any change |
| `tools` | `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, `Read`, `Bash`, `PowerShell` |
| `sources` | source names, e.g. `local`, `laptop` |
| `command` | a regular expression on the shell command (applies to the command and the files it touched) |

| Effect | Does |
|---|---|
| `hide: true` | drops the event entirely |
| `tag` | adds a `#tag` badge and a tag filter |
| `flag` + `severity` | adds a ⚑ badge (`low`, `medium` default, `high`) and a "flagged" count in the header that filters to those files |

### Custom commands

Teach the shell parser your own tools. `command` is the program plus any
subcommand words; `args` says which arguments are the files: `all` (default,
every non-flag argument), `first`, `last`, or `cwd` (the working folder).
Custom commands win over built-in ones.

## Other machines

Add history from other computers with `-source NAME=SPEC` (repeatable):

    -source laptop=ssh://ryan@laptop                 # reads ~/.claude/projects there
    -source nas=/mnt/nas/backup/.claude/projects     # any mounted folder

or list them under `sources` in `config.json` (above). An SSH source takes
`ssh`, and optionally `port` and `root` (the remote transcripts folder); a
folder source takes `path`, and optionally `home` for `~` in rules.

**SSH** needs key-based login (no password prompts). If the remote has the
same OS and CPU type, the tracker copies itself to
`~/.cache/ai-touch-tracker/` there once and uses that; otherwise (e.g. a
Windows remote) put an `ai-touches` built for that machine on its PATH. Transcripts are mirrored into the local
cache folder, fetching only new bytes each sync, and file status and
"View current" work live.

**Folders** (network shares, sshfs, backups) are read in place, but the files
they mention live elsewhere, so "changed since" / "missing" aren't shown.

## Docker

To run it on a server and send every machine's history there, use the
`Dockerfile` and `compose.yaml`:

1. Put `config/ai-touch-tracker/config.json` next to `compose.yaml`, listing
   your machines as SSH sources (`{"name": "laptop", "ssh": "ryan@laptop"}`).
2. Mount a private key that can SSH into those machines. Its public key goes in
   their `authorized_keys`. The container runs as UID 1000; build with
   `--build-arg UID=…` if your key belongs to another user.
3. Set `AI_TOUCHES_ALLOWED_HOSTS` to the names you browse to: the server's
   hostname, its IP, or your reverse-proxy domain.
4. Run `docker compose up -d` and open `http://myserver:8765/`.

Linux amd64 machines get the helper copied over automatically. Other machines
need `ai-touches` on their PATH. Host keys are trusted the first time they're
seen and are kept in the `cache` volume.

The page shows file contents and has no login, so keep it on your LAN or VPN,
or put it behind a reverse proxy that requires a login.

## Layout

    cmd/ai-touches/     entry point: flags, wiring; `ai-touches agent` is the SSH helper
    internal/models/    data types: events, sessions, files, sources, config, helper protocol
    internal/config/    loads and checks config.json
    internal/rules/     applies hide / tag / flag rules
    internal/tracker/   reads transcripts into models, builds the page's summary
    internal/shell/     which files a Bash command touched
    internal/paths/     Windows / POSIX path handling
    internal/source/    sources: this machine, folders, SSH sync and helper
    internal/server/    HTTP API, localhost only
    web/                the page (index.html), built into the binary

## Limits

Files changed by shell commands are a best-effort guess from Bash syntax.
PowerShell commands are listed but their file changes aren't inferred.
