// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Overview aggregation and modem reset (DMS LPM -> Online) via QMI/QRTR.

// Overview is the combined status payload returned by `overview`.
type Overview struct {
	Manufacturer string `json:"manufacturer,omitempty"`
	Model        string `json:"model,omitempty"`
	Revision     string `json:"revision,omitempty"`
	IMEI         string `json:"imei,omitempty"`
	IMEISV       string `json:"imeisv,omitempty"`
	OpMode       string `json:"op_mode,omitempty"`

	CardState   string `json:"card_state,omitempty"`
	SIMStatus   string `json:"sim_status,omitempty"`
	PersoLocked bool   `json:"perso_locked"`
	ICCID       string `json:"iccid,omitempty"`

	Registration string `json:"registration,omitempty"`
	Registered   bool   `json:"registered"`
	Operator     string `json:"operator,omitempty"`
	PLMN         string `json:"plmn,omitempty"`
	AccessTech   string `json:"access_tech,omitempty"`
	TAC          string `json:"tac,omitempty"`
	CellID       string `json:"cell_id,omitempty"`

	RSSIdBm   string `json:"rssi_dbm,omitempty"`
	RSRPdBm   string `json:"rsrp_dbm,omitempty"`
	RSRQdB    string `json:"rsrq_db,omitempty"`
	SNRdB     string `json:"snr_db,omitempty"`
	NRRSRPdBm string `json:"nr_rsrp_dbm,omitempty"`
	NRRSRQdB  string `json:"nr_rsrq_db,omitempty"`
	NRSNRdB   string `json:"nr_snr_db,omitempty"`

	LTEEARFCN uint16 `json:"lte_earfcn,omitempty"`
	LTEPCI    uint16 `json:"lte_pci,omitempty"`
	NRARFCN   uint32 `json:"nr_arfcn,omitempty"`
	NRPCI     uint16 `json:"nr_pci,omitempty"`

	Temperatures []Temperature `json:"temperatures,omitempty"`
	Errors       []string      `json:"errors,omitempty"`
}

func formatPLMN(mcc, mnc uint16, threeDigits bool) string {
	if mcc == 0 {
		return ""
	}
	if threeDigits || mnc >= 100 {
		return fmt.Sprintf("%03d-%03d", mcc, mnc)
	}
	return fmt.Sprintf("%03d-%02d", mcc, mnc)
}

func collectOverview(q *QMIClient) *Overview {
	o := &Overview{}

	dms, dmsErrs := dmsGetDeviceInfo(q)
	o.Manufacturer = dms.Manufacturer
	o.Model = dms.Model
	o.Revision = dms.Revision
	o.IMEI = dms.IMEI
	o.IMEISV = dms.IMEISV
	o.OpMode = dms.OpMode
	o.Errors = append(o.Errors, dmsErrs...)

	if st, err := uimGetCardStatus(q); err != nil {
		o.Errors = append(o.Errors, "UIM_GET_CARD_STATUS: "+err.Error())
	} else {
		cardState, iccid, appState, locked := simStatusSummary(st)
		o.CardState = cardState
		o.SIMStatus = appState
		if o.SIMStatus == "" {
			o.SIMStatus = cardState
		}
		o.ICCID = iccid
		o.PersoLocked = locked
	}

	if tlvs, err := q.Call(QMIServiceNAS, qmiNASGetServingSystem, nil); err != nil {
		o.Errors = append(o.Errors, "NAS_GET_SERVING_SYSTEM: "+err.Error())
	} else {
		ss := parseNASServingSystem(tlvs)
		o.Registration = ss.Registration
		o.Registered = ss.Registered
		o.Operator = ss.Operator
		o.AccessTech = ss.AccessTech
		if ss.HasPLMN {
			o.PLMN = formatPLMN(ss.MCC, ss.MNC, ss.MNC3Digit)
			if o.Operator == "" {
				o.Operator = o.PLMN
			}
		}
		if ss.HasTAC {
			o.TAC = fmt.Sprintf("0x%04x (%d)", ss.TAC, ss.TAC)
		}
		if ss.HasCellID {
			o.CellID = fmt.Sprintf("0x%08x", ss.CellID)
		}
	}

	if tlvs, err := q.Call(QMIServiceNAS, qmiNASGetSignalInfo, nil); err != nil {
		o.Errors = append(o.Errors, "NAS_GET_SIGNAL_INFO: "+err.Error())
	} else {
		sig := parseNASSignalInfo(tlvs)
		o.RSSIdBm = sig.RSSIdBm
		o.RSRPdBm = sig.RSRPdBm
		o.RSRQdB = sig.RSRQdB
		o.SNRdB = sig.SNRdB
		o.NRRSRPdBm = sig.NRRSRPdBm
		o.NRRSRQdB = sig.NRRSRQdB
		o.NRSNRdB = sig.NRSNRdB
	}

	if tlvs, err := q.Call(QMIServiceNAS, qmiNASGetCellLocation, nil); err != nil {
		o.Errors = append(o.Errors, "NAS_GET_CELL_LOCATION_INFO: "+err.Error())
	} else {
		loc := parseNASCellLocationInfo(tlvs)
		if loc.HasLTE {
			o.LTEEARFCN = loc.LTEEARFCN
			o.LTEPCI = loc.LTEPCI
			if o.TAC == "" && loc.LTETAC != 0 {
				o.TAC = fmt.Sprintf("0x%04x (%d)", loc.LTETAC, loc.LTETAC)
			}
			if o.CellID == "" && loc.LTECellID != 0 {
				o.CellID = fmt.Sprintf("0x%08x", loc.LTECellID)
			}
		}
		if loc.HasNR {
			o.NRARFCN = loc.NRARFCN
			o.NRPCI = loc.NRPCI
			if o.NRRSRPdBm == "" {
				o.NRRSRPdBm = loc.NRRSRP
			}
			if o.NRRSRQdB == "" {
				o.NRRSRQdB = loc.NRRSRQ
			}
			if o.NRSNRdB == "" {
				o.NRSNRdB = loc.NRSNR
			}
		}
	}

	o.Temperatures = readThermalZones()
	return o
}

const (
	resetSettle  = 5 * time.Second
	resetPoll    = 3 * time.Second
	resetPollMax = 60 * time.Second
)

func startModemReset() map[string]any {
	out := startJob("reset", "go")
	if _, bad := out["error"]; !bad {
		out["note"] = "30〜60 秒かかります。モデムを LPM → Online に切り替えて再登録します。"
	}
	return out
}

func runResetWorker() int {
	j := newJob("reset")
	j.write()

	j.step("WAN を停止")
	_, _ = exec.Command("ifdown", "wan").CombinedOutput()

	q := NewQMIClient()
	q.SetTimeout(15 * time.Second)
	if err := q.Connect(); err != nil {
		return j.fail("接続", err.Error())
	}

	j.step("モデムを LPM (0x01) に設定")
	if err := dmsSetOpMode(q, qmiDMSOpModeLPM); err != nil {
		_ = q.Close()
		return j.fail("DMS_SET_OP_MODE(LPM)", err.Error())
	}
	time.Sleep(resetSettle)

	j.step("モデムを Online (0x00) に復帰")
	if err := dmsSetOpMode(q, qmiDMSOpModeOnline); err != nil {
		time.Sleep(5 * time.Second)
		if err2 := dmsSetOpMode(q, qmiDMSOpModeOnline); err2 != nil {
			_ = q.Close()
			return j.fail("DMS_SET_OP_MODE(Online)", err2.Error())
		}
	}

	j.step("ネットワークへの登録を待つ")
	registered := false
	for waited := time.Duration(0); waited < resetPollMax; waited += resetPoll {
		time.Sleep(resetPoll)
		tlvs, err := q.Call(QMIServiceNAS, qmiNASGetServingSystem, nil)
		if err != nil {
			continue
		}
		ss := parseNASServingSystem(tlvs)
		if ss.Registered {
			registered = true
			break
		}
	}
	_ = q.Close()

	j.step("WAN を起動")
	if out, err := exec.Command("ifup", "wan").CombinedOutput(); err != nil {
		if !registered {
			return j.fail("登録", fmt.Sprintf("圏外のままです (ifup wan: %v: %s)", err, strings.TrimSpace(string(out))))
		}
	}
	if !registered {
		return j.fail("登録", "Online に戻しましたが、時間内にネットワークへ登録できませんでした。")
	}
	return j.done("完了", "モデムをリセットし、ネットワークへ再登録しました。")
}
