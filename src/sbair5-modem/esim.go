// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// ES10 local eUICC operations via QMI UIM logical channels (QMIUIMChannel).

var knownISDR = []string{
	"A0000005591010FFFFFFFF8900000100", // standard GSMA ISD-R (eIOTClub / 9eSIM / 5ber / eSTK)
	"A0000005591010FFFFFFFF8900000177", // eIOTClub / 5ber alternate
	"A06573746B6D65FFFF4953442D522030", // eSTK.me SE0
	"A06573746B6D65FFFF4953442D522031", // eSTK.me SE1
	"A0000005591010000000008900000300", // 9eSIM / GSMA variant
	"A0000005591010000000008900000200", // GSMA variant
	"A0000005591010FFFFFFFF8900000200", // 5ber / GSMA variant
	"A0000005591010000000008900000100", // GSMA ISD-R (zeroed issuer ID)
}

const (
	cardNone  = "none"
	cardSIM   = "sim"
	cardEUICC = "euicc"
)

type profileJSON struct {
	ICCID    string `json:"iccid"`
	ISDPAid  string `json:"isdp_aid"`
	State    string `json:"state"`
	Class    string `json:"class"`
	Nickname string `json:"nickname"`
	Provider string `json:"provider"`
	Name     string `json:"name"`
}

func toProfileJSON(p *sgp22.ProfileInfo) profileJSON {
	state := "disabled"
	if p.ProfileState == sgp22.ProfileEnabled {
		state = "enabled"
	}
	class := map[sgp22.ProfileClass]string{
		sgp22.ProfileClassTest:         "test",
		sgp22.ProfileClassProvisioning: "provisioning",
		sgp22.ProfileClassOperational:  "operational",
	}[p.ProfileClass]
	return profileJSON{
		ICCID:    p.ICCID.String(),
		ISDPAid:  strings.ToUpper(hex.EncodeToString(p.ISDPAID)),
		State:    state,
		Class:    class,
		Nickname: p.ProfileNickname,
		Provider: p.ServiceProviderName,
		Name:     p.ProfileName,
	}
}

func probeISDR(ch *QMIUIMChannel) (string, bool, []string) {
	try := func() (string, bool, []string) {
		var errs []string
		for _, aid := range knownISDR {
			raw, err := hex.DecodeString(aid)
			if err != nil {
				continue
			}
			n, err := ch.OpenLogicalChannel(raw)
			if err == nil {
				_ = ch.CloseLogicalChannel(n)
				return aid, true, nil
			}
			errs = append(errs, fmt.Sprintf("%s: %v", aid, err))
		}
		return "", false, errs
	}
	if aid, ok, _ := try(); ok {
		return aid, true, nil
	}
	ch.CloseAllChannels()
	return try()
}

func hasAPDURestriction(errs []string) bool {
	for _, e := range errs {
		if strings.Contains(e, "code=0x0052") {
			return true
		}
	}
	return false
}

func inspectCard(q qmiCaller, ch *QMIUIMChannel) (kind, simState, iccid, aid string, probeErrs []string) {
	st, err := uimGetCardStatus(q)
	if err != nil {
		return cardNone, "", "", "", []string{fmt.Sprintf("UIM_GET_CARD_STATUS: %v", err)}
	}
	cardState, cardICCID, appState, _ := simStatusSummary(st)
	iccid = cardICCID
	simState = cardState
	if appState != "" {
		simState = appState
	}
	if cardState != "PRESENT" {
		return cardNone, simState, iccid, "", nil
	}
	if a, ok, errs := probeISDR(ch); ok {
		return cardEUICC, simState, iccid, a, nil
	} else {
		return cardSIM, simState, iccid, "", errs
	}
}

func openEUICC(ch *QMIUIMChannel, aid string) (*lpa.Client, error) {
	if *aidHex != "" {
		aid = strings.TrimSpace(*aidHex)
	}
	opts := &lpa.Options{Channel: ch, MSS: *mss}
	if aid != "" {
		raw, err := hex.DecodeString(aid)
		if err != nil {
			return nil, fmt.Errorf("bad AID %q: %v", aid, err)
		}
		opts.AID = raw
	}
	return lpa.New(opts)
}

func esimStatus(q qmiCaller) map[string]any {
	ch := NewQMIUIMChannel(q, uint8(*simSlot))
	kind, simState, iccid, aid, probeErrs := inspectCard(q, ch)
	out := map[string]any{
		"card":       kind,
		"sim_status": simState,
		"slot":       *simSlot,
	}
	if iccid != "" {
		out["iccid"] = iccid
	}
	if aid != "" {
		out["isdr_aid"] = aid
	}

	if kind != cardEUICC {
		out["available"] = false
		if len(probeErrs) > 0 {
			out["probe_errors"] = probeErrs
		}
		switch {
		case kind == cardNone:
			out["reason"] = "SIM カードが検出されません。"
		case hasAPDURestriction(probeErrs):
			out["card"] = "unknown"
			out["apdu_restricted"] = true
			out["reason"] = "モデム側ファームウェアの APDU セキュリティ制限 (QMI_ERR_ACCESS_DENIED 0x0052) により ISD-R へアクセスできません。カード自体は eUICC（eIOTClub 等）の可能性がありますが、純正 SDX55 MPSS 構成では QMI 経由のプロファイル操作がブロックされています。"
		default:
			out["reason"] = "物理スロットのカードは eUICC ではありません (通常の SIM)。既知の ISD-R AID は開けませんでした。"
		}
		return out
	}

	client, err := openEUICC(ch, aid)
	if err != nil {
		out["available"] = false
		out["reason"] = fmt.Sprintf("eUICC を開けません: %v", err)
		return out
	}
	defer client.Close()

	out["available"] = true
	eid, err := client.EID()
	if err != nil {
		out["available"] = false
		out["reason"] = fmt.Sprintf("EID を読めません: %v", err)
		return out
	}
	out["eid"] = strings.ToUpper(hex.EncodeToString(eid))

	if v, err := client.EUICCInfo2(); err == nil && v != nil {
		if svn := v.First(bertlv.Universal.Primitive(2)); svn != nil && len(svn.Value) == 3 {
			out["svn"] = fmt.Sprintf("%d.%d.%d", svn.Value[0], svn.Value[1], svn.Value[2])
		}
	}

	if profiles, err := client.ListProfile(nil, nil); err != nil {
		out["profiles_error"] = fmt.Sprintf("profile を読めません: %v", err)
	} else {
		list := make([]profileJSON, 0, len(profiles))
		for _, p := range profiles {
			list = append(list, toProfileJSON(p))
		}
		out["profiles"] = list
	}
	return out
}

func esimOp(q qmiCaller, method, iccid string, extra ...string) map[string]any {
	ch := NewQMIUIMChannel(q, uint8(*simSlot))
	kind, _, _, aid, probeErrs := inspectCard(q, ch)
	if kind != cardEUICC {
		if kind == cardNone {
			return map[string]any{"error": "SIM カードが検出されません。"}
		}
		if hasAPDURestriction(probeErrs) {
			return map[string]any{
				"error":           "モデム側ファームウェアの APDU セキュリティ制限 (QMI_ERR_ACCESS_DENIED 0x0052) により ISD-R へアクセスできません。",
				"apdu_restricted": true,
				"probe_errors":    probeErrs,
			}
		}
		out := map[string]any{"error": "このカードは eUICC ではありません (通常の SIM)。"}
		if len(probeErrs) > 0 {
			out["probe_errors"] = probeErrs
		}
		return out
	}

	client, err := openEUICC(ch, aid)
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("eUICC を開けません: %v", err)}
	}
	defer client.Close()

	if method == "esim_list" {
		profiles, err := client.ListProfile(nil, nil)
		if err != nil {
			return map[string]any{"error": fmt.Sprintf("profile を読めません: %v", err)}
		}
		list := make([]profileJSON, 0, len(profiles))
		for _, p := range profiles {
			list = append(list, toProfileJSON(p))
		}
		return map[string]any{"profiles": list}
	}

	if strings.TrimSpace(iccid) == "" {
		return map[string]any{"error": "ICCID が指定されていません。"}
	}
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("ICCID %q が不正です: %v", iccid, err)}
	}
	switch method {
	case "esim_enable":
		err = client.EnableProfile(id, true)
	case "esim_disable":
		err = client.DisableProfile(id, true)
	case "esim_delete":
		err = client.DeleteProfile(id)
	case "esim_nickname":
		nick := ""
		if len(extra) > 0 {
			nick = extra[0]
		}
		err = client.SetNickname(id, nick)
	default:
		return map[string]any{"error": fmt.Sprintf("unknown operation %q", method)}
	}
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("%s に失敗しました: %v", method, err)}
	}
	refresh := method == "esim_enable" || method == "esim_disable"
	return map[string]any{
		"result":          "ok",
		"operation":       method,
		"iccid":           iccid,
		"refresh_pending": refresh,
	}
}
