# Go SDK

| [English](README.md) | **日本語** |

Go SDK は [モジュールプロトコル](../README.ja.md) のモジュール側の実装で、このリポジトリの次のパッケージです。

| パッケージ | 内容 |
|---|---|
| [`pkg/module/adapter`](../../pkg/module/adapter) | `Module` インターフェース、`Metadata`、`Support`、`LoadMetadata`、設定の型 |
| [`pkg/module/plugin`](../../pkg/module/plugin) | `Module` をモジュールプログラムとして動かす `Serve` |
| [`pkg/tracking`](../../pkg/tracking) | `TrackingData` と Unified Expressions のシェイプ番号 |

`plugin.Serve` が、コマンドライン(`--info`、`--vfgmod=true`、`--settings=<json>`)、通信の形式、ホストへのログ、panic からの復帰を受け持ちます。

## インストール

```sh
go get github.com/SayukiDev/VRCFaceTrackingGO@latest
```

## モジュールを書く

1. `adapter.Module` を実装します。

   ```go
   type Module interface {
       ID() string                 // 変えない ID。例: "MyModule"
       Metadata() Metadata
       Supported() Support         // 提供できるもの
       Initialize(ctx context.Context, logger *zap.Logger, avail Support) (Support, error)
       Update(ctx context.Context, data *tracking.TrackingData) error
       Teardown() error
   }
   ```

   - `Initialize` でデバイスを開きます。`avail` はホストがまだ必要としている範囲です。実際に提供する範囲(その部分集合)を返します。
   - `Update` で現在の状態を `data` に書き込みます。`data` の値は呼び出し間で保持されます。`Update` はすぐに返してください。デバイスからの受信は `Initialize` で起動した goroutine で行い、一番新しい値だけを保持して `Update` でそれをコピーします。`Update` の中でデバイスを読むと、デバイスの送信がホストの要求より速いときにデータが溜まって遅れます。
   - `Teardown` でデバイスを解放します。
   - ログは `Initialize` に渡される `logger` で出します。ホストのログに転送されます。標準出力には書かないでください。

2. メタデータはコードと同じフォルダの `metadata.json` に置き、アイコンと一緒に埋め込みます。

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

3. `main` から起動します。

   ```go
   func main() { plugin.Serve(New()) }
   ```

4. `<id>.<GOOS>.<GOARCH>.vfgmod`([末尾の一覧](../README.ja.md#モジュールプログラム))としてビルドし、モジュールページからインストールします。

   ```sh
   # Windows x64
   go build -ldflags="-s -w" -o MyModule.windows.amd64.vfgmod .
   ```

## 設定

設定が必要なモジュールは、`metadata.json` で[設定](../README.ja.md#設定)を宣言します。ホストがモジュールページに表示し、ユーザーが入力した値を保存して、モジュールを読み込むときに渡します。モジュール側に設定ファイルや環境変数は要りません。

```json
"settings": [
  { "key": "host", "type": "string", "default": "127.0.0.1",
    "label": { "en": "Listen address", "ja": "待ち受けアドレス" } },
  { "key": "port", "type": "int", "default": 8888, "min": 1, "max": 65535,
    "label": { "en": "Port", "ja": "ポート" } }
]
```

値を受け取るには `adapter.Configurable` を実装します。

```go
func (m *Module) Configure(values adapter.SettingValues) {
	m.host = values.String("host")
	m.port = values.Int("port")
}
```

- `Configure` は `Initialize` の前に 1 回だけ、宣言したすべての設定の値とともに呼ばれます。`SettingValues` には `Bool`、`Int`、`Float`、`String`(`enum` もこれ)があります。
- 値は宣言(型、`min` / `max`、`options`)に合うことが確認済みで、ユーザーが変更していない設定は `default` になります。それ以外の条件(文字列が IP アドレスであることなど)は `Initialize` で確認し、エラーを返してください。
- 設定を変更しても、実行中のモジュールには届きません。ホストがユーザーにモジュールの再読み込みを促し、再読み込みでプログラムが起動し直されます。
- ホストなしで既定値がほしい場合(テストや `New` の中)は、`m.Configure(adapter.ResolveSettings(metadata.Settings, nil))` を呼びます。

このリポジトリ内のモジュールは `modules/<id>` に置き、`go run ./cmd/build` でビルドします。`platforms` の判定とインストーラーへの追加もこのコマンドが行います。プログラムの隣にファイルが必要なモジュールは、`metadata.json` に `"format": "vfgmodf"` を書き、ファイルを `modules/<id>/bundle/all`(全プラットフォーム)か `modules/<id>/bundle/<GOOS>_<GOARCH>`(そのプラットフォームだけ。例: `bundle/windows_amd64`)に置きます。このコマンドは、プログラム(`index.vfgmod`)、それらのファイル、モジュールの `LICENSE` をまとめたモジュールアーカイブを作ります。

## ドライバーを書く

ドライバーは複数のモジュールを1つのプログラムにまとめたものです([ドライバープログラム](../README.ja.md#ドライバープログラム))。各モジュールを上と同じように実装し、まとめて起動します。

```go
func main() {
	plugin.ServeDriver(plugin.Driver{Identity: plugin.Identity{
		ID:       "MyDriver",
		Metadata: adapter.MustLoadMetadata(files, "metadata.json"),
	}}, face.New(), eye.New())
}
```

ホストは読み込むモジュールごとに `--source=<id>` を付けて起動します。`ServeDriver` はその 1 つのモジュールを提供します。

モジュールを追加できるドライバーは `InstallAble` を設定し、`plugin.ServeDriverOps` で起動します。あとから取り除けるモジュールは `adapter.Removable` を実装します。[モジュールの追加と削除](../README.ja.md#モジュールの追加と削除)を参照してください。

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

ドライバーの `metadata.json` で宣言した設定は、内包するすべてのモジュールで共有され、ドライバーのカードに表示されます。モジュールは `adapter.DriverConfigurable` を実装して受け取ります。`ConfigureDriver` は `Configure` より先に呼ばれます。モジュールが自分の `Metadata` で独自の設定を宣言することもできます。

```go
func (m *Module) ConfigureDriver(values adapter.SettingValues) {
	m.speed = values.Float("speed")
}
```

## 例

[`example`](example) は、ハードウェアなしで動くデモモジュールです。顎・笑顔・視線・瞬きを自動で動かし、瞬きと視線の設定を持ちます。

```sh
go build -o Demo.windows.amd64.vfgmod ./SDK/Golang/example
```

[`example-driver`](example-driver) は、同じようなモジュールを 3 つ(アイのみ・フェイスのみ・両方)内包するデモドライバーで、アニメーションの速さをドライバーの設定として持ちます。`InstallAble` でもあり、カードの + ボタンで [`sample-module.json`](example-driver/sample-module.json) のようなファイルからモジュールを追加でき、追加したモジュールは個別にアンインストールできます。

```sh
go build -o DemoDriver.windows.amd64.vfgmod ./SDK/Golang/example-driver
```
