# Resource Packs

Client resource packs in `resourcepacks/` that declare a [GTNHLib update source](https://github.com/GTNewHorizons/GTNHLib/blob/master/docs/resource-packs.md#tell-players-about-updates) can be updated, even when the mods and configs are up to date.

Update only the client resource packs, leaving mods and configs alone:

```bash
gtnh-daily-updater update-resource-packs --instance-dir "/path/to/instance"
```

Or pass `--resource-packs` to `update` or `update-all` to update them along with the rest (or set `resource-packs = true` in a profile). It is off by default:

```bash
gtnh-daily-updater update --instance-dir "/path/to/instance" --resource-packs
```

## How Packs Are Updated

Both check every ZIP in `resourcepacks/` whose `pack.mcmeta` has a `gtnh_resource_pack_updater` section, whether or not the pack is enabled in game. Other packs and unpacked folders are left alone.

- The newest of the 10 latest GitHub releases that supports the instance's GTNH version is used, including pre-releases, as GTNHLib does in game
- A pack is replaced when that release has a higher `pack_version`, or the same version and the installed copy does not list the instance's GTNH version
- The new ZIP keeps its release filename and the old ZIP is removed, including any local edits. If the old pack is enabled in `options.txt`, the new one takes its place in the list
- Close Minecraft first, since it can overwrite `options.txt` with the old filename
- If a release has several ZIPs, the one whose `pack.mcmeta` description matches the installed pack is used, ignoring version numbers. If that does not leave exactly one, the pack is kept and a warning is shown
- `--dry-run` does not check resource packs
