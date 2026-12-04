# luci-app-sbair5-modem

OPPO CKB01（SoftBank Air Terminal 5 / IPQ8072A + Foxconn SDX55）向けの LuCI アプリ。
QMI/QRTR 経由でモデムを監視し、SIM / APN / SMS / eSIM (LPA) を扱います。

## 現状（2026-12-04）

- 動作: モデム監視（信号・登録・温度）、SIM/APN 管理、SMS、eSIM UI（APDU 制限あり）
- 未達: SIM ロック解除（モデム側は PERSO / CODE_REQUIRED のまま）
- モデムアクセス用ツール源码を `tools/` に同梱（EFS diag / QMI UIM / SIM read / QRTR / KMOD）

## ビルド

```sh
./build.sh
```

`out/sbair5-modem`（ARM64 / CGO off / static）が生成されます。

## インストール（OpenWrt）

```sh
./install.sh
```

`/usr/sbin/sbair5-modem`、`/usr/libexec/rpcd/sbair5`、LuCI メニュー/ACL を配置します。

## OpenWrt パッケージへの組み込み

```sh
./sync-openwrt-pkg.sh ../sbair5-openwrt/package/luci-app-sbair5-modem/files
```

OpenWrt ビルドリポジトリ: https://github.com/yuchi0531/sbair5-openwrt

## tools/

- `uimdep/` — QMI UIM vendor メッセージ（SIM lock config 0x5B, depersonalization 0x29 等）
- `efsdiag/` — DIAG EFS2 クライアント（ls/cat/put、NV read/write）
- `sim-read/` — QMI UIM APDU 経由の SIM ファイル読み出し
- `diag-bridge/` — TCP↔DIAG ブリッジ
- `qrtr-enum/` — QRTR サービス列挙
- `portscan/`, `tcpprobe/` — TCP 診断
- `kmod/` — X55 Linux 4.14.206-perf 向け out-of-tree ARM32 モジュール（subsys refcount / stop / ptable / DDR probe）

解析ドキュメントはこのリポジトリには含めていません。

## ライセンス / 帰属

MIT。第三者実装の帰属は [`NOTICE.md`](NOTICE.md) を参照（soralis0912 の設計/実装、euicc-go 等）。
