# Excludes and Extra Mods

## Excluding Mods

Skip mods that are in the manifest:

```bash
gtnh-daily-updater exclude add ModName AnotherMod
gtnh-daily-updater exclude list
```

## Adding Extra Mods

Extras come from the GTNH assets DB unless `--source` is given:

```bash
gtnh-daily-updater extra add Angelica
gtnh-daily-updater extra add SomeMod --source github:Owner/Repo
```

| `--source` | Mod comes from |
| --- | --- |
| (none) | GTNH assets DB |
| `github:Owner/Repo` | GitHub releases |
| `curseforge:12345` | CurseForge, latest release file |
| `curseforge:12345/67890` | CurseForge, pinned file |
| `modrinth:slug-or-id` | Modrinth, latest release |
| `modrinth:slug-or-id/versionID` | Modrinth, pinned version |
| `https://example.com/CustomMod.jar` | Direct URL |

CurseForge sources need an [API key](configuration.md#curseforge-api-key). Modrinth does not, but has a rate limit of 300 requests per minute per IP.

### Replacing a Manifest Mod

A same-name extra overrides the manifest entry, so there is no need to `exclude` the original version first. This is the supported way to swap, for example, the manifest's `journeymap-fairplay` for the unlimited build from the same release.

### Release Channels

CurseForge and Modrinth "latest" sources default to the release channel. Append `@beta` or `@alpha` to opt into less stable channels. A channel is cumulative, so `@beta` still picks a newer release over an older beta:

```bash
gtnh-daily-updater extra add jei --source curseforge:238222@beta
gtnh-daily-updater extra add journeymap --source modrinth:journeymap@alpha
```

Channels do not apply to pinned sources.

### Picking a Jar from a GitHub Release

When a GitHub release ships multiple variants, use `--match <regex>` to select one:

```bash
gtnh-daily-updater extra add journeymap \
    --source github:TeamJM/journeymap-legacy \
    --match "unlimited\.jar$"
```

The pattern must uniquely match one `.jar`, otherwise the candidate names are listed so you can refine it. Anchor the pattern to avoid matching `-dev`, `-sources`, or `-preshadow` variants:

- [JourneyMap](https://github.com/TeamJM/journeymap-legacy): `"unlimited\.jar$"`
- [GTNH-Web-Map](https://github.com/GTNewHorizons/GTNH-Web-Map): `"-\d+\.\d+\.\d+\.jar$"`
