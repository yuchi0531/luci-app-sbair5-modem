// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// QMI NAS service (0x03): serving system, signal info, and cell location.

const (
	qmiNASGetServingSystem   uint16 = 0x0024
	qmiNASGetCellLocation    uint16 = 0x0043
	qmiNASGetSignalInfo      uint16 = 0x004f
	qmiNASGetHomeNetwork     uint16 = 0x0025
)

var nasRegStateMap = map[uint8]string{
	0: "未登録",
	1: "登録済み",
	2: "未登録(検索中)",
	3: "登録拒否",
	4: "不明",
}

var nasRadioInterfaceMap = map[int8]string{
	-1: "UNKNOWN",
	0:  "NONE",
	1:  "CDMA_1X",
	2:  "CDMA_EVDO",
	4:  "GSM",
	5:  "UMTS",
	8:  "LTE",
	9:  "TD-SCDMA",
	12: "NR5G",
}

// NASServingSystem holds decoded fields from NAS_GET_SERVING_SYSTEM (0x0024).
type NASServingSystem struct {
	RegState     uint8
	Registration string
	Registered   bool
	CSAttached   bool
	PSAttached   bool
	RadioTechs   []string
	AccessTech   string
	MCC          uint16
	MNC          uint16
	MNC3Digit    bool
	HasPLMN      bool
	Operator     string
	LAC          uint16
	TAC          uint16
	CellID       uint32
	HasTAC       bool
	HasCellID    bool
	Roaming      *uint8
}

// NASSignalInfo holds decoded signal metrics from NAS_GET_SIGNAL_INFO (0x004f).
type NASSignalInfo struct {
	RSSIdBm string
	RSRPdBm string
	RSRQdB  string
	SNRdB   string

	NRRSRPdBm string
	NRRSRQdB  string
	NRSNRdB   string
}

// NASCellLocation holds decoded LTE/NR5G cell info from NAS_GET_CELL_LOCATION_INFO (0x0043).
type NASCellLocation struct {
	LTEEARFCN uint16
	LTEPCI    uint16
	LTETAC    uint16
	LTECellID uint32
	HasLTE    bool

	NRARFCN uint32
	NRPCI   uint16
	NRRSRP  string
	NRRSRQ  string
	NRSNR   string
	HasNR   bool
}

func decodeQMIString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n := int(b[0])
	if 1+n <= len(b) {
		return strings.TrimRight(string(b[1:1+n]), "\x00")
	}
	return strings.TrimRight(string(b), "\x00")
}

// parseNASServingSystem decodes TLVs from NAS_GET_SERVING_SYSTEM (0x0024).
func parseNASServingSystem(tlvs []TLV) NASServingSystem {
	var out NASServingSystem

	if v, ok := FindTLV(tlvs, 0x01); ok && len(v) >= 5 {
		out.RegState = v[0]
		out.Registration = nasRegStateMap[out.RegState]
		if out.Registration == "" {
			out.Registration = fmt.Sprintf("state=%d", out.RegState)
		}
		out.Registered = out.RegState == 1
		out.CSAttached = v[1] == 1
		out.PSAttached = v[2] == 1
		cnt := int(v[4])
		for i := 0; i < cnt && 5+i < len(v); i++ {
			rat := int8(v[5+i])
			if name, ok := nasRadioInterfaceMap[rat]; ok && rat != 0 {
				out.RadioTechs = append(out.RadioTechs, name)
			}
		}
		if len(out.RadioTechs) > 0 {
			out.AccessTech = strings.Join(out.RadioTechs, " + ")
		}
	}

	if v, ok := FindTLV(tlvs, 0x10); ok && len(v) >= 1 {
		r := v[0]
		out.Roaming = &r
		if out.Registered && r == 0 {
			out.Registration = "登録済み(ローミング)"
		}
	}

	if v, ok := FindTLV(tlvs, 0x12); ok && len(v) >= 4 {
		out.MCC = binary.LittleEndian.Uint16(v[0:2])
		out.MNC = binary.LittleEndian.Uint16(v[2:4])
		out.HasPLMN = true
		if len(v) > 4 {
			out.Operator = decodeQMIString(v[4:])
		}
	}

	if v, ok := FindTLV(tlvs, 0x27); ok && len(v) >= 5 {
		out.MCC = binary.LittleEndian.Uint16(v[0:2])
		out.MNC = binary.LittleEndian.Uint16(v[2:4])
		out.MNC3Digit = v[4] != 0
		out.HasPLMN = true
	}

	if v, ok := FindTLV(tlvs, 0x1c); ok && len(v) >= 2 {
		out.LAC = binary.LittleEndian.Uint16(v[0:2])
	}
	if v, ok := FindTLV(tlvs, 0x24); ok && len(v) >= 2 {
		out.TAC = binary.LittleEndian.Uint16(v[0:2])
		out.HasTAC = true
	}
	if v, ok := FindTLV(tlvs, 0x1d); ok && len(v) >= 4 {
		out.CellID = binary.LittleEndian.Uint32(v[0:4])
		out.HasCellID = true
	}
	return out
}

func validInt8RSSI(v int8) bool {
	return v != -128 && v < 0
}

func validInt16(v int16) bool {
	return v != math.MinInt16 && v != 0x7fff
}

// parseNASSignalInfo decodes TLVs from NAS_GET_SIGNAL_INFO (0x004f).
func parseNASSignalInfo(tlvs []TLV) NASSignalInfo {
	var sig NASSignalInfo

	// TLV 0x14: LTE Signal Strength: rssi(i8), rsrq(i8), rsrp(i16), snr(i16 in 0.1 dB)
	if v, ok := FindTLV(tlvs, 0x14); ok && len(v) >= 6 {
		rssi := int8(v[0])
		rsrq := int8(v[1])
		rsrp := int16(binary.LittleEndian.Uint16(v[2:4]))
		snr := int16(binary.LittleEndian.Uint16(v[4:6]))
		if validInt8RSSI(rssi) {
			sig.RSSIdBm = fmt.Sprintf("%d", rssi)
		}
		if rsrq != -128 && rsrq <= 0 {
			sig.RSRQdB = fmt.Sprintf("%d", rsrq)
		}
		if validInt16(rsrp) && rsrp < 0 {
			sig.RSRPdBm = fmt.Sprintf("%d", rsrp)
		}
		if validInt16(snr) {
			sig.SNRdB = fmt.Sprintf("%.1f", float64(snr)/10.0)
		}
	} else if v, ok := FindTLV(tlvs, 0x13); ok && len(v) >= 1 {
		rssi := int8(v[0])
		if validInt8RSSI(rssi) {
			sig.RSSIdBm = fmt.Sprintf("%d", rssi)
		}
	} else if v, ok := FindTLV(tlvs, 0x12); ok && len(v) >= 1 {
		rssi := int8(v[0])
		if validInt8RSSI(rssi) {
			sig.RSSIdBm = fmt.Sprintf("%d", rssi)
		}
	}

	// TLV 0x17: 5G Signal Strength: rsrp(i16), snr(i16 in 0.1 dB)
	if v, ok := FindTLV(tlvs, 0x17); ok && len(v) >= 4 {
		rsrp := int16(binary.LittleEndian.Uint16(v[0:2]))
		snr := int16(binary.LittleEndian.Uint16(v[2:4]))
		if validInt16(rsrp) && rsrp < 0 {
			sig.NRRSRPdBm = fmt.Sprintf("%d", rsrp)
		}
		if validInt16(snr) {
			sig.NRSNRdB = fmt.Sprintf("%.1f", float64(snr)/10.0)
		}
	}

	// TLV 0x18: 5G Signal Strength Extended (RSRQ i16)
	if v, ok := FindTLV(tlvs, 0x18); ok && len(v) >= 2 {
		rsrq := int16(binary.LittleEndian.Uint16(v[0:2]))
		if validInt16(rsrq) && rsrq <= 0 {
			sig.NRRSRQdB = fmt.Sprintf("%d", rsrq)
		}
	}

	return sig
}

// parseNASCellLocationInfo decodes TLVs from NAS_GET_CELL_LOCATION_INFO (0x0043).
func parseNASCellLocationInfo(tlvs []TLV) NASCellLocation {
	var loc NASCellLocation

	// TLV 0x13: Intrafrequency LTE Info v2
	// ue_in_idle(1) + plmn(3) + tac(2) + global_cell_id(4) + earfcn(2) + serving_pci(2)
	if v, ok := FindTLV(tlvs, 0x13); ok && len(v) >= 14 {
		loc.LTETAC = binary.LittleEndian.Uint16(v[4:6])
		loc.LTECellID = binary.LittleEndian.Uint32(v[6:10])
		loc.LTEEARFCN = binary.LittleEndian.Uint16(v[10:12])
		loc.LTEPCI = binary.LittleEndian.Uint16(v[12:14])
		loc.HasLTE = true
	}

	// TLV 0x2e: NR5G ARFCN (uint32)
	if v, ok := FindTLV(tlvs, 0x2e); ok && len(v) >= 4 {
		loc.NRARFCN = binary.LittleEndian.Uint32(v[0:4])
		loc.HasNR = true
	}

	// TLV 0x2f: NR5G Cell Information
	// plmn(3) + tac(3) + global_cell_id(8) + pci(2) + rsrq(2) + rsrp(2) + snr(2) = 22 bytes
	if v, ok := FindTLV(tlvs, 0x2f); ok && len(v) >= 22 {
		loc.NRPCI = binary.LittleEndian.Uint16(v[14:16])
		rsrq := int16(binary.LittleEndian.Uint16(v[16:18]))
		rsrp := int16(binary.LittleEndian.Uint16(v[18:20]))
		snr := int16(binary.LittleEndian.Uint16(v[20:22]))
		if validInt16(rsrq) && rsrq <= 0 {
			loc.NRRSRQ = fmt.Sprintf("%.1f", float64(rsrq)/10.0)
		}
		if validInt16(rsrp) && rsrp < 0 {
			loc.NRRSRP = fmt.Sprintf("%.1f", float64(rsrp)/10.0)
		}
		if validInt16(snr) {
			loc.NRSNR = fmt.Sprintf("%.1f", float64(snr)/10.0)
		}
		loc.HasNR = true
	}

	return loc
}
