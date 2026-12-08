# Module SDK

| **English** | [日本語](README.ja.md) |

Tracking modules are separate programs. VRCFaceTrackingGO starts each
enabled module as a child process and talks to it over the child's
standard streams with a small binary request/response protocol.

The SDKs implement the module side of the protocol, so a module only has
to provide its tracking data:

| Language | SDK | Example |
|---|---|---|
| Go | [`pkg/module`](../pkg/module) ([guide](Golang/README.md)) | [`Golang/example`](Golang/example) |
| Rust | [`Rust`](Rust) (crate `vrcftgo-sdk`, tokio) | [`Rust/examples/demo.rs`](Rust/examples/demo.rs) |

The rest of this document describes the protocol itself, for writing a
module without an SDK. The reference implementation is
[`pkg/module/plugin`](../pkg/module/plugin): `Serve` is the module side,
`Client` the host side.

## Module program

A module program is an executable named `<id>.<os>.<arch>.vfgmod` installed
in the `Modules` folder of the application's data directory:

| OS | Module folder |
|---|---|
| Windows | `%APPDATA%\VRCFaceTrackingGO\Modules` |
| Linux | `~/.config/VRCFaceTrackingGO/Modules` |
| macOS | `~/Library/Application Support/VRCFaceTrackingGO/Modules` |

The host recognises it only by the file name suffix, so a module may be
written in any language. `<os>` and `<arch>` name the platform the
program was built for, using Go's `GOOS` and `GOARCH` values; the host
only recognises and installs programs for its own platform:

| Platform | Suffix |
|---|---|
| Windows x64 | `.windows.amd64.vfgmod` |
| Windows ARM64 | `.windows.arm64.vfgmod` |
| Linux x64 | `.linux.amd64.vfgmod` |
| Linux ARM64 | `.linux.arm64.vfgmod` |
| macOS Intel | `.darwin.amd64.vfgmod` |
| macOS Apple silicon | `.darwin.arm64.vfgmod` |

Outside Windows the file must be executable; the Modules page installs it
that way.

A module that needs more files than its executable (libraries, data,
models, ...) ships as a **module archive** instead: a zip file named
`<name>.<os>.<arch>.vfgmodf` (e.g. `MyModule.windows.amd64.vfgmodf`) with
the program as `index.vfgmod` at its top level, next to those files.
Installing it from the Modules page extracts it into the folder
`<id>.<os>.<arch>.vfgmodf` in the module folder, and the host runs the
`index.vfgmod` inside; everything else about it is the same as for a single
file. Uninstalling removes the whole folder.

```sh
# Windows x64: put index.vfgmod and its files in a folder, then zip its contents
cd MyModule && zip -r ../MyModule.windows.amd64.vfgmodf .
```

A module that is not an executable of its own (a script run by an
interpreter, a .NET assembly, ...) can ship as a **launcher file**
instead: a JSON file named `<id>.<os>.<arch>.vfgmod.json` (e.g.
`MyModule.windows.amd64.vfgmod.json`) naming the command that runs it.

```json
{"Command": "python", "Args": ["C:/MyModule/mymodule.py"]}
```

The host runs `Command` with `Args` followed by its own arguments
(`--info`, `--vfgmod=true`, `--source=<id>`, `--settings=<json>`), so the
program behind it
sees the command lines below after the launcher's `Args`. A relative
`Command` that exists in the launcher's folder is run from there;
otherwise it is looked up in `PATH`. Installing it from the Modules page
copies only the JSON file to `<id>.<os>.<arch>.vfgmod.json`, so the files
it refers to must stay where they are (use absolute paths in `Args`).

Every module program runs with its own folder as the working directory, so
files shipped next to it can be opened with relative paths. For a launcher
file that is the module folder.

It must handle these command lines:

| Command line | Behaviour |
|---|---|
| `<prog> --info` | Print the module description as JSON to stdout and exit with code 0. |
| `<prog> --vfgmod=true` | Serve the host on stdin/stdout until stdin is closed. |
| `<prog> --vfgmod=true --settings=<json>` | The same, with the values of the module's [settings](#settings). Only a module that declares settings is started this way. |
| anything else | Refuse to run (e.g. print a hint to stderr and exit with a non-zero code). |

The last rule keeps a module that is opened by accident from touching any
device.

### Description (`--info`)

```json
{
  "id": "VirtualDesktop",
  "metadata": {
    "name": "Virtual Desktop",
    "description": "Provides face, eye and tongue tracking ...",
    "author": "SayukiDev",
    "version": "1.0.0",
    "pageUrl": "",
    "usageInstructions": "Make sure to install ...",
    "icons": ["<base64 PNG>"],
    "platforms": ["windows"]
  },
  "supported": { "eye": true, "expression": true }
}
```

- `id` is required and must match `^[A-Za-z0-9][A-Za-z0-9._-]*$`. It is
  the settings key and the installed file name, so it must never change.
  Modules with a duplicate ID are skipped.
- `metadata` is shown on the Modules page. `icons` are PNG images encoded
  as base64 strings.
- `platforms` lists the operating systems (Go `GOOS` values: `windows`,
  `linux`, `darwin`) the module is built and distributed for. It is
  optional; an empty list means every platform. `go run ./cmd/build` skips
  modules that do not list the current OS.
- `format` is how `go run ./cmd/build` packs a module of this repository:
  `vfgmod` (the default when omitted) for a single program file, `vfgmodf`
  for a module archive. The host ignores it.
- `supported` states what the module can provide before it is initialised.
- `metadata.settings` is optional and declares the values the user can
  change; see [Settings](#settings).
- The host waits at most 5 seconds for `--info`. It re-reads the
  description only when the file's size or modification time changes.

### Settings

A module that needs configuration (an address, a port, a mode) declares
its settings in `metadata.settings`. The host shows a form for them on the
Modules page, stores what the user enters and passes every value to the
module when it starts it. The module does not keep a settings file.

```json
"settings": [
  { "key": "host", "type": "string", "default": "127.0.0.1",
    "label": { "en": "Listen address", "ja": "待ち受けアドレス" },
    "description": { "en": "IPv4 address to listen on" } },
  { "key": "port", "type": "int", "default": 8888, "min": 1, "max": 65535,
    "label": { "en": "Port", "ja": "ポート" } },
  { "key": "mode", "type": "enum", "default": "fast",
    "label": { "en": "Mode" },
    "options": [
      { "value": "fast", "label": { "en": "Fast" } },
      { "value": "smooth", "label": { "en": "Smooth" } }
    ] }
]
```

| Field | Meaning |
|---|---|
| `key` | Names the value. Required, unique within the module, and matching `^[A-Za-z0-9][A-Za-z0-9._-]*$`. Do not change it between versions, or the stored value is lost. |
| `type` | `bool`, `int`, `float`, `string` or `enum` (one of `options`; its value is a string). |
| `default` | The value used until the user changes it. Required, and it must be valid for the type, within `min` / `max` and, for an `enum`, one of the `options`. |
| `label` | The name shown to the user, by locale (`en`, `ja`). The host uses the current language, then `en`, then `key`. |
| `description` | An optional explanation shown under the label, by locale like `label`. |
| `min`, `max` | Optional limits of an `int` or `float`. |
| `options` | The choices of an `enum`: `value` and an optional `label` by locale. |

A program whose settings are invalid (no default, an unknown type, a
duplicate key, ...) is not loaded.

When the host starts a module that declares settings, it adds
`--settings=<json>`: a JSON object with the value of **every** declared
setting by key, for example `--settings={"host":"127.0.0.1","port":8888,"mode":"fast"}`.
The host has already checked the values: a value of the wrong type or an
unknown option is replaced by the default, a number outside `min` / `max`
is moved to the nearest limit, and keys that are not declared are left
out. A module that declares no settings is started without the argument,
so existing modules keep working unchanged. Check what the declaration
cannot express (for example that a string is an IP address) in Initialize
and answer with an error.

The values are fixed for the lifetime of the process. Changing a setting
never talks to a running module: the host saves the new value, tells the
user that a reload is needed, and passes it the next time the modules are
loaded. A module that crashed is restarted with the values it was started
with.

The host keeps the values in `ModuleData/<id>/settings.json` inside the
application data folder, next to `Modules`. When uninstalling a module the
user chooses whether this data is deleted too.

## Driver programs

A driver is a module program that bundles several modules. It uses the
same file name, wire format and lifecycle; only the command line and
`--info` differ. The host lists the driver in its own section of the
Modules page and never loads the driver itself. Its modules appear in the
module list like any other module (same priority list, enabled flag and
eye / face choice). They are uninstalled together with the driver, unless
the driver lets the host [add and remove modules](#adding-and-removing-modules).

| Command line | Behaviour |
|---|---|
| `<prog> --info` | Print the driver description (below) and exit with code 0. |
| `<prog> --vfgmod=true --source=<id>` | Serve module `<id>` exactly like a module program would. |
| `... --settings=<json>` | Added when module `<id>` declares [settings](#settings): its values. |
| `... --driver-settings=<json>` | Added when the driver declares settings: the driver's values. |
| `<prog> --install=<path>` | Only for a driver that is `installable`: add the module at `<path>` to the driver and exit. |
| `<prog> --remove=<id>` | Only for a module that is `removable`: take module `<id>` out of the driver and exit. |
| anything else | Refuse to run, including `--vfgmod=true` without a source. |

```json
{
  "kind": "driver",
  "id": "PicoDriver",
  "metadata": { "name": "Pico Driver", "...": "..." },
  "modules": [
    { "id": "PicoFace", "metadata": { "...": "..." }, "supported": { "eye": false, "expression": true } },
    { "id": "PicoEye",  "metadata": { "...": "..." }, "supported": { "eye": true,  "expression": false } }
  ]
}
```

- `kind` is `"driver"`; a module program leaves it out. `supported` of the
  driver itself is ignored.
- `metadata.settings` of the driver declares settings shared by all of its
  modules. They are edited on the driver's card, stored under the driver's
  ID and passed to every module of the driver as `--driver-settings=<json>`,
  in the same form as `--settings`. A module inside a driver may declare
  settings of its own as well; the two do not share keys.
- `modules` must not be empty, except in an `installable` driver. Their IDs follow the module ID rules and
  share one namespace with every installed module and driver: a program
  that claims an ID that is already taken is skipped (or refused on
  install).
- The host starts one process per loaded module, each with its own
  `--source`, and restarts it with the same `--source` after a crash. Two
  modules of one driver therefore never share a process.

The Go SDK provides `plugin.ServeDriver`, the Rust SDK `serve_driver`.

### Adding and removing modules

A driver whose modules are files of its own kind can let the host change
them. It says so in `--info`:

```json
{
  "kind": "driver",
  "id": "PicoDriver",
  "installable": true,
  "moduleSuffix": [".zip"],
  "metadata": { "...": "..." },
  "modules": [
    { "id": "PicoFace", "removable": true, "metadata": { "...": "..." }, "supported": { "eye": false, "expression": true } }
  ]
}
```

- `installable` on the driver: its card gets a button that asks for a file
  and runs `<prog> --install=<path>`. The driver decides what a module file
  is and where it keeps it.
- `moduleSuffix` on an `installable` driver: the file name suffixes of its
  modules, each starting with a dot. The file dialog only offers such
  files and the host passes no others (case is ignored). Without it any
  file can be picked.
- `removable` on a module of the driver: the module can be uninstalled on
  its own, which runs `<prog> --remove=<id>`.
- Both do the work and exit: with code 0, or with another code and the
  reason on stderr, which the user is shown. Nothing may be written to
  stdout. The host stops the driver's running modules first (for a removal
  only that module), gives the program one minute, then reads `--info`
  again and tells the user that a reload is needed.
- A module whose ID another installed program already uses is removed again
  with `--remove` if it is `removable`, and the installation fails.

The Go SDK provides `plugin.ServeDriverOps` and `adapter.Removable`, the
Rust SDK `serve_driver_with` and `Module::removable`.

## Process lifecycle

1. The host starts `<prog> --vfgmod=true` with stdin, stdout and stderr
   connected to pipes (and, on Windows, no console window).
2. It sends **Initialize** once, with a 15 second timeout (configurable in
   the settings).
3. While the module is in use, it sends **Update** every 10 ms
   (configurable). Each Update must answer within 5 seconds.
4. When the module is stopped, the host sends **Teardown** (3 second
   timeout) and closes stdin. The module must exit on EOF; after 3 more
   seconds it is killed.

Modules end together with the host even if the host crashes: on Windows
the host puts every module in a kill-on-close job object, and on Linux the
kernel kills the module when its parent dies (`PR_SET_PDEATHSIG`). On
macOS there is no such facility; `plugin.Serve` exits when its parent
process changes, and modules in other languages should at least exit when
stdin reaches EOF.

If a module exits or an Update times out, the host restarts the program
and initialises it again with the support it had before. It waits 1 s
before the first restart and doubles the delay each time; after more than
3 failures within one minute it gives up. A restarted module that now
provides a different support is treated as a failure.

## Wire format

The host sends one request and waits for its response before sending the
next. All integers and floats are **little endian**.

### Requests

| Op | Byte | Payload |
|---|---|---|
| Initialize | `'I'` (0x49) | support (1 byte) |
| Update | `'U'` (0x55) | none |
| Teardown | `'T'` (0x54) | none |

An unknown op is a protocol error; the module should exit.

### Responses

```
success: 0x00  payload
error:   0x01  length (uint32)  message (length bytes, UTF-8)
```

Error messages are limited to 64 KiB. An Initialize error means the module
failed to start, and the host ends the process. An Update error only skips
that frame: such errors are expected (for example "no device") and are
logged at most once per 10 seconds while they repeat. A Teardown error is
logged.

| Request | Success payload |
|---|---|
| Initialize | granted support (1 byte) |
| Update | tracking data (416 bytes) |
| Teardown | none |

### Support byte

| Bit | Meaning |
|---|---|
| 0 (0x01) | eye tracking |
| 1 (0x02) | expression tracking |

In Initialize the host sends the kinds of tracking it still needs from
this module (another module may already provide the rest). The module
answers with what it will actually provide, which must be a subset.

### Tracking data

104 `float32` values (416 bytes) in this order:

| Offset | Count | Field |
|---|---|---|
| 0 | 4 | left eye: gaze X, gaze Y, pupil diameter (mm), openness |
| 16 | 4 | right eye: gaze X, gaze Y, pupil diameter (mm), openness |
| 32 | 2 | max dilation, min dilation |
| 40 | 88 | Unified Expressions shape weights |
| 392 | 6 | head: yaw, pitch, roll, position X, Y, Z |

- Gaze is a direction in tangent space: X = tan(yaw), right positive;
  Y = tan(pitch), up positive.
- Openness and shape weights are 0 (closed / neutral) to 1.
- Max and min dilation are the pupil diameter range seen so far; the host
  uses them to normalise the pupil size.
- Shapes are in the order of `tracking.UnifiedExpression` in
  [`pkg/tracking/expressions.go`](../pkg/tracking/expressions.go)
  (`EyeSquintRight`, `EyeSquintLeft`, `EyeWideRight`, ...), which follows
  the Unified Expressions specification of VRCFaceTracking.

The data is the module's complete current state, not a delta. Fields the
module does not track keep their initial values: openness 1, min dilation
999, everything else 0.

## Logging

stdout is reserved for the protocol; a module must never print anything
else there. Logs go to **stderr** as JSON lines in zap's format:

```json
{"level":"info","ts":1729500000.0,"logger":"PICO","msg":"Using port","port":29765,"legacy":false}
```

The host re-logs `level`, `logger`, `msg` and every extra field. Levels
above `error` are lowered to `error`, so a module cannot make the host
panic or exit. Lines that are not JSON (for example a crash trace) are
logged as warnings.

## Writing a module in Go or Rust

Use the SDKs: see the [Go guide](Golang/README.md) and the
[Rust crate](Rust/README.md).

## Writing a module in another language

Any language works as long as the result is an executable for the OS the
application runs on. The host starts the `.vfgmod` file directly, so it
must be a native program (PE on Windows, ELF on Linux, Mach-O on macOS),
not a script: bundle scripts into an executable (for example with
PyInstaller) and rename it to `<id>.<os>.<arch>.vfgmod`, or point a
launcher file (`<id>.<os>.<arch>.vfgmod.json`, see above) at the
interpreter. On Windows the host already
hides the console window, so a console program is fine. Set `platforms` in
the description to the operating systems you build it for.

Checklist:

- Accept exactly `--info` and `--vfgmod=true`, and refuse anything else. A
  module that declares [settings](#settings) also accepts
  `--settings=<json>` after `--vfgmod=true`.
- Put stdin and stdout in **binary mode** so no newline translation
  happens on Windows (`sys.stdin.buffer` in Python,
  `_setmode(_fileno(stdin), _O_BINARY)` in C, `Console.OpenStandardInput()`
  in .NET).
- **Flush** stdout after every response; the host blocks until it arrives.
- Never write anything but responses to stdout. Send logs and any library
  output to stderr.
- Keep one tracking data buffer for the whole session, start it with the
  initial values above, and update it in place on every Update.
- Answer Update at once with the latest state. Receive from the device in
  the background (a thread, or the device's own events) and keep only the
  newest values; reading the device inside Update lets data pile up when
  the device sends faster than the host asks. 5 seconds without an answer
  counts as a hang.
- Release the device on Teardown, and exit when stdin reaches EOF.

### Example (Python)

A minimal module that provides expression tracking only:

```python
import json
import struct
import sys

EXPRESSIONS = 88
FLOATS = 10 + EXPRESSIONS + 6          # eyes, shapes, head: 416 bytes
SHAPES = 10                            # float index of the first shape


def describe():
    return {
        "id": "MyModule",
        "metadata": {"name": "My Module", "description": "Example module",
                     "author": "me", "version": "1.0.0", "icons": []},
        "supported": {"eye": False, "expression": True},
    }


def log(level, msg, **fields):
    print(json.dumps({"level": level, "logger": "MyModule", "msg": msg, **fields}),
          file=sys.stderr, flush=True)


def ok(out, payload=b""):
    out.write(b"\x00" + payload)
    out.flush()


def fail(out, msg):
    b = msg.encode()
    out.write(b"\x01" + struct.pack("<I", len(b)) + b)
    out.flush()


def main():
    args = sys.argv[1:]
    if args == ["--info"]:
        json.dump(describe(), sys.stdout)
        return
    if args != ["--vfgmod=true"]:
        print("Install this module from the Modules page.", file=sys.stderr)
        sys.exit(2)

    stdin, out = sys.stdin.buffer, sys.stdout.buffer
    sys.stdout = sys.stderr            # stray prints must not corrupt the stream

    data = [0.0] * FLOATS
    data[3] = data[7] = 1.0            # left / right eye openness
    data[9] = 999.0                    # min dilation

    while op := stdin.read(1):         # b"" means the host closed stdin
        if op == b"I":
            avail = stdin.read(1)[0]
            granted = avail & 0b10     # expressions only, if still needed
            log("info", "Initialized", granted=granted)
            ok(out, bytes([granted]))
        elif op == b"U":
            # Copy in the newest values your receiving thread stored, e.g. JawOpen:
            # data[SHAPES + 22] = jaw_open
            ok(out, struct.pack(f"<{FLOATS}f", *data))
        elif op == b"T":
            ok(out)                    # release the device here
        else:
            log("error", "Unknown request", op=op.hex())
            sys.exit(1)


if __name__ == "__main__":
    main()
```

Build it on the platform it is for and name it for that platform:

```sh
pyinstaller --onefile --name MyModule mymodule.py
# Windows x64
copy dist\MyModule.exe MyModule.windows.amd64.vfgmod
# Linux x64
cp dist/MyModule MyModule.linux.amd64.vfgmod
# macOS Apple silicon
cp dist/MyModule MyModule.darwin.arm64.vfgmod
```

Or skip the bundling and install a launcher file that runs the script
with the installed Python, e.g. `MyModule.windows.amd64.vfgmod.json`:

```json
{"Command": "python", "Args": ["C:/MyModule/mymodule.py"]}
```

Then install it from the Modules page. Shape indices are the positions in
[`pkg/tracking/expressions.go`](../pkg/tracking/expressions.go), counted
from 0.
