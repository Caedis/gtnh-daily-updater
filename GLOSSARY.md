# GTNH Daily Updater

Keeps an installed GTNH instance in line with the daily or experimental builds of the pack.

## Language

**Mod change**:
One mod to add, update or remove so that the instance matches the target build.
_Avoid_: diff entry, mod operation

**Update plan**:
Everything that must change for an instance to match the target build: mod changes, the config version and the launcher library.
_Avoid_: diff, changeset

**Extra mod**:
A mod the user adds on top of, or instead of, the pack's own.
_Avoid_: custom mod, additional mod

**Extra source**:
Where an extra mod comes from: the GTNH assets DB, GitHub, CurseForge, Modrinth or a direct URL.
_Avoid_: provider, origin

**Launcher library**:
The lwjgl3ify files that live outside the mods folder and must match the version of the installed lwjgl3ify mod.
_Avoid_: forgePatches (only one of the files), lwjgl3ify jar (that is the mod)
