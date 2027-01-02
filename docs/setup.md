# Setting Up an Instance

The instance directory (`--instance-dir`) depends on the layout:

- Prism/MultiMC clients: the folder that contains the `.minecraft` folder, not the `.minecraft` folder itself
- Servers: the root of the server folder, the one that contains `mods`, `config`, etc.

## New Instance

`install` downloads a build from [GTNH-Daily-Builds](https://github.com/GTNewHorizons/GTNH-Daily-Builds/releases) and starts tracking it:

```bash
gtnh-daily-updater install --instance-dir "/path/to/new-instance" --side client
```

The directory must be empty or not exist yet. For Prism/MultiMC, use a new folder inside the launcher's `instances` folder.

| Option | Description |
| --- | --- |
| `--side client\|server` | Install the client or server pack |
| `--java8` | Install the Java 8 build instead of the Java 17+ one. Also excludes `lwjgl3ify`, which Java 8 builds do not include |
| `--daily 933` | Install a specific build by its run number, as long as its release still exists |
| `--name "My GTNH"` | Set the name shown in Prism/MultiMC (client only). Updates keep a custom name; without it, the name follows the pack version |

Only daily builds can be installed this way. No `init` is needed afterwards.

## Existing Instance

`init` starts tracking an instance you already have:

```bash
gtnh-daily-updater init --instance-dir "/path/to/instance" --side client
```

The installed build is read from the version the pack stamps into its config files, and its config version is looked up from that build's manifest.

### Setting the Config Version Yourself

Pass `--config` when:

- the version files are missing, customized, or disagree with each other
- the instance was updated with `--latest` and has no state file

```bash
gtnh-daily-updater init \
  --instance-dir "/path/to/instance" \
  --side client \
  --config 2.9.0-nightly-2026-02-10
```

Add `--mode experimental` for experimental packs.

**A `--config` that does not match the instance will not work correctly.**

Config versions can be found in the [modpack releases](https://github.com/GTNewHorizons/GT-New-Horizons-Modpack/releases). For daily and experimental builds, the config version is found in the `gtnh-XXXXXX-manifest.json` build artifact and will likely be `2.X.0-nightly-<daily build date>`.

## Next Steps

```bash
gtnh-daily-updater status --instance-dir "/path/to/instance"            # check current status
gtnh-daily-updater update --instance-dir "/path/to/instance" --dry-run  # preview changes
gtnh-daily-updater update --instance-dir "/path/to/instance"            # apply update
```
