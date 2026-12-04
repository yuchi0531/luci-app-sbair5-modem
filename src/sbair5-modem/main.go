// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

// sbair5-modem - QMI/QRTR modem and eSIM control for OPPO CKB01 (SoftBank Air 5).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

var (
	simSlot = flag.Int("slot", 1, "UIM slot number (1-based)")
	yes     = flag.Bool("y", false, "confirm a destructive operation")
	imei    = flag.String("imei", "", "IMEI to present to SM-DP+")
	confirm = flag.String("cc", "", "confirmation code, when required by profile")
	aidHex  = flag.String("aid", "", "ISD-R AID in hex")
	verbose = flag.Bool("v", false, "log QMI/APDU exchange to stderr")
	mss     = flag.Int("mss", 120, "bytes per APDU block")
	feature = flag.Int("feature", 0, "depersonalization feature (0=GW_NETWORK, 2=GW_SERVICE_PROVIDER)")
)

func emit(v any) {
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
}

func fail(format string, a ...any) {
	emit(map[string]any{"error": fmt.Sprintf(format, a...)})
	os.Exit(1)
}

func main() {
	flag.Usage = usage
	flag.Parse()

	logTo := io.Discard
	level := slog.LevelInfo
	if *verbose {
		logTo, level = os.Stderr, slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(logTo, &slog.HandlerOptions{Level: level})))

	args := parseTrailingFlags(flag.Args())
	if len(args) == 0 {
		usage()
		os.Exit(1)
	}

	switch args[0] {
	case "rpcd":
		os.Exit(cmdRPCD(args[1:]))
	case "qrtr":
		svcs, err := listServices()
		if err != nil {
			fail("QRTR 検出エラー: %v", err)
		}
		emit(map[string]any{"services": svcs})
		return
	case "download-worker":
		if len(args) < 2 {
			os.Exit(2)
		}
		cc := ""
		if len(args) > 2 {
			cc = args[2]
		}
		os.Exit(runDownloadWorker(args[1], cc))
	case "reset-worker":
		os.Exit(runResetWorker())
	case "reset":
		runResetWorker()
		emit(readJob("reset"))
		return
	case "download":
		if len(args) < 2 {
			fail("usage: sbair5-modem download <ACTIVATION-CODE|-> [-cc CODE]")
		}
		code := args[1]
		if code == "-" {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				fail("アクティベーションコードを読めません: %v", err)
			}
			code = strings.TrimSpace(string(b))
		}
		runDownloadWorker(code, *confirm)
		emit(readJob("download"))
		return
	}

	q := NewQMIClient()
	q.SetTimeout(30 * time.Second)
	if err := q.Connect(); err != nil {
		fail("QMI に接続できません: %v", err)
	}
	defer q.Close()

	switch args[0] {
	case "gc":
		ch := NewQMIUIMChannel(q, uint8(*simSlot))
		ch.CloseAllChannels()
		emit(map[string]any{"result": "ok", "operation": "gc"})
	case "overview":
		emit(collectOverview(q))
	case "status":
		emit(esimStatus(q))
	case "list":
		emit(esimOp(q, "esim_list", ""))
	case "enable", "disable", "delete":
		if len(args) < 2 {
			fail("usage: sbair5-modem %s <ICCID> -y", args[0])
		}
		if !*yes {
			fail("%s refused: pass -y to confirm", args[0])
		}
		emit(esimOp(q, "esim_"+args[0], args[1]))
	case "nickname":
		if len(args) < 2 {
			fail("usage: sbair5-modem nickname <ICCID> [<NAME>]")
		}
		name := ""
		if len(args) > 2 {
			name = args[2]
		}
		emit(esimOp(q, "esim_nickname", args[1], name))
	case "apn":
		if len(args) > 1 && args[1] == "apply" {
			emit(apnApply(q))
		} else {
			emit(apnStatus(q))
		}
	case "sms":
		if len(args) > 1 && args[1] == "list" {
			emit(smsListModem(q))
		} else {
			emit(smsImport(q))
		}
	case "simlock":
		if len(args) >= 3 && args[1] == "unlock" {
			emit(uimDepersonalize(q, uint8(*feature), args[2], uint8(*simSlot)))
		} else {
			emit(simlockGet(q))
		}
	default:
		usage()
		os.Exit(1)
	}
}

func parseTrailingFlags(args []string) []string {
	var pos []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-y", "--yes":
			*yes = true
		case "-v", "--verbose":
			*verbose = true
		case "-cc", "--cc":
			if i+1 < len(args) {
				*confirm = args[i+1]
				i++
			}
		case "-imei", "--imei":
			if i+1 < len(args) {
				*imei = args[i+1]
				i++
			}
		case "-aid", "--aid":
			if i+1 < len(args) {
				*aidHex = args[i+1]
				i++
			}
		case "-slot", "--slot":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					*simSlot = n
				}
				i++
			}
		case "-feature", "--feature":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n >= 0 {
					*feature = n
				}
				i++
			}
		default:
			pos = append(pos, args[i])
		}
	}
	return pos
}

func usage() {
	fmt.Fprint(os.Stderr, `sbair5-modem - QMI/QRTR modem and eSIM control for OPPO CKB01 (SoftBank Air 5)

  sbair5-modem qrtr                             list QRTR services (AF_QIPCRTR)
  sbair5-modem overview                         modem, signal, cell, and thermal status
  sbair5-modem status                           SIM status and eUICC availability/profiles
  sbair5-modem list                             eUICC profile list
  sbair5-modem enable  <ICCID> -y               enable an eSIM profile
  sbair5-modem disable <ICCID> -y               disable an eSIM profile
  sbair5-modem delete  <ICCID> -y               delete an eSIM profile (irreversible)
  sbair5-modem nickname <ICCID> [<NAME>]        set/clear eSIM profile nickname
  sbair5-modem download <ACTIVATION-CODE|-> [-cc CODE] [-imei IMEI]
                                                install an eSIM profile (ES9+)
  sbair5-modem apn [apply]                      show or apply stored APN
  sbair5-modem sms [list]                       import received SMS (or list modem SMS)
  sbair5-modem simlock [unlock <CODE> -feature N]
                                                show SIM personalization status or enter unlock code
  sbair5-modem reset                            modem LPM -> Online reset and ifup wan
  sbair5-modem gc                               reclaim leaked UIM logical channels
  sbair5-modem rpcd list|call <method>          rpcd backend (called by rpcd)
`)
}
