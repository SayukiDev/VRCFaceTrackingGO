# Rust SDK

| **English** | [日本語](README.ja.md) |

`vrcftgo-sdk` is the module side of the [module protocol](../README.md) for
Rust, built on tokio. [`serve`](src/serve.rs) handles the command line
(`--info`, `--vfgmod=true`, `--settings=<json>`), the wire format, the
async runtime and teardown when the host goes away.

## Install

```toml
[dependencies]
vrcftgo-sdk = { git = "https://github.com/SayukiDev/VRCFaceTrackingGO" }
tokio = { version = "1", features = ["time"] }   # only if you use tokio yourself
serde_json = "1"                                 # for log fields
```

## Write a module

```rust
use vrcftgo_sdk::{Logger, Metadata, Module, Result, Support, TrackingData, UnifiedExpression};

struct MyModule;

impl Module for MyModule {
    // Stable: the settings key and the installed file name.
    fn id(&self) -> &str { "MyModule" }

    fn metadata(&self) -> Metadata {
        Metadata {
            name: "My Module".into(),
            description: "Provides ...".into(),
            icons: vec![include_bytes!("icon.png").to_vec()],
            platforms: vec!["windows".into(), "linux".into()],
            ..Default::default()
        }
    }

    fn supported(&self) -> Support { Support::BOTH }

    // Open the device. `avail` is what the host still needs.
    async fn initialize(&mut self, logger: &Logger, avail: Support) -> Result<Support> {
        logger.info("Started", serde_json::Value::Null);
        Ok(avail)
    }

    // Write the current state; `data` keeps its values between calls.
    async fn update(&mut self, data: &mut TrackingData) -> Result<()> {
        data.set_shape(UnifiedExpression::JawOpen, 0.5);
        Ok(())
    }

    // Release the device.
    async fn teardown(&mut self) -> Result<()> { Ok(()) }
}

fn main() {
    vrcftgo_sdk::serve(MyModule);
}
```

- `initialize` returns the subset of `avail` the module will provide;
  `serve` drops anything outside it.
- `update` should return at once with the latest state. Receive from the
  device in a task spawned by `initialize`, keep only the newest values,
  and copy them out in `update`; reading the device in `update` lets data
  pile up when the device sends faster than the host asks. An error only
  skips the frame.
- Log with the `Logger` passed to `initialize`; it writes JSON lines to
  stderr, which the host forwards to its log. **Never print to stdout**: it
  carries the protocol.
- A panic ends the process; the host restarts the module.

Build it and install `<id>.<os>.<arch>.vfgmod` (see the
[suffix table](../README.md#module-program)) from the Modules page:

```sh
cargo build --release
# copy target/release/<binary>(.exe) to MyModule.windows.amd64.vfgmod (Windows x64)
```

## Settings

A module that needs configuration declares its
[settings](../README.md#settings) in `Metadata::settings`. The host shows
them on the Modules page, stores what the user enters and hands the values
to the module when it loads it, so the module needs no settings file and
no environment variables.

```rust
use vrcftgo_sdk::{Metadata, Setting, SettingValues};

fn metadata(&self) -> Metadata {
    Metadata {
        name: "My Module".into(),
        settings: vec![
            Setting::string("host", "127.0.0.1")
                .label("en", "Listen address")
                .label("ja", "待ち受けアドレス"),
            Setting::int("port", 8888).range(1.0, 65535.0).label("en", "Port"),
            Setting::choice("mode", "fast")
                .option("fast", &[("en", "Fast")])
                .option("smooth", &[("en", "Smooth")])
                .label("en", "Mode"),
        ],
        ..Default::default()
    }
}

fn configure(&mut self, settings: &SettingValues) {
    self.host = settings.str("host").to_owned();
    self.port = settings.int("port");
    self.smooth = settings.str("mode") == "smooth";
}
```

- Create a setting with `Setting::bool`, `int`, `float`, `string` or
  `choice`; the second argument is the default. `range`, `option`, `label`
  and `description` refine it.
- `configure` is called once, before `initialize`, with the value of every
  declared setting. `SettingValues` has `bool`, `int`, `float` and `str`
  (also for a choice).
- The values are already valid for the declaration, and a setting the user
  never changed has its default. Check anything else, such as whether a
  string is an IP address, in `initialize` and return an error.
- A changed setting does not reach a running module. The host asks the
  user to reload the modules, which starts the program again.

## Write a driver

A driver bundles several modules in one program (see
[Driver programs](../README.md#driver-programs)). Wrap each module in a
`BoxModule` and serve them together:

```rust
use vrcftgo_sdk::{BoxModule, Driver, Metadata};

fn main() {
    vrcftgo_sdk::serve_driver(
        Driver::new("MyDriver", Metadata { name: "My Driver".into(), ..Default::default() }),
        vec![BoxModule::new(FaceModule), BoxModule::new(EyeModule)],
    );
}
```

The host starts the program with `--source=<id>` for each module it
loads; `serve_driver` serves that one module.

A driver that can take more modules is made `installable` and served with
`serve_driver_with`; a module it can remove again returns `true` from
`Module::removable`. See
[Adding and removing modules](../README.md#adding-and-removing-modules).

```rust
vrcftgo_sdk::serve_driver_with(
    Driver::new("MyDriver", metadata).installable(true).module_suffix(&[".zip"]),
    DriverOps {
        install: Some(Box::new(|path| store::add(path))),
        remove: Some(Box::new(|id| store::delete(id))),
    },
    store::modules(),
);
```

Settings in the `metadata` of the `Driver` are shared by all of its
modules and shown on the driver's card. A module receives them in
`Module::configure_driver`, which is called before `configure`; it may
still declare settings of its own.

## Example

[`examples/demo.rs`](examples/demo.rs) is a demo module that needs no
hardware: it moves the jaw, smile, eyes and blinks on its own, and has
settings for the blinks and the gaze.

```sh
cargo build --release --example demo
# copy target/release/examples/demo(.exe) to DemoRust.windows.amd64.vfgmod (Windows x64)
```

## License

AGPL-3.0, like the rest of VRCFaceTrackingGO. A module that only implements
the protocol without using this crate does not have to use it.
