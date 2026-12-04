// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// ES9+ profile download (eSIM installation) over QMI UIM channel.

func startDownload(code, cc string) map[string]any {
	code = strings.TrimSpace(code)
	if code == "" {
		return map[string]any{"error": "アクティベーションコードを入れてください。"}
	}
	if _, err := parseActivationCode(code); err != nil {
		return map[string]any{"error": err.Error()}
	}
	out := startJob("download", code, cc)
	if _, bad := out["error"]; !bad {
		out["note"] = "20〜30 秒かかります。SM-DP+ との通信が終わるまで待ってください。"
	}
	return out
}

func runDownloadWorker(code, cc string) int {
	j := newJob("download")
	j.write()

	ac, err := parseActivationCode(code)
	if err != nil {
		return j.fail("アクティベーションコード", err.Error())
	}
	if cc != "" {
		ac.ConfirmationCode = cc
	}

	q := NewQMIClient()
	q.SetTimeout(60 * time.Second)
	if err := q.Connect(); err != nil {
		return j.fail("接続", err.Error())
	}
	defer q.Close()

	ch := NewQMIUIMChannel(q, uint8(*simSlot))

	j.step("eUICC を開く")
	kind, _, _, aid, probeErrs := inspectCard(q, ch)
	if kind != cardEUICC {
		if hasAPDURestriction(probeErrs) {
			return j.fail("eUICC を開く", "モデム側ファームウェアの APDU セキュリティ制限 (QMI_ERR_ACCESS_DENIED 0x0052) により ISD-R へアクセスできません。")
		}
		msg := "eUICC が見つかりません (通常の SIM またはカード未挿入)。"
		if len(probeErrs) > 0 {
			msg += " (" + probeErrs[0] + ")"
		}
		return j.fail("eUICC を開く", msg)
	}
	client, err := openEUICC(ch, aid)
	if err != nil {
		return j.fail("eUICC を開く", err.Error())
	}
	closed := false
	release := func() {
		if !closed {
			_ = client.Close()
			closed = true
		}
	}
	defer release()

	j.step("IMEI を取得")
	if ac.IMEI = *imei; ac.IMEI == "" {
		dms, _ := dmsGetDeviceInfo(q)
		if dms.IMEI == "" {
			release()
			return j.fail("IMEI", "DMS_GET_IDS から IMEI を取得できませんでした。")
		}
		ac.IMEI = dms.IMEI
	}

	j.step("SM-DP+ と通信")
	opts := &lpa.DownloadOptions{
		OnProgress: func(s lpa.DownloadStage) {
			j.state.Stages = append(j.state.Stages, s.String())
			j.step(stageLabel(s.String()))
		},
		OnConfirm:               func(*sgp22.ProfileInfo) bool { return true },
		OnEnterConfirmationCode: func() string { return cc },
	}
	if _, err := client.DownloadProfile(context.Background(), ac, opts); err != nil {
		release()
		return j.fail("ダウンロード", err.Error())
	}
	release()
	return j.done("完了", "profile を追加しました。有効化は一覧から行ってください。")
}

func stageLabel(s string) string {
	switch s {
	case "Authenticating Client":
		return "eUICC の認証"
	case "Authenticating Server":
		return "SM-DP+ の認証"
	case "Installing":
		return "profile の書き込み"
	}
	return s
}

func parseActivationCode(s string) (*lpa.ActivationCode, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "LPA:"), "1$")
	parts := strings.Split(s, "$")
	if len(parts) < 1 || parts[0] == "" {
		return nil, fmt.Errorf("アクティベーションコード %q に SM-DP+ のアドレスがありません", s)
	}
	ac := &lpa.ActivationCode{SMDP: &url.URL{Scheme: "https", Host: parts[0]}}
	if len(parts) > 1 {
		ac.MatchingID = parts[1]
	}
	if len(parts) > 2 {
		ac.OID = parts[2]
	}
	if len(parts) > 3 && parts[3] != "" {
		ac.ConfirmationCode = parts[3]
	}
	return ac, nil
}
