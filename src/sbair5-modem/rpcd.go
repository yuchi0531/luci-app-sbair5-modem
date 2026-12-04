// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// rpcd exec backend for the ubus object "sbair5".
//
// `rpcd list` never touches QRTR or the modem.
// `rpcd call <method>` always exits 0 and reports errors as {"error": "..."}.

var methods = map[string]map[string]any{
	"overview":             {},
	"qrtr_list":            {},
	"esim_status":          {},
	"esim_list":            {},
	"esim_enable":          {"iccid": ""},
	"esim_disable":         {"iccid": ""},
	"esim_delete":          {"iccid": ""},
	"esim_nickname":        {"iccid": "", "nickname": ""},
	"esim_download":        {"activation_code": "", "confirmation_code": ""},
	"esim_download_status": {},
	"simlock_get":          {},
	"simlock_unlock":       {"code": "", "feature": 0, "slot": 0},
	"apn_status":           {},
	"apn_set":              {"iccid": "", "apn": "", "auth": "", "username": "", "password": "", "iptype": "", "label": ""},
	"apn_delete":           {"iccid": ""},
	"apn_apply":            {},
	"modem_reset":          {},
	"modem_reset_status":   {},
	"sms_status":           {},
	"sms_list":             {},
	"sms_import":           {},
	"sms_sims":             {},
	"sms_messages":         {"iccid": "", "limit": 0},
	"sms_delete":           {"hash": ""},
	"sms_purge":            {"iccid": ""},
}

type rpcdArgs struct {
	ICCID            string `json:"iccid"`
	ActivationCode   string `json:"activation_code"`
	ConfirmationCode string `json:"confirmation_code"`
	Nickname         string `json:"nickname"`
	Code             string `json:"code"`
	Feature          int    `json:"feature"`
	Slot             int    `json:"slot"`
	APN              string `json:"apn"`
	Auth             string `json:"auth"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	IPType           string `json:"iptype"`
	Label            string `json:"label"`
	Limit            int    `json:"limit"`
	Hash             string `json:"hash"`
}

func cmdRPCD(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: sbair5-modem rpcd list|call <method>")
		return 2
	}
	switch args[0] {
	case "list":
		emit(methods)
		return 0
	case "call":
		if len(args) < 2 {
			return rpcdError("usage: sbair5-modem rpcd call <method>")
		}
		return rpcdCall(args[1])
	default:
		return rpcdError("unknown rpcd verb %q", args[0])
	}
}

func rpcdError(format string, a ...any) int {
	emit(map[string]any{"error": fmt.Sprintf(format, a...)})
	return 0
}

func rpcdCall(method string) int {
	if _, ok := methods[method]; !ok {
		return rpcdError("unknown method %q", method)
	}

	var in rpcdArgs
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
		dec := json.NewDecoder(os.Stdin)
		if err := dec.Decode(&in); err != nil && err.Error() != "EOF" {
			return rpcdError("bad arguments: %v", err)
		}
	}

	// Non-modem methods (file-only / async worker launchers) run without QMI lock.
	switch method {
	case "esim_download_status":
		emit(readJob("download"))
		return 0
	case "esim_download":
		emit(startDownload(in.ActivationCode, in.ConfirmationCode))
		return 0
	case "modem_reset_status":
		emit(readJob("reset"))
		return 0
	case "modem_reset":
		emit(startModemReset())
		return 0
	case "apn_set":
		emit(APNSetHelper(in))
		return 0
	case "apn_delete":
		emit(apnDelete(in.ICCID))
		return 0
	case "sms_sims":
		emit(smsSIMs())
		return 0
	case "sms_messages":
		emit(smsMessages(in.ICCID, in.Limit))
		return 0
	case "qrtr_list":
		svcs, err := listServices()
		if err != nil {
			return rpcdError("QRTR 検出エラー: %v", err)
		}
		emit(map[string]any{"services": svcs})
		return 0
	}

	q := NewQMIClient()
	switch method {
	case "esim_status", "esim_list", "esim_enable", "esim_disable", "esim_delete", "esim_nickname":
		q.SetTimeout(30 * time.Second)
	default:
		q.SetTimeout(8 * time.Second)
	}
	if err := q.Connect(); err != nil {
		return rpcdError("QMI に接続できません: %v", err)
	}
	defer q.Close()

	switch method {
	case "overview":
		emit(collectOverview(q))
	case "simlock_get":
		emit(simlockGet(q))
	case "simlock_unlock":
		slot := uint8(*simSlot)
		if in.Slot > 0 {
			slot = uint8(in.Slot)
		}
		emit(uimDepersonalize(q, uint8(in.Feature), in.Code, slot))
	case "apn_status":
		emit(apnStatus(q))
	case "apn_apply":
		emit(apnApply(q))
	case "sms_status":
		emit(smsStatus(q))
	case "sms_list":
		emit(smsListModem(q))
	case "sms_import":
		emit(smsImport(q))
	case "sms_delete":
		emit(smsDelete(q, in.Hash))
	case "sms_purge":
		emit(smsPurge(q, in.ICCID))
	case "esim_status":
		emit(esimStatus(q))
	case "esim_list", "esim_enable", "esim_disable", "esim_delete", "esim_nickname":
		emit(esimOp(q, method, in.ICCID, in.Nickname))
	}
	return 0
}

func APNSetHelper(in rpcdArgs) map[string]any {
	return apnSet(APNEntry{
		ICCID:    in.ICCID,
		APN:      in.APN,
		Auth:     in.Auth,
		Username: in.Username,
		Password: in.Password,
		IPType:   in.IPType,
		Label:    in.Label,
	})
}
