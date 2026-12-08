# Go SDK

| **English** | [日本語](README.ja.md) |

The Go SDK is the module side of the [module protocol](../README.md), in
two packages of this repository:

| Package | Contents |
|---|---|
| [`pkg/module/adapter`](../../pkg/module/adapter) | The `Module` interface, `Metadata`, `Support`, `LoadMetadata` and the settings types |
| [`pkg/module/plugin`](../../pkg/module/plugin) | `Serve`, which runs a `Module` as a module program |
| [`pkg/tracking`](../../pkg/tracking) | `TrackingData` and the Unified Expressions shape indices |

`plugin.Serve` handles the command line (`--info`, `--vfgmod=true`,
`--settings=<json>`), the wire format, logging to the host and recovering
from panics.

## Install

```sh
go get github.com/SayukiDev/VRCFaceTrackingGO@latest
```

## Write a module

1. Implement `adapter.Module`:

   ```go
   type Module interface {
       ID() string                 // stable, e.g. "MyModule"
       Metadata() Metadata
       Supported() Support         // what the module can provide
       Initialize(ctx context.Context, logger *zap.Logger, avail Support) (Support, error)
       Update(ctx context.Context, data *tracking.TrackingData) error
       Teardown() error
   }
   ```

   - `Initialize` opens the device. `avail` is what the host still needs;
     return the subset the module will provide.
   - `Update` writes the current state into `data`, which keeps its values
     between calls, and returns at once. Receive from the device in a
     goroutine started by `Initialize`, keep only the newest values, and
     copy them out in `Update`; reading the device in `Update` lets data
     pile up when the device sends faster than the host asks.
   - `Teardown` releases the device.
   - Log with the `logger` passed to `Initialize`; it is forwarded to the
     host's log. Never write to stdout.

2. Keep the metadata in `metadata.json` next to the code and embed it with
   its icons:

   ```json
   {
     "name": "My Module",
     "description": "Provides ...",
     "author": "me",
     "version": "1.0.0",
     "usageInstructions": "Start ... before activating this module",
     "icons": ["icon.png"],
     "platforms": ["windows", "linux"]
   }
   ```

   ```go
   //go:embed metadata.json icon.png
   var files embed.FS

   var metadata = adapter.MustLoadMetadata(files, "metadata.json")
   ```

3. Serve it from `main`:

   ```go
   func main() { plugin.Serve(New()) }
   ```

4. Build it as `<id>.<GOOS>.<GOARCH>.vfgmod` (see the
   [suffix table](../README.md#module-program)) and install it from the
   Modules page:

   ```sh
   # Windows x64
   go build -ldflags="-s -w" -o MyModule.windows.amd64.vfgmod .
   ```

## Settings

A module that needs configuration declares its
[settings](../README.md#settings) in `metadata.json`. The host shows them
on the Modules page, stores what the user enters and hands the values to
the module when it loads it, so the module needs no settings file and no
environment variables.

```json
"settings": [
  { "key": "host", "type": "string", "default": "127.0.0.1",
    "label": { "en": "Listen address", "ja": "待ち受けアドレス" } },
  { "key": "port", "type": "int", "default": 8888, "min": 1, "max": 65535,
    "label": { "en": "Port", "ja": "ポート" } }
]
```

Implement `adapter.Configurable` to receive them:

```go
func (m *Module) Configure(values adapter.SettingValues) {
	m.host = values.String("host")
	m.port = values.Int("port")
}
```

- `Configure` is called once, before `Initialize`, with the value of every
  declared setting. `SettingValues` has `Bool`, `Int`, `Float` and `String`
  (also for an `enum`).
- The values are already valid for the declaration (type, `min` / `max`,
  `options`), and a setting the user never changed has its `default`.
  Check anything else, such as whether a string is an IP address, in
  `Initialize` and return an error.
- A changed setting does not reach a running module. The host asks the
  user to reload the modules, which starts the program again.
- To have the defaults without the host (in tests, or in `New`), call
  `m.Configure(adapter.ResolveSettings(metadata.Settings, nil))`.

Modules inside this repository live in `modules/<id>` and are built with
`go run ./cmd/build`, which also reads `platforms` and adds them to the
installer. A module that needs files next to its program sets
`"format": "vfgmodf"` in `metadata.json` and puts them in
`modules/<id>/bundle/all` (every platform) or
`modules/<id>/bundle/<GOOS>_<GOARCH>` (one platform, e.g.
`bundle/windows_amd64`). The command then packs it as a module archive
with the program as `index.vfgmod`, those files and the module's `LICENSE`.

## Write a driver

A driver bundles several modules in one program (see
[Driver programs](../README.md#driver-programs)). Implement each module as
above and serve them together:

```go
func main() {
	plugin.ServeDriver(plugin.Driver{Identity: plugin.Identity{
		ID:       "MyDriver",
		Metadata: adapter.MustLoadMetadata(files, "metadata.json"),
	}}, face.New(), eye.New())
}
```

The host starts the program with `--source=<id>` for each module it
loads; `ServeDriver` serves that one module.

A driver that can take more modules sets `InstallAble` and is served with
`plugin.ServeDriverOps`; a module it can remove again implements
`adapter.Removable`. See
[Adding and removing modules](../README.md#adding-and-removing-modules).

```go
plugin.ServeDriverOps(
	plugin.Driver{Identity: id, InstallAble: true, ModuleSuffix: []string{".zip"}},
	plugin.DriverOps{
		Install: func(path string) error { return store.Add(path) },
		Remove:  func(id string) error { return store.Delete(id) },
	},
	store.Modules()...,
)
```

Settings declared in the driver's `metadata.json` are shared by all of its
modules and shown on the driver's card. A module receives them by
implementing `adapter.DriverConfigurable`; `ConfigureDriver` is called
before `Configure`. A module may still declare settings of its own in its
`Metadata`.

```go
func (m *Module) ConfigureDriver(values adapter.SettingValues) {
	m.speed = values.Float("speed")
}
```

## Example

[`example`](example) is a demo module that needs no hardware: it moves the
jaw, smile, eyes and blinks on its own, and has settings for the blinks
and the gaze.

```sh
go build -o Demo.windows.amd64.vfgmod ./SDK/Golang/example
```

[`example-driver`](example-driver) is a demo driver with three such modules
(eye only, face only, both) and a driver setting for the animation speed.
It is also `InstallAble`: the + button on its card adds a module from a
file like [`sample-module.json`](example-driver/sample-module.json), and
the added modules can be uninstalled on their own.

```sh
go build -o DemoDriver.windows.amd64.vfgmod ./SDK/Golang/example-driver
```
