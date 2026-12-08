# VRCFaceTracking Bridge

A driver that runs [VRCFaceTracking](https://github.com/benaclejames/VRCFaceTracking)
tracking modules (C# `ExtTrackingModule` assemblies) in VRCFaceTrackingGO.
Each bundled module appears as its own module on the Modules page; the
bridge itself is listed under Drivers.

This is a prototype. It needs the .NET 9 runtime.

## How it works

The bridge is a .NET program shipped as a module archive
(`VRCFTBridge.<os>.<arch>.vfgmodf`). Its modules live in `modules/<name>/`,
laid out as VRCFaceTracking installs them: the module assembly and its
files plus VRCFaceTracking's `module.json`.

- `--info` lists every module that loads. The ID is `VRCFT-<ModuleId>` from
  `module.json` (or `VRCFT-<folder>` without one); name, author and so on
  come from `module.json`, and the supported tracking kinds from the
  module's `Supported`.
- `--source=<id>` loads that one module into its own
  `AssemblyLoadContext` and serves it. As in VRCFaceTracking, its `Update`
  runs in a loop on its own thread; each host Update returns the latest
  `UnifiedTracking.Data` at once. An exception in `Update` ends the process
  and the host restarts the module.

The bridge is `installable` and its modules are `removable`: the **+**
button on the driver's card adds a module, and each module can be
uninstalled on its own.

- `--install=<path>` takes a `.zip` of a module folder (as VRCFaceTracking's
  registry distributes them) or a single module `.dll`, the two suffixes
  the bridge names in `moduleSuffix`, and puts it into `modules/<name>/`.
  Run by hand it also takes a module folder. A file that holds no
  `ExtTrackingModule` the bridge can load is refused. A module with the same
  folder name or the same ID is replaced.
- `--remove=<id>` deletes the folder of that module.

Modules are built against `VRCFaceTracking.Core` / `VRCFaceTracking.SDK`.
`Upstream/` builds assemblies with those names from VRCFaceTracking's
sources, limited to what modules use: the SDK as is, and from the core the
tracking data types, `UnifiedTracking.Data` / `EyeImageData` /
`LipImageData`, `Utils` and the type forwards older modules rely on.

## Limitations

- Modules that use other parts of VRCFaceTracking (the parameter mutator,
  OSC, settings, its UI) fail to load or to run.
- Module icons are not shown: VRCFaceTracking modules only set them in
  `Initialize`.
- Modules can be bundled when the bridge is built (`BundledModule` items in
  `VRCFTBridge.csproj`, see `Samples/DemoModule`).
- Updating the bridge replaces its folder, and with it the modules that
  were added afterwards; add them again.
- Modules built for a newer .NET than the bridge's runtime cannot load.
- The installer does not include the bridge; install the `.vfgmodf` from
  the Modules page.

## Building

`go run ./cmd/build` publishes it with the .NET SDK (skipped when `dotnet`
is not installed) into `build/bin/modules/VRCFTBridge.<os>.<arch>.vfgmodf`.

## Credits

`Upstream/` contains code from VRCFaceTracking, Copyright 2024 benaclejames,
licensed under the Apache License 2.0; see [Upstream/LICENSE](Upstream/LICENSE).
