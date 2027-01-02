# How Updates Work

## What Gets Updated

- **Mods** are updated to the versions the manifest pins. With `--latest`, the newest non-pre releases are used when available (only use this if you know what you are doing). Mods stay on the source the manifest pins, e.g. the GTNH fork rather than upstream.
- **lwjgl3ify launcher library**: the lwjgl3ify files outside `mods/` are kept at the version of the installed mod, and installed again if an earlier update could not finish them.
- **Configs** are merged using git, see [Config Tracking](#config-tracking).
- **Language pack**: the active language pack is updated on daily clients. Files included in the official translation ZIP replace local copies, including local edits. A pack whose `GregTech_<language>.lang` was deleted is installed again.
- **Client guide**: the release marked Latest in GTNH-Guide-Pack is checked even when the mods and configs are up to date. The installed guide is kept if that release targets a different GTNH version. Guide downloads are cached alongside mods.
- **Default quests**: the packed quests (`config/betterquesting/DefaultQuests.json.gz`) are installed from the pack release matching the installed config version, replacing local edits, and again if the file was deleted. Only the needed parts of the release ZIP are downloaded.
- **Resource packs** are only updated on request, see [Resource Packs](resource-packs.md).
- **Displayed version** is stamped into the instance, see [Version Stamping](#version-stamping).

## State and Paths

- Local state is stored at `<instance-dir>/.gtnh-daily-updater.json`
- That state records `display_version`, the pack version as shown in game, so the next run can report what you upgraded from; instances updated before it existed fall back to the config version once
- `launcher_library_version` records the installed lwjgl3ify launcher library; if it is missing, a library that is already there is assumed to match
- On Prism/MultiMC layouts, game files are resolved under `<instance-dir>/.minecraft/`
- On server/other layouts, game files are resolved directly under `<instance-dir>/`

## Working Out Changes

- `update`, `update --dry-run` and `status` use the same check, so they agree. The exception is `--latest`, which `status` does not support: it compares with the versions the manifest pins. The check looks at the jars on disk, not only at the state file, and `status` changes nothing
- An instance is up to date when its mods, config version and lwjgl3ify launcher library match the target build. A newer build that changes none of them does not count as an update
- Only jars Forge loads count as installed: those in `mods/` and `mods/1.7.10/`. To keep a mod out, use `exclude` or disable it in the launcher; moving its jar to another folder makes the next update add it again
- If two enabled jars of the same mod are found, both files are named in a warning. Remove one of them, as Forge does not start with duplicates

## Applying Mod Changes

- All changed jars, and the launcher library when needed, are downloaded to `<game-dir>/.gtnh-mods-tmp/` before any installed file is touched. If a download fails, the installed mods stay as they were
- If replacing the jars fails partway, e.g. because the game is still running, the previous jars are put back
- Mods disabled in the launcher (`.jar.disabled`) stay disabled when they are updated
- The installed mods are saved to the state file before configs are merged, so a failed config merge is retried on the next run without downloading the mods again

## Config Tracking

- Config files are tracked in a git repo at `<game-dir>/.gtnh-configs/` on a `local` branch; pack updates are applied via `git merge -X theirs` (pack wins on conflicts)
- Tracked items: `config/`, `journeymap/` (preserving `data/`), `resourcepacks/` (client only), `serverutilities/`, `servers.json` (client only)
- The repo skips locale, guide and packed quest files that the release build adds on top of the pack tag (`config/txloader/load/*/lang/`, `config/txloader/load/*/guidenh/`, `config/guidenh/DefaultGuide.zip`, `config/betterquesting/DefaultQuests.json.gz`) unless the pack tag tracks them; the files stay on disk, and an older repo untracks them on the next `update`
- When `DefaultQuests.json.gz` is installed, the split files in `config/betterquesting/DefaultQuests/` are kept identical to the pack tag; BetterQuesting prefers the packed file
- `config diff` shows your changes relative to the pack version (`git diff <configVersion>..local`)
- `config diff "GregTech/Pollution.cfg"` shows diff for a specific file or folder (also accepts `config/GregTech/Pollution.cfg` and the other tracked items, e.g. `servers.json`)
- Config tracking requires git; config updates are skipped gracefully if git is unavailable or the repo hasn't been initialized yet

## Version Stamping

After each update the installed pack version is written into the same files
DreamAssemblerXXL stamps when it builds a release, so the main menu, the
dreamcraft and DreamCoreMod configs, the server MOTD and the Prism instance
name all match what you have installed:

- `config/txloader/load/mainmenu/version.txt`
- `config/GTNewHorizons/dreamcraft.cfg` (`S:ModPackVersion`)
- `config/DreamCoreMod.properties` (`displayedModpackVersion`)
- `server.properties` (`motd`) — only when the MOTD is still `GT:New Horizons`, alone or followed by a version
- `instance.cfg` (`name`) — only when the name is still `GTNH`, alone or followed by a version

The stamped string matches DreamAssemblerXXL's, e.g. `2.9.x (Daily 648) - 2026-07-28`.
Under `--latest` the mods are newer than the counted build, so the count is marked:
`2.9.x (Daily 648+) - 2026-07-28`.

Missing files are skipped and never created, and a customized MOTD or instance
name is left alone. `config/DreamCoreMod.properties` is the one file where a
missing key is added rather than skipped. Pass `--no-version-stamp` (or set
`no-version-stamp = true` in a profile) to turn it off.

Because stamping runs after the git-backed config snapshot, the stamped lines
show up as local modifications in `config diff` on the following run.

Stamping is skipped when a config update itself was skipped — that is, when the
pack version moved forward but the instance has no config tracking repo yet. Run
[`init`](setup.md#existing-instance) so the instance stops displaying a version it is not on. Note
that without git installed, configs are not updated but the version is still
stamped, so the displayed version can run ahead of the configs on disk.
