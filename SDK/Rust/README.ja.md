# Rust SDK

| [English](README.md) | **日本語** |

`vrcftgo-sdk` は、[モジュールプロトコル](../README.ja.md) のモジュール側を Rust で実装したクレートです(tokio ベース)。[`serve`](src/serve.rs) が、コマンドライン(`--info`、`--vfgmod=true`、`--settings=<json>`)、通信の形式、非同期ランタイム、ホストがいなくなったときの終了処理を受け持ちます。

## インストール

```toml
[dependencies]
vrcftgo-sdk = { git = "https://github.com/SayukiDev/VRCFaceTrackingGO" }
tokio = { version = "1", features = ["time"] }   # 自分でも tokio を使う場合のみ
serde_json = "1"                                 # ログの項目用
```

## モジュールを書く

```rust
use vrcftgo_sdk::{Logger, Metadata, Module, Result, Support, TrackingData, UnifiedExpression};

struct MyModule;

impl Module for MyModule {
    // 変えない ID。設定のキーとインストール時のファイル名に使われます。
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

    // デバイスを開く。avail はホストがまだ必要としている範囲。
    async fn initialize(&mut self, logger: &Logger, avail: Support) -> Result<Support> {
        logger.info("Started", serde_json::Value::Null);
        Ok(avail)
    }

    // 現在の状態を書き込む。data の値は呼び出し間で保持される。
    async fn update(&mut self, data: &mut TrackingData) -> Result<()> {
        data.set_shape(UnifiedExpression::JawOpen, 0.5);
        Ok(())
    }

    // デバイスを解放する。
    async fn teardown(&mut self) -> Result<()> { Ok(()) }
}

fn main() {
    vrcftgo_sdk::serve(MyModule);
}
```

- `initialize` は、`avail` のうち実際に提供する範囲を返します。範囲外のものは `serve` が取り除きます。
- `update` は最新の状態ですぐに返してください。デバイスからの受信は `initialize` で起動したタスクで行い、一番新しい値だけを保持して `update` でそれをコピーします。`update` の中でデバイスを読むと、デバイスの送信がホストの要求より速いときにデータが溜まって遅れます。エラーを返すとそのフレームを飛ばすだけです。
- ログは `initialize` に渡される `Logger` で出します。標準エラー出力に JSON で書かれ、ホストのログに転送されます。**標準出力には絶対に書かないでください**(プロトコル専用です)。
- panic するとプロセスが終了し、ホストがモジュールを再起動します。

ビルドして `<id>.<os>.<arch>.vfgmod`([末尾の一覧](../README.ja.md#モジュールプログラム))をモジュールページからインストールします。

```sh
cargo build --release
# target/release/<バイナリ>(.exe) を MyModule.windows.amd64.vfgmod としてコピー(Windows x64)
```

## 設定

設定が必要なモジュールは、`Metadata::settings` で[設定](../README.ja.md#設定)を宣言します。ホストがモジュールページに表示し、ユーザーが入力した値を保存して、モジュールを読み込むときに渡します。モジュール側に設定ファイルや環境変数は要りません。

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

- 設定は `Setting::bool`、`int`、`float`、`string`、`choice` で作ります。2 番目の引数が既定値です。`range`、`option`、`label`、`description` で内容を足します。
- `configure` は `initialize` の前に 1 回だけ、宣言したすべての設定の値とともに呼ばれます。`SettingValues` には `bool`、`int`、`float`、`str`(選択肢もこれ)があります。
- 値は宣言に合うことが確認済みで、ユーザーが変更していない設定は既定値になります。それ以外の条件(文字列が IP アドレスであることなど)は `initialize` で確認し、エラーを返してください。
- 設定を変更しても、実行中のモジュールには届きません。ホストがユーザーにモジュールの再読み込みを促し、再読み込みでプログラムが起動し直されます。

## ドライバーを書く

ドライバーは複数のモジュールを1つのプログラムにまとめたものです([ドライバープログラム](../README.ja.md#ドライバープログラム))。各モジュールを `BoxModule` で包み、まとめて起動します。

```rust
use vrcftgo_sdk::{BoxModule, Driver, Metadata};

fn main() {
    vrcftgo_sdk::serve_driver(
        Driver::new("MyDriver", Metadata { name: "My Driver".into(), ..Default::default() }),
        vec![BoxModule::new(FaceModule), BoxModule::new(EyeModule)],
    );
}
```

ホストは読み込むモジュールごとに `--source=<id>` を付けて起動します。`serve_driver` はその 1 つのモジュールを提供します。

モジュールを追加できるドライバーは `installable` にして `serve_driver_with` で起動します。あとから取り除けるモジュールは `Module::removable` で `true` を返します。[モジュールの追加と削除](../README.ja.md#モジュールの追加と削除)を参照してください。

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

`Driver` の `metadata` で宣言した設定は、内包するすべてのモジュールで共有され、ドライバーのカードに表示されます。モジュールは `Module::configure_driver` で受け取ります。これは `configure` より先に呼ばれます。モジュールが独自の設定を宣言することもできます。

## 例

[`examples/demo.rs`](examples/demo.rs) は、ハードウェアなしで動くデモモジュールです。顎・笑顔・視線・瞬きを自動で動かし、瞬きと視線の設定を持ちます。

```sh
cargo build --release --example demo
# target/release/examples/demo(.exe) を DemoRust.windows.amd64.vfgmod としてコピー(Windows x64)
```

## ライセンス

VRCFaceTrackingGO のほかの部分と同じく AGPL-3.0 です。このクレートを使わず、プロトコルを実装しただけのモジュールは AGPL-3.0 にする必要はありません。
