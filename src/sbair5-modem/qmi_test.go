// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func TestUIMGetCardStatusSoftBankICCID(t *testing.T) {
	// Real SoftBank SIM UIM_GET_CARD_STATUS (0x002f) TLV 0x17
	tlv17 := mustHex(t, "010a981802502226101101f8")
	tlv10 := mustHex(t, "0000ffffffffffff0101000000000102070200ff00")

	st, err := parseUIMCardStatus([]TLV{
		{Type: 0x10, Value: tlv10},
		{Type: 0x17, Value: tlv17},
	})
	if err != nil {
		t.Fatalf("parseUIMCardStatus failed: %v", err)
	}
	if len(st.Cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(st.Cards))
	}
	wantICCID := "8981200522620111108F"
	if st.Cards[0].ICCID != wantICCID {
		t.Fatalf("SoftBank ICCID = %q, want %q", st.Cards[0].ICCID, wantICCID)
	}
	if st.Cards[0].CardStateName != "PRESENT" {
		t.Fatalf("CardStateName = %q, want PRESENT", st.Cards[0].CardStateName)
	}
	if len(st.Cards[0].Apps) != 1 || st.Cards[0].Apps[0].AppState != 7 {
		t.Fatalf("unexpected apps: %+v", st.Cards[0].Apps)
	}
}

func TestUIMGetCardStatusRakutenSIMPerso(t *testing.T) {
	// Real Rakuten SIM UIM_GET_CARD_STATUS (0x002f) TLV 0x17 & TLV 0x10
	tlv17 := mustHex(t, "010a981890200190496666f5")
	tlv10 := mustHex(t, "0000ffffffffffff0101000000000202040302ff00")

	st, err := parseUIMCardStatus([]TLV{
		{Type: 0x10, Value: tlv10},
		{Type: 0x17, Value: tlv17},
	})
	if err != nil {
		t.Fatalf("parseUIMCardStatus failed: %v", err)
	}
	if len(st.Cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(st.Cards))
	}
	wantICCID := "8981XXXXXXXXXXXXXXX"
	if st.Cards[0].ICCID != wantICCID {
		t.Fatalf("Rakuten ICCID = %q, want %q", st.Cards[0].ICCID, wantICCID)
	}
	if len(st.Cards[0].Apps) < 1 {
		t.Fatalf("expected >= 1 app, got 0")
	}
	app := st.Cards[0].Apps[0]
	if app.AppType != 2 || app.AppTypeName != "USIM" {
		t.Fatalf("AppType = %d (%s), want 2 (USIM)", app.AppType, app.AppTypeName)
	}
	if app.AppState != 4 || app.AppStateName != "PERSO" {
		t.Fatalf("AppState = %d (%s), want 4 (PERSO)", app.AppState, app.AppStateName)
	}
	if app.PersoState != 3 || app.PersoStateName != "CODE_REQUIRED" {
		t.Fatalf("PersoState = %d (%s), want 3 (CODE_REQUIRED)", app.PersoState, app.PersoStateName)
	}
	if app.PersoFeature != 2 {
		t.Fatalf("PersoFeature = %d, want 2", app.PersoFeature)
	}

	_, _, _, locked := simStatusSummary(st)
	if !locked {
		t.Fatalf("expected persoLocked=true")
	}
}

func TestNASGetServingSystemPLMN(t *testing.T) {
	// Real NAS_GET_SERVING_SYSTEM (0x0024) TLV 0x12: b8 01 14 00 00 -> MCC=440, MNC=20
	tlv12 := mustHex(t, "b801140000")
	tlv01 := mustHex(t, "010101010108") // registered, CS+PS attached, LTE

	ss := parseNASServingSystem([]TLV{
		{Type: 0x01, Value: tlv01},
		{Type: 0x12, Value: tlv12},
	})
	if !ss.HasPLMN {
		t.Fatalf("expected HasPLMN=true")
	}
	if ss.MCC != 440 || ss.MNC != 20 {
		t.Fatalf("PLMN = (%d, %d), want (440, 20)", ss.MCC, ss.MNC)
	}
	if !ss.Registered || ss.AccessTech != "LTE" {
		t.Fatalf("unexpected serving system: %+v", ss)
	}
	if got := formatPLMN(ss.MCC, ss.MNC, ss.MNC3Digit); got != "440-20" {
		t.Fatalf("formatPLMN = %q, want 440-20", got)
	}
}

func TestQMIRequestResponseRoundTrip(t *testing.T) {
	req := BuildQMIRequest(0x0042, 0x002f, []TLV{
		{Type: 0x01, Value: []byte{0x01}},
	})
	if len(req) != 7+4 {
		t.Fatalf("unexpected request length %d", len(req))
	}
	if req[0] != qmiFlagRequest {
		t.Fatalf("flags = 0x%02x, want 0x00", req[0])
	}

	// Build response with TLV 0x02 (success) + TLV 0x01 ("QUALCOMM")
	body := BuildTLVs([]TLV{
		{Type: 0x02, Value: []byte{0x00, 0x00, 0x00, 0x00}},
		{Type: 0x01, Value: []byte("QUALCOMM\x00")},
	})
	pkt := make([]byte, 7+len(body))
	pkt[0] = qmiFlagResponse
	binary.LittleEndian.PutUint16(pkt[1:3], 0x0042)
	binary.LittleEndian.PutUint16(pkt[3:5], 0x0021)
	binary.LittleEndian.PutUint16(pkt[5:7], uint16(len(body)))
	copy(pkt[7:], body)

	flags, txn, msgID, tlvs, err := ParseQMIResponse(pkt)
	if err != nil {
		t.Fatalf("ParseQMIResponse: %v", err)
	}
	if flags != qmiFlagResponse || txn != 0x0042 || msgID != 0x0021 {
		t.Fatalf("header mismatch: flags=%d txn=%d msg=%x", flags, txn, msgID)
	}
	if err := CheckQMIResult(tlvs); err != nil {
		t.Fatalf("CheckQMIResult unexpected error: %v", err)
	}
	mfr, ok := FindTLVString(tlvs, 0x01)
	if !ok || mfr != "QUALCOMM" {
		t.Fatalf("mfr = %q (ok=%v), want QUALCOMM", mfr, ok)
	}
}

type mockQMI struct {
	calls []struct {
		svc   uint32
		msgID uint16
		tlvs  []TLV
	}
	handler func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error)
}

func (m *mockQMI) Connect() error { return nil }
func (m *mockQMI) Close() error   { return nil }
func (m *mockQMI) Call(service uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
	m.calls = append(m.calls, struct {
		svc   uint32
		msgID uint16
		tlvs  []TLV
	}{service, msgID, tlvs})
	return m.handler(service, msgID, tlvs)
}

func TestQMIUIMChannelSmartCardOperations(t *testing.T) {
	aid := mustHex(t, "A0000005591010FFFFFFFF8900000100")
	apduCall := 0
	var openedWith []uint16
	mq := &mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			if svc != QMIServiceUIM {
				t.Fatalf("unexpected service %d", svc)
			}
			switch msgID {
			case qmiUIMOpenLogicalChannel:
				openedWith = append(openedWith, msgID)
				slot, _ := FindTLV(tlvs, 0x01)
				aidVal, _ := FindTLV(tlvs, 0x10)
				if !bytes.Equal(slot, []byte{1}) {
					t.Fatalf("open slot = %x, want 01", slot)
				}
				if len(aidVal) != 1+len(aid) || aidVal[0] != byte(len(aid)) {
					t.Fatalf("open AID TLV malformed: %x", aidVal)
				}
				return []TLV{{Type: 0x10, Value: []byte{2}}}, nil

			case qmiUIMLogicalChannel:
				if _, isClose := FindTLV(tlvs, 0x11); isClose {
					return nil, nil
				}
				t.Fatalf("unexpected fallback open 0x003f when 0x0042 succeeded")
				return nil, nil

			case qmiUIMSendAPDU:
				apduCall++
				chVal, _ := FindTLV(tlvs, 0x10)
				if !bytes.Equal(chVal, []byte{2}) {
					t.Fatalf("send APDU channel = %x, want 02", chVal)
				}
				if apduCall == 1 {
					// First chunk returns 61 03 (GET RESPONSE needed)
					resp := []byte{0x04, 0x00, 0xAA, 0xBB, 0x61, 0x03}
					return []TLV{{Type: 0x10, Value: resp}}, nil
				}
				// Second returns 91 02 -> normalized to 90 00
				cmdVal, _ := FindTLV(tlvs, 0x02)
				if len(cmdVal) < 7 || cmdVal[3] != 0xC0 {
					t.Fatalf("expected GET RESPONSE (INS=0xC0), got %x", cmdVal)
				}
				resp := []byte{0x04, 0x00, 0xCC, 0xDD, 0x91, 0x02}
				return []TLV{{Type: 0x10, Value: resp}}, nil
			default:
				t.Fatalf("unexpected msgID 0x%04x", msgID)
			}
			return nil, nil
		},
	}

	ch := NewQMIUIMChannel(mq, 1)
	if err := ch.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	chNum, err := ch.OpenLogicalChannel(aid)
	if err != nil || chNum != 2 {
		t.Fatalf("OpenLogicalChannel = (%d, %v), want (2, nil)", chNum, err)
	}

	resp, err := ch.Transmit([]byte{0x80, 0xE2, 0x91, 0x00, 0x01, 0xFF})
	if err != nil {
		t.Fatalf("Transmit: %v", err)
	}
	want := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0x90, 0x00}
	if !bytes.Equal(resp, want) {
		t.Fatalf("Transmit resp = %x, want %x", resp, want)
	}
	if err := ch.CloseLogicalChannel(chNum); err != nil {
		t.Fatalf("CloseLogicalChannel: %v", err)
	}
	ch.CloseAllChannels()
	if err := ch.Disconnect(); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if len(openedWith) != 1 || openedWith[0] != qmiUIMOpenLogicalChannel {
		t.Fatalf("expected OpenLogicalChannel to use 0x0042 first, got %v", openedWith)
	}
}

func TestQMIUIMChannelFallbackAndProbeErrors(t *testing.T) {
	aid := mustHex(t, "A0000005591010FFFFFFFF8900000100")

	// Case 1: Method A/B/C/D fail on 0x0042/0x003b -> falls back to 0x003f and succeeds.
	var seq []uint16
	ch := NewQMIUIMChannel(&mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			seq = append(seq, msgID)
			if msgID == qmiUIMOpenLogicalChannel || msgID == qmiUIMSendAPDU {
				return nil, &QMIError{Status: 1, Code: 0x0047}
			}
			if msgID == qmiUIMLogicalChannel {
				return []TLV{{Type: 0x10, Value: []byte{3}}}, nil
			}
			return nil, nil
		},
	}, 1)
	gotCh, err := ch.OpenLogicalChannel(aid)
	if err != nil || gotCh != 3 {
		t.Fatalf("fallback OpenLogicalChannel = (%d, %v), want (3, nil)", gotCh, err)
	}
	if seq[0] != qmiUIMOpenLogicalChannel || seq[len(seq)-1] != qmiUIMLogicalChannel {
		t.Fatalf("unexpected call sequence: %v", seq)
	}

	// Case 2: Method C (0x0042 empty AID -> 0x003b SELECT by AID) succeeds.
	chC := NewQMIUIMChannel(&mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			switch msgID {
			case qmiUIMOpenLogicalChannel:
				if _, hasAID := FindTLV(tlvs, 0x10); !hasAID {
					return []TLV{{Type: 0x10, Value: []byte{2}}}, nil
				}
				return nil, &QMIError{Status: 1, Code: 0x0052}
			case qmiUIMSendAPDU:
				chVal, ok := FindTLV(tlvs, 0x10)
				if !ok || !bytes.Equal(chVal, []byte{2}) {
					t.Fatalf("Method C expected channel 2 in TLV 0x10, got %x", chVal)
				}
				cmdVal, _ := FindTLV(tlvs, 0x02)
				if len(cmdVal) < 7 || cmdVal[2] != 0x02 || cmdVal[3] != 0xA4 {
					t.Fatalf("Method C expected SELECT APDU on ch 2, got %x", cmdVal)
				}
				return []TLV{{Type: 0x10, Value: []byte{0x02, 0x00, 0x90, 0x00}}}, nil
			}
			return nil, nil
		},
	}, 1)
	gotChC, err := chC.OpenLogicalChannel(aid)
	if err != nil || gotChC != 2 {
		t.Fatalf("Method C OpenLogicalChannel = (%d, %v), want (2, nil)", gotChC, err)
	}

	// Case 3: Method D (0x003b channel=0 omitted MANAGE CHANNEL open -> SELECT by AID) succeeds.
	chD := NewQMIUIMChannel(&mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			switch msgID {
			case qmiUIMOpenLogicalChannel:
				return nil, &QMIError{Status: 1, Code: 0x0052}
			case qmiUIMSendAPDU:
				cmdVal, _ := FindTLV(tlvs, 0x02)
				chVal, hasCh := FindTLV(tlvs, 0x10)
				if !hasCh && len(cmdVal) >= 7 && cmdVal[3] == 0x70 && cmdVal[4] == 0x00 {
					return []TLV{{Type: 0x10, Value: []byte{0x03, 0x00, 0x04, 0x90, 0x00}}}, nil
				}
				if hasCh && bytes.Equal(chVal, []byte{4}) && cmdVal[3] == 0xA4 {
					return []TLV{{Type: 0x10, Value: []byte{0x02, 0x00, 0x90, 0x00}}}, nil
				}
				t.Fatalf("unexpected APDU in Method D: hasCh=%v ch=%x cmd=%x", hasCh, chVal, cmdVal)
			}
			return nil, nil
		},
	}, 1)
	gotChD, err := chD.OpenLogicalChannel(aid)
	if err != nil || gotChD != 4 {
		t.Fatalf("Method D OpenLogicalChannel = (%d, %v), want (4, nil)", gotChD, err)
	}

	// Case 4: All methods fail -> probeISDR collects probe_errors with QMI error + SW.
	chFail := NewQMIUIMChannel(&mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			if msgID == qmiUIMLogicalChannel {
				if _, isClose := FindTLV(tlvs, 0x11); isClose {
					return nil, nil
				}
			}
			return []TLV{{Type: 0x11, Value: []byte{0x6A, 0x82}}}, &QMIError{Status: 1, Code: 0x0047}
		},
	}, 1)
	foundAID, ok, probeErrs := probeISDR(chFail)
	if ok || foundAID != "" {
		t.Fatalf("expected probeISDR to fail, got (%q, %v)", foundAID, ok)
	}
	if len(probeErrs) != len(knownISDR) {
		t.Fatalf("expected %d probe_errors, got %d", len(knownISDR), len(probeErrs))
	}
	if !bytes.Contains([]byte(probeErrs[0]), []byte("0x0047")) || !bytes.Contains([]byte(probeErrs[0]), []byte("6A82")) {
		t.Fatalf("expected QMI error and SW in probe_errors[0], got %q", probeErrs[0])
	}
}

func TestEsimStatusAPDURestrictedAndNormalSIM(t *testing.T) {
	tlv17 := mustHex(t, "010a981890200190496666f5")
	tlv10 := mustHex(t, "0000ffffffffffff0101000000000102070200ff00")

	// Case 1: GSMA ISD-R returns QMI_ERR_ACCESS_DENIED (0x0052) -> apdu_restricted: true
	qRestricted := &mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			if msgID == qmiUIMGetCardStatus {
				return []TLV{{Type: 0x10, Value: tlv10}, {Type: 0x17, Value: tlv17}}, nil
			}
			if msgID == qmiUIMLogicalChannel {
				if _, isClose := FindTLV(tlvs, 0x11); isClose {
					return nil, nil
				}
			}
			return nil, &QMIError{Status: 1, Code: 0x0052}
		},
	}
	st := esimStatus(qRestricted)
	if st["available"] != false {
		t.Fatalf("expected available=false, got %v", st["available"])
	}
	if st["apdu_restricted"] != true {
		t.Fatalf("expected apdu_restricted=true, got %v", st["apdu_restricted"])
	}
	reason, _ := st["reason"].(string)
	if !bytes.Contains([]byte(reason), []byte("0x0052")) {
		t.Fatalf("expected 0x0052 explanation in reason, got %q", reason)
	}
	if op := esimOp(qRestricted, "esim_list", ""); op["apdu_restricted"] != true {
		t.Fatalf("expected esimOp apdu_restricted=true, got %v", op)
	}

	// Case 2: All AIDs fail with SW=6A82 (0x0050) -> normal SIM (no apdu_restricted)
	qNormalSIM := &mockQMI{
		handler: func(svc uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
			if msgID == qmiUIMGetCardStatus {
				return []TLV{{Type: 0x10, Value: tlv10}, {Type: 0x17, Value: tlv17}}, nil
			}
			if msgID == qmiUIMLogicalChannel {
				if _, isClose := FindTLV(tlvs, 0x11); isClose {
					return nil, nil
				}
			}
			return []TLV{{Type: 0x11, Value: []byte{0x6A, 0x82}}}, &QMIError{Status: 1, Code: 0x0050}
		},
	}
	stSim := esimStatus(qNormalSIM)
	if stSim["available"] != false || stSim["card"] != cardSIM {
		t.Fatalf("expected normal SIM status, got %+v", stSim)
	}
	if _, hasRestricted := stSim["apdu_restricted"]; hasRestricted {
		t.Fatalf("did not expect apdu_restricted on SW=6A82 SIM: %+v", stSim)
	}
	if errs, ok := stSim["probe_errors"].([]string); !ok || len(errs) != len(knownISDR) {
		t.Fatalf("expected %d probe_errors, got %v", len(knownISDR), stSim["probe_errors"])
	}
}

func TestDepersonalizationTLVs(t *testing.T) {
	tlvs := buildDepersonalizationTLVs(2, 0, "12345678", 1)
	info, ok := FindTLV(tlvs, 0x01)
	if !ok {
		t.Fatalf("missing TLV 0x01")
	}
	want := append([]byte{2, 0, 8}, []byte("12345678")...)
	if !bytes.Equal(info, want) {
		t.Fatalf("TLV 0x01 = %x, want %x", info, want)
	}
	slot, ok := FindTLV(tlvs, 0x10)
	if !ok || !bytes.Equal(slot, []byte{1}) {
		t.Fatalf("TLV 0x10 = %x, want 01", slot)
	}
}

func TestNASSignalAndThermal(t *testing.T) {
	// LTE TLV 0x14: rssi=-65 (0xbf), rsrq=-9 (0xf7), rsrp=-92 (0xffa4 LE = a4 ff), snr=145 (14.5 dB = 91 00)
	// NR5G TLV 0x17: rsrp=-88 (0xffa8 LE = a8 ff), snr=210 (21.0 dB = d2 00)
	sig := parseNASSignalInfo([]TLV{
		{Type: 0x14, Value: mustHex(t, "bff7a4ff9100")},
		{Type: 0x17, Value: mustHex(t, "a8ffd200")},
	})
	if sig.RSSIdBm != "-65" || sig.RSRQdB != "-9" || sig.RSRPdBm != "-92" || sig.SNRdB != "14.5" {
		t.Fatalf("LTE signal mismatch: %+v", sig)
	}
	if sig.NRRSRPdBm != "-88" || sig.NRSNRdB != "21.0" {
		t.Fatalf("NR signal mismatch: %+v", sig)
	}

	tmp := t.TempDir()
	z0 := filepath.Join(tmp, "thermal_zone0")
	if err := os.MkdirAll(z0, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(z0, "type"), []byte("cpu0-thermal\n"), 0644)
	_ = os.WriteFile(filepath.Join(z0, "temp"), []byte("54300\n"), 0644)
	temps := readThermalZonesFrom(tmp)
	if len(temps) != 1 || temps[0].Sensor != "cpu0-thermal" || temps[0].Celsius != "54.3" {
		t.Fatalf("thermal mismatch: %+v", temps)
	}
}

func TestAPNAndSMSStoresAndPDU(t *testing.T) {
	tmp := t.TempDir()
	oldAPN := apnStorePath
	oldSMS := smsStorePath
	apnStorePath = filepath.Join(tmp, "apns.json")
	smsStorePath = filepath.Join(tmp, "sms.json")
	defer func() {
		apnStorePath = oldAPN
		smsStorePath = oldSMS
	}()

	res := apnSet(APNEntry{
		ICCID: "8981XXXXXXXXXXXXXXX",
		APN:   "rakuten.jp",
		Auth:  "0",
		Label: "Rakuten",
	})
	if res["result"] != "ok" {
		t.Fatalf("apnSet failed: %v", res)
	}
	e, ok := apnGet("8981XXXXXXXXXXXXXXX")
	if !ok || e.APN != "rakuten.jp" {
		t.Fatalf("apnGet mismatch: %+v ok=%v", e, ok)
	}
	if del := apnDelete("8981XXXXXXXXXXXXXXX"); del["result"] != "ok" {
		t.Fatalf("apnDelete failed: %v", del)
	}

	// Standard GSM-7 SMS-DELIVER PDU: "hello" from +31612345678
	pduHex := "07911326040000F0040B911326143254F600001210102130406305E8329BFD06"
	p, err := decodeDeliver(pduHex)
	if err != nil {
		t.Fatalf("decodeDeliver: %v", err)
	}
	if p.Text != "hello" || p.From != "+31624123456" {
		t.Fatalf("decoded PDU mismatch: %+v", p)
	}

	msgs := reassembleSMS([]smsPart{{Storage: wmsStorageNV, Index: 1, Unread: true, Raw: pduHex, PDU: p}})
	if len(msgs) != 1 || msgs[0].Text != "hello" {
		t.Fatalf("reassembleSMS mismatch: %+v", msgs)
	}
	msgs[0].ICCID = "8981200522620111108F"
	if err := saveSMSStore(smsStore{Messages: msgs}); err != nil {
		t.Fatalf("saveSMSStore: %v", err)
	}
	sims := smsSIMs()
	gotList := sims["sims"].([]SMSSIMSummary)
	if len(gotList) != 1 || gotList[0].Count != 1 || gotList[0].Unread != 1 {
		t.Fatalf("smsSIMs mismatch: %+v", sims)
	}
}

func TestRPCDMethodsAndActivationCode(t *testing.T) {
	b, err := json.Marshal(methods)
	if err != nil || len(b) == 0 {
		t.Fatalf("methods marshal failed: %v", err)
	}
	for _, k := range []string{"overview", "qrtr_list", "esim_status", "simlock_unlock", "apn_set", "sms_import", "modem_reset"} {
		if _, ok := methods[k]; !ok {
			t.Fatalf("missing rpcd method %q", k)
		}
	}

	ac, err := parseActivationCode("LPA:1$rsp.example.com$MATCH-123$1.2.3$CONF")
	if err != nil {
		t.Fatalf("parseActivationCode: %v", err)
	}
	if ac.SMDP.Host != "rsp.example.com" || ac.MatchingID != "MATCH-123" || ac.OID != "1.2.3" || ac.ConfirmationCode != "CONF" {
		t.Fatalf("unexpected ActivationCode: %+v", ac)
	}
}
