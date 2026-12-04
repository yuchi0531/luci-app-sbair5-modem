// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// QMI UIM service (0x0b): card status decoding and legitimate depersonalization.
//
// Only UIM_GET_CARD_STATUS (0x002f) and official unlock code entry via
// UIM_DEPERSONALIZATION (0x0029) are implemented. No bypasses, EFS edits, or
// IMEI modifications are implemented.

const (
	qmiUIMDepersonalization uint16 = 0x0029
	qmiUIMGetCardStatus     uint16 = 0x002f
)

var uimCardStateNames = map[uint8]string{
	0: "ABSENT",
	1: "PRESENT",
	2: "ERROR",
}

var uimAppTypeNames = map[uint8]string{
	0: "UNKNOWN",
	1: "SIM",
	2: "USIM",
	3: "RUIM",
	4: "CSIM",
	5: "ISIM",
}

var uimAppStateNames = map[uint8]string{
	0: "UNKNOWN",
	1: "DETECTED",
	2: "PIN_REQUIRED",
	3: "PUK_REQUIRED",
	4: "PERSO",
	5: "PIN1_BLOCKED",
	6: "ILLEGAL",
	7: "READY",
}

var uimPersoStateNames = map[uint8]string{
	0: "UNKNOWN",
	1: "IN_PROGRESS",
	2: "READY",
	3: "CODE_REQUIRED",
	4: "PUK_REQUIRED",
	5: "PERMANENTLY_BLOCKED",
}

var uimPersoFeatureNames = map[uint8]string{
	0:    "GW_NETWORK",
	1:    "GW_NETWORK_SUBSET",
	2:    "GW_SERVICE_PROVIDER",
	3:    "GW_CORPORATE",
	4:    "GW_UIM",
	5:    "1X_NETWORK_TYPE_1",
	6:    "1X_NETWORK_TYPE_2",
	7:    "1X_HRPD",
	8:    "1X_SERVICE_PROVIDER",
	9:    "1X_CORPORATE",
	10:   "1X_RUIM",
	11:   "UNKNOWN",
	0xff: "UNKNOWN",
}

var uimPinStateNames = map[uint8]string{
	0: "NOT_INITIALIZED",
	1: "ENABLED_NOT_VERIFIED",
	2: "ENABLED_VERIFIED",
	3: "DISABLED",
	4: "BLOCKED",
	5: "PERMANENTLY_BLOCKED",
}

// UIMApp represents one application inside a UIM card slot.
type UIMApp struct {
	AppType             uint8  `json:"app_type"`
	AppTypeName         string `json:"app_type_name"`
	AppState            uint8  `json:"app_state"`
	AppStateName        string `json:"app_state_name"`
	PersoState          uint8  `json:"perso_state"`
	PersoStateName      string `json:"perso_state_name"`
	PersoFeature        uint8  `json:"perso_feature"`
	PersoFeatureName    string `json:"perso_feature_name"`
	PersoRetries        uint8  `json:"perso_retries"`
	PersoUnblockRetries uint8  `json:"perso_unblock_retries"`
	AID                 string `json:"aid,omitempty"`
	PIN1State           uint8  `json:"pin1_state"`
	PIN1StateName       string `json:"pin1_state_name,omitempty"`
	PIN1Retries         uint8  `json:"pin1_retries"`
	PUK1Retries         uint8  `json:"puk1_retries"`
}

// UIMCard represents one physical/logical card entry in UIM_GET_CARD_STATUS.
type UIMCard struct {
	CardState     uint8    `json:"card_state"`
	CardStateName string   `json:"card_state_name"`
	ICCID         string   `json:"iccid,omitempty"`
	UPINState     uint8    `json:"upin_state"`
	ErrorCode     uint8    `json:"error_code"`
	Apps          []UIMApp `json:"apps"`
}

// UIMCardStatus is the decoded result of UIM_GET_CARD_STATUS (0x002f).
type UIMCardStatus struct {
	IndexGWPrimary   uint16    `json:"index_gw_primary"`
	Index1XPrimary   uint16    `json:"index_1x_primary"`
	IndexGWSecondary uint16    `json:"index_gw_secondary"`
	Index1XSecondary uint16    `json:"index_1x_secondary"`
	Cards            []UIMCard `json:"cards"`
}

func mapName(m map[uint8]string, v uint8) string {
	if s, ok := m[v]; ok {
		return s
	}
	return fmt.Sprintf("UNKNOWN(%d)", v)
}

// decodeBCDICCID decodes swapped-nibble BCD ICCID bytes (e.g. 0x98 -> "89", 0xf8 -> "8F").
func decodeBCDICCID(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b) * 2)
	hexDigit := func(n uint8) byte {
		if n < 10 {
			return '0' + n
		}
		return 'A' + (n - 10)
	}
	for _, oct := range b {
		sb.WriteByte(hexDigit(oct & 0x0f))
		sb.WriteByte(hexDigit((oct >> 4) & 0x0f))
	}
	return sb.String()
}

// parseUIMICCIDs decodes TLV 0x17 (card ICCID info) from UIM_GET_CARD_STATUS.
func parseUIMICCIDs(v []byte) []string {
	if len(v) < 1 {
		return nil
	}
	numCards := int(v[0])
	off := 1
	iccids := make([]string, 0, numCards)
	for i := 0; i < numCards && off < len(v); i++ {
		n := int(v[off])
		off++
		if off+n > len(v) {
			break
		}
		iccids = append(iccids, decodeBCDICCID(v[off:off+n]))
		off += n
	}
	return iccids
}

// parseUIMCardStatus decodes TLV 0x10 and TLV 0x17 from UIM_GET_CARD_STATUS (0x002f).
func parseUIMCardStatus(tlvs []TLV) (*UIMCardStatus, error) {
	v, ok := FindTLV(tlvs, 0x10)
	if !ok || len(v) < 9 {
		return nil, errors.New("UIM_GET_CARD_STATUS: missing or short TLV 0x10")
	}

	st := &UIMCardStatus{
		IndexGWPrimary:   binary.LittleEndian.Uint16(v[0:2]),
		Index1XPrimary:   binary.LittleEndian.Uint16(v[2:4]),
		IndexGWSecondary: binary.LittleEndian.Uint16(v[4:6]),
		Index1XSecondary: binary.LittleEndian.Uint16(v[6:8]),
	}

	numCards := int(v[8])
	off := 9
	for c := 0; c < numCards && off+6 <= len(v); c++ {
		card := UIMCard{
			CardState:     v[off],
			CardStateName: mapName(uimCardStateNames, v[off]),
			UPINState:     v[off+1],
			ErrorCode:     v[off+4],
		}
		numApps := int(v[off+5])
		off += 6

		for a := 0; a < numApps && off+6 <= len(v); a++ {
			app := UIMApp{
				AppType:             v[off],
				AppTypeName:         mapName(uimAppTypeNames, v[off]),
				AppState:            v[off+1],
				AppStateName:        mapName(uimAppStateNames, v[off+1]),
				PersoState:          v[off+2],
				PersoStateName:      mapName(uimPersoStateNames, v[off+2]),
				PersoFeature:        v[off+3],
				PersoFeatureName:    mapName(uimPersoFeatureNames, v[off+3]),
				PersoRetries:        v[off+4],
				PersoUnblockRetries: v[off+5],
			}
			off += 6

			// Read variable-length AID + PIN states if present in buffer.
			if off < len(v) {
				aidLen := int(v[off])
				off++
				if off+aidLen <= len(v) {
					app.AID = strings.ToUpper(hex.EncodeToString(v[off : off+aidLen]))
					off += aidLen
					if off+7 <= len(v) {
						app.PIN1State = v[off+1]
						app.PIN1StateName = mapName(uimPinStateNames, app.PIN1State)
						app.PIN1Retries = v[off+2]
						app.PUK1Retries = v[off+3]
						off += 7
					} else {
						off = len(v)
					}
				} else {
					off = len(v)
				}
			}
			card.Apps = append(card.Apps, app)
		}
		st.Cards = append(st.Cards, card)
	}

	if iccidRaw, ok := FindTLV(tlvs, 0x17); ok {
		iccids := parseUIMICCIDs(iccidRaw)
		for i := range st.Cards {
			if i < len(iccids) {
				st.Cards[i].ICCID = iccids[i]
			}
		}
	}

	return st, nil
}

// primaryApp returns the primary card and its primary GW/USIM application if available.
func (st *UIMCardStatus) primaryApp() (*UIMCard, *UIMApp) {
	if st == nil || len(st.Cards) == 0 {
		return nil, nil
	}
	cardIdx := 0
	appIdx := -1
	if st.IndexGWPrimary != 0xffff {
		cardIdx = int(st.IndexGWPrimary >> 8)
		appIdx = int(st.IndexGWPrimary & 0xff)
	}
	if cardIdx >= len(st.Cards) {
		cardIdx = 0
	}
	card := &st.Cards[cardIdx]
	if appIdx >= 0 && appIdx < len(card.Apps) {
		return card, &card.Apps[appIdx]
	}
	for i := range card.Apps {
		if card.Apps[i].AppType == 2 || card.Apps[i].AppType == 1 {
			return card, &card.Apps[i]
		}
	}
	if len(card.Apps) > 0 {
		return card, &card.Apps[0]
	}
	return card, nil
}

func simStatusSummary(st *UIMCardStatus) (cardState, iccid, appState string, persoLocked bool) {
	if st == nil || len(st.Cards) == 0 {
		return "ABSENT", "", "", false
	}
	card, app := st.primaryApp()
	if card == nil {
		return "ABSENT", "", "", false
	}
	cardState = card.CardStateName
	iccid = card.ICCID
	if app != nil {
		appState = app.AppStateName
		if app.AppState == 4 && (app.PersoState == 3 || app.PersoState == 4 || app.PersoState == 5) {
			persoLocked = true
		}
	}
	return cardState, iccid, appState, persoLocked
}

func uimGetCardStatus(q qmiCaller) (*UIMCardStatus, error) {
	tlvs, err := q.Call(QMIServiceUIM, qmiUIMGetCardStatus, nil)
	if err != nil {
		return nil, err
	}
	return parseUIMCardStatus(tlvs)
}

func simlockGet(q *QMIClient) map[string]any {
	st, err := uimGetCardStatus(q)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	card, app := st.primaryApp()
	out := map[string]any{
		"locked": false,
		"cards":  st.Cards,
	}
	if card != nil {
		out["card_state"] = card.CardStateName
		out["iccid"] = card.ICCID
	}
	if app != nil {
		locked := app.AppState == 4 && (app.PersoState == 3 || app.PersoState == 4 || app.PersoState == 5)
		out["locked"] = locked
		out["app_type"] = app.AppTypeName
		out["app_state"] = app.AppStateName
		out["app_state_code"] = app.AppState
		out["perso_state"] = app.PersoStateName
		out["perso_state_code"] = app.PersoState
		out["perso_feature"] = app.PersoFeatureName
		out["perso_feature_code"] = app.PersoFeature
		out["perso_retries"] = app.PersoRetries
		out["perso_unblock_retries"] = app.PersoUnblockRetries
	}
	return out
}

func buildDepersonalizationTLVs(feature, op uint8, controlKey string, slot uint8) []TLV {
	if slot == 0 {
		slot = 1
	}
	info := make([]byte, 3+len(controlKey))
	info[0] = feature
	info[1] = op
	info[2] = byte(len(controlKey))
	copy(info[3:], controlKey)
	return []TLV{
		{Type: 0x01, Value: info},
		{Type: 0x10, Value: []byte{slot}},
	}
}

// uimDepersonalize sends an official unlock code via UIM_DEPERSONALIZATION (0x0029).
func uimDepersonalize(q *QMIClient, feature uint8, controlKey string, slot uint8) map[string]any {
	controlKey = strings.TrimSpace(controlKey)
	if controlKey == "" {
		return map[string]any{"error": "解除コードを入力してください。"}
	}
	// Operation 0 = deactivate personalization.
	tlvs, err := q.Call(QMIServiceUIM, qmiUIMDepersonalization, buildDepersonalizationTLVs(feature, 0, controlKey, slot))
	if err != nil {
		out := map[string]any{"error": fmt.Sprintf("SIM ロック解除に失敗しました: %v", err)}
		if rem, ok := FindTLV(tlvs, 0x10); ok && len(rem) >= 2 {
			out["verify_left"] = rem[0]
			out["unblock_left"] = rem[1]
			out["error"] = fmt.Sprintf("SIM ロック解除に失敗しました (残り試行: %d 回, Unblock 残り: %d 回): %v", rem[0], rem[1], err)
		}
		return out
	}
	return map[string]any{
		"result":  "ok",
		"feature": mapName(uimPersoFeatureNames, feature),
		"note":    "正規解除コードを送信しました。SIM の状態を再確認してください。",
	}
}
