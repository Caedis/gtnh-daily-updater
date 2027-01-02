# GTNH Daily Updater

Keeps an installed GTNH instance in line with the daily or experimental builds of the pack.

## Language

**Mod change**:
One mod to add, update or remove so that the instance matches the target build.
_Avoid_: diff entry, mod operation

**Launcher library**:
The lwjgl3ify files that live outside the mods folder and must match the version of the installed lwjgl3ify mod.
_Avoid_: forgePatches (only one of the files), lwjgl3ify jar (that is the mod)
