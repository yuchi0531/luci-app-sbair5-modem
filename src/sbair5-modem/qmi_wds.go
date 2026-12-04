// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// QMI WDS service (0x01) and per-ICCID APN storage (/etc/sbair5/apns.json).

const (
	qmiWDSStartNetwork   uint16 = 0x0020
	qmiWDSGetProfileList uint16 = 0x002a
)

var apnStorePath = "/etc/sbair5/apns.json"

// APNEntry stores APN configuration keyed by SIM ICCID.
type APNEntry struct {
	ICCID    string `json:"iccid"`
	APN      string `json:"apn"`
	Auth     string `json:"auth"`               // "0"=none, "1"=PAP, "2"=CHAP, "3"=PAP/CHAP
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	IPType   string `json:"iptype,omitempty"`   // "ipv4", "ipv6", "ipv4v6"
	Label    string `json:"label,omitempty"`
}

// WDSProfile represents one modem-stored WDS profile from WDS_GET_PROFILE_LIST (0x002a).
type WDSProfile struct {
	Type  uint8  `json:"type"`
	Index uint8  `json:"index"`
	Name  string `json:"name"`
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadAPNStore() (map[string]APNEntry, error) {
	b, err := os.ReadFile(apnStorePath)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]APNEntry{}, nil
		}
		return nil, err
	}
	var m map[string]APNEntry
	if len(strings.TrimSpace(string(b))) == 0 {
		return map[string]APNEntry{}, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]APNEntry{}
	}
	return m, nil
}

func saveAPNStore(m map[string]APNEntry) error {
	return writeJSONAtomic(apnStorePath, m)
}

func apnList() []APNEntry {
	m, err := loadAPNStore()
	if err != nil {
		return []APNEntry{}
	}
	out := make([]APNEntry, 0, len(m))
	for _, e := range m {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ICCID < out[j].ICCID
	})
	return out
}

func apnGet(iccid string) (APNEntry, bool) {
	m, err := loadAPNStore()
	if err != nil {
		return APNEntry{}, false
	}
	e, ok := m[strings.TrimSpace(iccid)]
	return e, ok
}

func apnSet(e APNEntry) map[string]any {
	e.ICCID = strings.TrimSpace(e.ICCID)
	e.APN = strings.TrimSpace(e.APN)
	if e.ICCID == "" {
		return map[string]any{"error": "ICCID が指定されていません。"}
	}
	if e.APN == "" {
		return map[string]any{"error": "APN が指定されていません。"}
	}
	if e.Auth == "" {
		e.Auth = "0"
	}
	if e.IPType == "" {
		e.IPType = "ipv4v6"
	}
	m, err := loadAPNStore()
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("APN ストアを読めません: %v", err)}
	}
	m[e.ICCID] = e
	if err := saveAPNStore(m); err != nil {
		return map[string]any{"error": fmt.Sprintf("APN ストアに書けません: %v", err)}
	}
	return map[string]any{"result": "ok", "iccid": e.ICCID}
}

func apnDelete(iccid string) map[string]any {
	iccid = strings.TrimSpace(iccid)
	if iccid == "" {
		return map[string]any{"error": "ICCID が指定されていません。"}
	}
	m, err := loadAPNStore()
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("APN ストアを読めません: %v", err)}
	}
	delete(m, iccid)
	if err := saveAPNStore(m); err != nil {
		return map[string]any{"error": fmt.Sprintf("APN ストアに書けません: %v", err)}
	}
	return map[string]any{"result": "ok", "iccid": iccid}
}

func parseWDSProfileList(tlvs []TLV) []WDSProfile {
	v, ok := FindTLV(tlvs, 0x01)
	if !ok || len(v) < 1 {
		return nil
	}
	cnt := int(v[0])
	off := 1
	out := make([]WDSProfile, 0, cnt)
	for i := 0; i < cnt && off+3 <= len(v); i++ {
		pType := v[off]
		pIdx := v[off+1]
		nameLen := int(v[off+2])
		off += 3
		if off+nameLen > len(v) {
			break
		}
		out = append(out, WDSProfile{
			Type:  pType,
			Index: pIdx,
			Name:  string(v[off : off+nameLen]),
		})
		off += nameLen
	}
	return out
}

func wdsGetProfileList(q *QMIClient) ([]WDSProfile, error) {
	tlvs, err := q.Call(QMIServiceWDS, qmiWDSGetProfileList, []TLV{
		{Type: 0x10, Value: []byte{0}}, // 3GPP
	})
	if err != nil {
		return nil, err
	}
	return parseWDSProfileList(tlvs), nil
}

func buildStartNetworkTLVs(e APNEntry) []TLV {
	var tlvs []TLV
	if e.APN != "" {
		tlvs = append(tlvs, TLV{Type: 0x14, Value: []byte(e.APN)})
	}
	authVal := uint8(0)
	if n, err := strconv.Atoi(e.Auth); err == nil && n >= 0 && n <= 3 {
		authVal = uint8(n)
	}
	tlvs = append(tlvs, TLV{Type: 0x16, Value: []byte{authVal}})
	if e.Username != "" {
		tlvs = append(tlvs, TLV{Type: 0x17, Value: []byte(e.Username)})
	}
	if e.Password != "" {
		tlvs = append(tlvs, TLV{Type: 0x18, Value: []byte(e.Password)})
	}
	ipFamily := uint8(8) // unspecified
	switch strings.ToLower(e.IPType) {
	case "ipv4":
		ipFamily = 4
	case "ipv6":
		ipFamily = 6
	}
	tlvs = append(tlvs, TLV{Type: 0x19, Value: []byte{ipFamily}})
	return tlvs
}

func wdsStartNetwork(q *QMIClient, e APNEntry) map[string]any {
	tlvs, err := q.Call(QMIServiceWDS, qmiWDSStartNetwork, buildStartNetworkTLVs(e))
	if err != nil {
		out := map[string]any{"error": err.Error()}
		if v, ok := FindTLV(tlvs, 0x10); ok && len(v) >= 2 {
			out["call_end_reason"] = int(v[0]) | (int(v[1]) << 8)
		}
		return out
	}
	out := map[string]any{"result": "ok", "apn": e.APN}
	if v, ok := FindTLV(tlvs, 0x01); ok && len(v) >= 4 {
		handle := uint32(v[0]) | uint32(v[1])<<8 | uint32(v[2])<<16 | uint32(v[3])<<24
		out["packet_data_handle"] = handle
	}
	return out
}

func uciCmd(args ...string) (string, error) {
	out, err := exec.Command("uci", args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func apnStatus(q *QMIClient) map[string]any {
	st, err := uimGetCardStatus(q)
	iccid := ""
	if err == nil {
		_, iccid, _, _ = simStatusSummary(st)
	}
	out := map[string]any{
		"iccid":   iccid,
		"entries": apnList(),
		"store":   apnStorePath,
	}
	if profs, perr := wdsGetProfileList(q); perr == nil {
		out["modem_profiles"] = profs
	}

	wan := map[string]string{}
	for _, k := range []string{"apn", "auth", "username", "iptype"} {
		if v, err := uciCmd("get", "network.wan."+k); err == nil && v != "" {
			wan[k] = v
		}
	}
	out["wan"] = wan

	if e, ok := apnGet(iccid); ok {
		out["entry"] = e
		out["applied"] = wan["apn"] == e.APN
	} else {
		out["applied"] = false
	}
	return out
}

func apnApply(q *QMIClient) map[string]any {
	st, err := uimGetCardStatus(q)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	_, iccid, _, _ := simStatusSummary(st)
	if iccid == "" {
		return map[string]any{"error": "SIM の ICCID を読めません。"}
	}
	e, ok := apnGet(iccid)
	if !ok {
		return map[string]any{"error": "この SIM 用の APN が保存されていません。"}
	}

	// Best-effort UCI network.wan sync when running on OpenWrt.
	uciSynced := false
	if _, err := uciCmd("get", "network.wan"); err == nil {
		_, _ = uciCmd("set", "network.wan.apn="+e.APN)
		if e.Auth != "" {
			_, _ = uciCmd("set", "network.wan.auth="+e.Auth)
		}
		if e.Username != "" {
			_, _ = uciCmd("set", "network.wan.username="+e.Username)
		} else {
			_, _ = uciCmd("delete", "network.wan.username")
		}
		if e.Password != "" {
			_, _ = uciCmd("set", "network.wan.password="+e.Password)
		} else {
			_, _ = uciCmd("delete", "network.wan.password")
		}
		if e.IPType != "" {
			_, _ = uciCmd("set", "network.wan.iptype="+e.IPType)
		}
		if _, err := uciCmd("commit", "network"); err == nil {
			uciSynced = true
			_ = exec.Command("ifup", "wan").Run()
		}
	}

	res := wdsStartNetwork(q, e)
	res["iccid"] = iccid
	res["uci_synced"] = uciSynced
	if _, hasErr := res["error"]; hasErr && uciSynced {
		// On netifd/uqmi setups, netifd may already manage the data call.
		return map[string]any{
			"result":     "ok",
			"iccid":      iccid,
			"apn":        e.APN,
			"uci_synced": true,
			"note":       fmt.Sprintf("UCI network.wan を更新しました (WDS StartNetwork: %v)", res["error"]),
		}
	}
	if _, hasErr := res["error"]; !hasErr {
		res["note"] = fmt.Sprintf("APN %s を適用しました。", e.APN)
	}
	return res
}
