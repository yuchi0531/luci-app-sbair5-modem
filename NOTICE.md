# 第三者のソフトウェアおよび参考実装について

本ソフトウェア `luci-app-sbair5-modem` のライセンスは [LICENSE](LICENSE) (MIT) です。

## soralis0912/luci-app-sbair-modem — MIT

本パッケージは SoftBank Air 6 (RG620T-SBK) 向けの `soralis0912/luci-app-sbair-modem` (MIT License, Copyright (c) 2026 soralis0912) の設計・LuCI UI・SMS PDU デコーダ・eSIM LPA 連携構造を参考・継承し、OPPO CKB01 (SoftBank Air ターミナル 5 / IPQ8072A + SDX55 / OpenWrt 6.18 + QRTR/QMI) 向けに実装したものです。

## github.com/damonto/euicc-go v1.1.2 — MIT

SGP.22 (RSP) の実装としてこのライブラリを使用します。

- ライセンス全文: [`licenses/euicc-go.LICENSE`](licenses/euicc-go.LICENSE)
- Copyright (c) 2025 Damon To

> **`sbair5-modem` は `CGO_ENABLED=0` の静的リンクでビルドします。**
> 生成されるバイナリを配布する際は上記のライセンス表示および [`licenses/euicc-go.LICENSE`](licenses/euicc-go.LICENSE) を同梱してください。
