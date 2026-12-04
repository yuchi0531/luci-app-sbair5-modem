// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// QMI DMS service (0x02) and sysfs thermal zone monitoring.

const (
	qmiDMSGetMfr       uint16 = 0x0021
	qmiDMSGetModel     uint16 = 0x0022
	qmiDMSGetRev       uint16 = 0x0023
	qmiDMSGetIDs       uint16 = 0x0025
	qmiDMSGetOpMode    uint16 = 0x002d
	qmiDMSSetOpMode    uint16 = 0x002e
	qmiDMSOpModeOnline uint8  = 0x00
	qmiDMSOpModeLPM    uint8  = 0x01
)

var dmsOpModes = map[uint8]string{
	0: "online",
	1: "low_power",
	2: "factory_test",
	3: "offline",
	4: "reset",
	5: "shutting_down",
	6: "persistent_low_power",
	7: "mode_only_low_power",
}

// DMSInfo holds device identity and operating mode returned by QMI DMS.
type DMSInfo struct {
	Manufacturer string
	Model        string
	Revision     string
	IMEI         string
	IMEISV       string
	MEID         string
	OpMode       string
	OpModeCode   *uint8
}

// Temperature represents one thermal sensor reading in Celsius.
type Temperature struct {
	Sensor  string `json:"sensor"`
	Celsius string `json:"celsius"`
}

func dmsGetDeviceInfo(q *QMIClient) (DMSInfo, []string) {
	var info DMSInfo
	var errs []string

	if tlvs, err := q.Call(QMIServiceDMS, qmiDMSGetMfr, nil); err != nil {
		errs = append(errs, "DMS_GET_MFR: "+err.Error())
	} else if s, ok := FindTLVString(tlvs, 0x01); ok {
		info.Manufacturer = strings.TrimSpace(s)
	}

	if tlvs, err := q.Call(QMIServiceDMS, qmiDMSGetModel, nil); err != nil {
		errs = append(errs, "DMS_GET_MODEL: "+err.Error())
	} else if s, ok := FindTLVString(tlvs, 0x01); ok {
		info.Model = strings.TrimSpace(s)
	}

	if tlvs, err := q.Call(QMIServiceDMS, qmiDMSGetRev, nil); err != nil {
		errs = append(errs, "DMS_GET_REV: "+err.Error())
	} else if s, ok := FindTLVString(tlvs, 0x01); ok {
		info.Revision = strings.TrimSpace(s)
	}

	if tlvs, err := q.Call(QMIServiceDMS, qmiDMSGetIDs, nil); err != nil {
		errs = append(errs, "DMS_GET_IDS: "+err.Error())
	} else {
		if s, ok := FindTLVString(tlvs, 0x11); ok {
			info.IMEI = strings.TrimSpace(s)
		}
		if s, ok := FindTLVString(tlvs, 0x12); ok {
			info.MEID = strings.TrimSpace(s)
		}
		if s, ok := FindTLVString(tlvs, 0x13); ok {
			info.IMEISV = strings.TrimSpace(s)
		}
	}

	if tlvs, err := q.Call(QMIServiceDMS, qmiDMSGetOpMode, nil); err != nil {
		errs = append(errs, "DMS_GET_OP_MODE: "+err.Error())
	} else if v, ok := FindTLV(tlvs, 0x01); ok && len(v) >= 1 {
		m := v[0]
		info.OpModeCode = &m
		if name, ok := dmsOpModes[m]; ok {
			info.OpMode = name
		} else {
			info.OpMode = fmt.Sprintf("unknown(%d)", m)
		}
	}

	return info, errs
}

func dmsSetOpMode(q *QMIClient, mode uint8) error {
	_, err := q.Call(QMIServiceDMS, qmiDMSSetOpMode, []TLV{
		{Type: 0x01, Value: []byte{mode}},
	})
	return err
}

func readThermalZones() []Temperature {
	return readThermalZonesFrom("/sys/class/thermal")
}

func readThermalZonesFrom(baseDir string) []Temperature {
	matches, err := filepath.Glob(filepath.Join(baseDir, "thermal_zone*"))
	if err != nil || len(matches) == 0 {
		return nil
	}
	sort.Strings(matches)
	var out []Temperature
	for _, dir := range matches {
		tempRaw, err := os.ReadFile(filepath.Join(dir, "temp"))
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(strings.TrimSpace(string(tempRaw)), 10, 64)
		if err != nil {
			continue
		}
		sensor := filepath.Base(dir)
		if typeRaw, err := os.ReadFile(filepath.Join(dir, "type")); err == nil {
			if s := strings.TrimSpace(string(typeRaw)); s != "" {
				sensor = s
			}
		}
		out = append(out, Temperature{
			Sensor:  sensor,
			Celsius: fmt.Sprintf("%.1f", float64(milli)/1000.0),
		})
	}
	return out
}
