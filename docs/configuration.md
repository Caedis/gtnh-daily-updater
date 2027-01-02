# Configuration

## Profiles

Profiles are stored as TOML files under the OS-native user config directory:

- Linux: `${XDG_CONFIG_HOME:-~/.config}/gtnh-daily-updater/profiles`
- macOS: `~/Library/Application Support/gtnh-daily-updater/profiles`
- Windows: `%AppData%\gtnh-daily-updater\profiles`

Profiles previously stored under `~/.config/gtnh-daily-updater` on macOS/Windows are auto-migrated to the new location on first run.

Create and use a profile:

```bash
gtnh-daily-updater profile create main-client \
  --instance-dir "/path/to/instance" \
  --side client \
  --concurrency 8

gtnh-daily-updater update --profile main-client
```

Batch update profiles:

```bash
gtnh-daily-updater update-all main-client alt-server
```

- A flag given on the command line wins over the profile, which wins over the default
- Settings in the file are named like the flags; unknown ones are ignored with a warning
- `profile create` saves paths in full. A relative path written by hand depends on the folder you run the command from
- With `update-all`, a profile's `log-file` gets the log of that profile's update. The summary goes to the normal log, and `--log-file` puts everything in one file

## Caching, Downloads, and Logs

- The default mod cache and log directories live under the OS-native user cache directory:
  - Linux: `${XDG_CACHE_HOME:-~/.cache}/gtnh-daily-updater/{mods,logs}`
  - macOS: `~/Library/Caches/gtnh-daily-updater/{mods,logs}`
  - Windows: `%LocalAppData%\gtnh-daily-updater\{mods,logs}`
- Caches/logs previously stored under `~/.cache/gtnh-daily-updater` on macOS/Windows are auto-migrated to the new location on first run.
- Disable cache with `--no-cache`
- Override cache location with `--cache-dir`
- Control parallel downloads with `--concurrency` (default: `6`)
- Mod downloads and cached jars are verified against the SHA256 in the GTNH mod catalog when it lists one; each cached jar keeps its hash in a `.sha256` file beside it
- Live download progress shows the longest-running file, its size, and the total speed. With `--verbose`, or when output is not a terminal, one line is printed per file instead
- Logs are written to `<timestamp>.log` in the log directory above, or to the file given with `--log-file`; debug output is always written to the log file regardless of the `-v` flag
- `<timestamp>.log` files older than 30 days are deleted from the log directory on the next run that logs there. Files with other names are kept

## GitHub Token

Provide token via env var:

```bash
export GITHUB_TOKEN=your_token_here
```

Or pass per command:

```bash
gtnh-daily-updater update --github-token your_token_here
```

GTNH mods are downloaded from GitHub with the token (if set), then from GitHub without it, then from the GTNH Maven. `github:` extras use the same order for both the release lookup and the download, but never use Maven. Translations and the guide lookup also fall back to no token. The token is only sent to the GitHub API.

## CurseForge API Key

Required to use `curseforge:` extra mod sources. Get a key at https://console.curseforge.com/.

Provide via env var:

```bash
export CURSEFORGE_API_KEY=your_key_here
```

Or pass per command:

```bash
gtnh-daily-updater update --curseforge-key your_key_here
```

## Self-Update

The tool can check GitHub for newer releases at startup and install them on demand. Both behaviors are off by default.

A global config file is created on first run at:

- Linux: `${XDG_CONFIG_HOME:-~/.config}/gtnh-daily-updater/config.toml`
- macOS: `~/Library/Application Support/gtnh-daily-updater/config.toml`
- Windows: `%AppData%\gtnh-daily-updater\config.toml`

```toml
auto_update_check = false
include_prereleases = false
```

When `auto_update_check = false` (default), the tool prints a one-line hint pointing to the config file. When `true`, each invocation queries GitHub (3s timeout, silent on failure) and prints a notice if a newer release is available.

Install the latest release:

```bash
gtnh-daily-updater self-update            # prompts for confirmation
gtnh-daily-updater self-update --yes      # skip prompt (non-interactive)
gtnh-daily-updater self-update --prerelease
```

The downloaded zip's SHA256 is verified against the digest published by the GitHub release API before the running binary is replaced. On Windows, the previous binary is left as `<exe>.old` and removed on next startup.
