# gtnh-daily-updater

CLI tool for installing GregTech: New Horizons daily builds and keeping instances up to date with GTNH daily or experimental manifests.

It tracks installed mods, downloads changes, and applies config updates using git to merge pack changes while preserving user edits.

> [!WARNING]
> Always make a full instance backup before first using this program.
>
> It only updates from a daily to a daily, or an experimental to an experimental.
> If coming from the old gtnh-nightly-updater jar, it is best to start from scratch and manually copy any user added mods and config changes (as well as the other folders on the wiki page about updating).

## Features

- Installs a daily build into a new instance, or tracks an existing one
- Updates mods to manifest-pinned versions, with SHA256 verification and caching
- Merges pack config updates with your own edits (pack wins on conflicts)
- Updates language packs, the client guide, and the packed default quests
- Optionally updates [client resource packs](docs/resource-packs.md)
- Supports [excluded mods and extra mods](docs/extra-mods.md) from GitHub, CurseForge, Modrinth, or a URL
- Supports [profiles](docs/configuration.md#profiles) and batch updates of several instances

## Installation

Download the version for your OS from [Releases](https://github.com/Caedis/gtnh-daily-updater/releases) (Linux, Windows, and macOS) and run it from the command line. Go is not required.

Putting it somewhere in your PATH, such as `~/.local/bin` on Linux, lets you run it from anywhere.

To build it yourself, see [Building from Source](docs/building.md).

### Requirements

- Network access to GTNH manifests (`raw.githubusercontent.com`), the DreamAssemblerXXL mod catalog (`codeload.github.com`), and mod download sources
- Git (for config updates, skipped if missing)
- Optional [`GITHUB_TOKEN`](docs/configuration.md#github-token) for private GitHub downloads or higher API limits

## Quick Start

1. Install the latest daily into a new, empty directory:

   ```bash
   gtnh-daily-updater install --instance-dir "/path/to/instance" --side client
   ```

   Or start tracking an existing instance:

   ```bash
   gtnh-daily-updater init --instance-dir "/path/to/instance" --side client
   ```

   Use `--side server` for servers. For Prism/MultiMC, the instance directory is the folder that contains `.minecraft`, not `.minecraft` itself.
   See [Setting Up an Instance](docs/setup.md) for Java 8 builds, specific dailies, and instances whose version cannot be detected.

2. Preview changes:

   ```bash
   gtnh-daily-updater update --instance-dir "/path/to/instance" --dry-run
   ```

3. Apply the update:

   ```bash
   gtnh-daily-updater update --instance-dir "/path/to/instance"
   ```

## Commands

| Command | Description |
| --- | --- |
| `install` | Download a daily build into an empty directory and track it |
| `init` | Start tracking an existing instance |
| `status` | Compare local state with the latest manifest |
| `update` | Update a single instance |
| `update-all <profile> [profile...]` | Update multiple saved profiles sequentially |
| `update-resource-packs` | Update only the client resource packs |
| `config diff [--all] [path]` | Show tracked file drift, or the diff for one path |
| `exclude add\|remove\|list` | Skip selected manifest mods |
| `extra add\|remove\|list` | Manage non-manifest mods |
| `profile create\|list\|show\|delete` | Manage reusable option sets |
| `self-update` | Install the latest release of this tool |

Run `gtnh-daily-updater <command> --help` for all options.

## Documentation

- [Setting Up an Instance](docs/setup.md): `install` and `init` in detail
- [Excludes and Extra Mods](docs/extra-mods.md): skip, add, or replace mods
- [Resource Packs](docs/resource-packs.md): update client resource packs
- [Configuration](docs/configuration.md): profiles, caching, logs, API keys, self-update
- [How Updates Work](docs/how-it-works.md): what gets updated, state files, config merging, version stamping
- [Building from Source](docs/building.md): building, Windows manifest, tests
