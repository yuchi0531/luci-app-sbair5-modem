package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func min(a, b int) int { if a < b { return a }; return b }

const qmiUIMDepersonalization uint16 = 0x0029

func main() {
	scan := flag.Bool("scan", false, "scan UIM message ids")
	svc := flag.Int("service", 0x0b, "QMI service id")
	msg := flag.Int("msg", 0, "message id")
	tlvHex := flag.String("tlv", "", "raw TLV hex (type, len, value)")
	pathStr := flag.String("path", "", "path string to send as TLV 0x01")
	tlv1 := flag.String("tlv1", "", "raw bytes for TLV 0x01 (hex)")
	tlv10 := flag.String("tlv10", "", "raw bytes for TLV 0x10 (hex; use -1 for empty)")
	tlv2 := flag.String("tlv2", "", "raw bytes for TLV 0x02 (hex)")
	tlv11 := flag.String("t11", "", "raw bytes for TLV 0x11 (hex)")
	tlv12 := flag.String("t12", "", "raw bytes for TLV 0x12 (hex)")
	genTLVs := flag.String("tlvs", "", "generic TLVs: t:hex,t:hex (t=hex type, -1=empty)")
	from := flag.Int("from", 0x5000, "scan range start")
	to := flag.Int("to", 0x50ff, "scan range end")
	feature := flag.Int("feature", 2, "perso feature (0=GW_NETWORK, 2=GW_SERVICE_PROVIDER)")
	op := flag.Int("op", 0, "operation (0=deactivate)")
	key := flag.String("key", "", "control key")
	keyhex := flag.String("keyhex", "", "control key as raw hex bytes")
	slot := flag.Int("slot", 1, "slot")
	flag.Parse()

	q := NewQMIClient()
	q.SetTimeout(15 * time.Second)
	if err := q.Connect(); err != nil {
		fmt.Fprintln(os.Stderr, "qmi:", err)
		os.Exit(1)
	}
	defer q.Close()

	if *msg != 0 {
		q.SetTimeout(6 * time.Second)
		var tlvs []TLV
		if *tlv1 != "" {
			var b []byte
			for i := 0; i+1 < len(*tlv1); i += 2 {
				var v byte
				fmt.Sscanf((*tlv1)[i:i+2], "%02x", &v)
				b = append(b, v)
			}
			tlvs = append(tlvs, TLV{Type: 0x01, Value: b})
		}
		if *pathStr != "" {
			tlvs = append(tlvs, TLV{Type: 0x01, Value: append([]byte(*pathStr), 0)})
		}
		if *tlv10 != "" {
			var b []byte
			if *tlv10 != "-1" {
				for i := 0; i+1 < len(*tlv10); i += 2 {
					var v byte
					fmt.Sscanf((*tlv10)[i:i+2], "%02x", &v)
					b = append(b, v)
				}
			}
			tlvs = append(tlvs, TLV{Type: 0x10, Value: b})
		}
		if *tlv2 != "" {
			var b []byte
			for i := 0; i+1 < len(*tlv2); i += 2 {
				var v byte
				fmt.Sscanf((*tlv2)[i:i+2], "%02x", &v)
				b = append(b, v)
			}
			tlvs = append(tlvs, TLV{Type: 0x02, Value: b})
		}
		if *tlv11 != "" {
			var b []byte
			for i := 0; i+1 < len(*tlv11); i += 2 {
				var v byte
				fmt.Sscanf((*tlv11)[i:i+2], "%02x", &v)
				b = append(b, v)
			}
			tlvs = append(tlvs, TLV{Type: 0x11, Value: b})
		}
		if *tlv12 != "" {
			var b []byte
			for i := 0; i+1 < len(*tlv12); i += 2 {
				var v byte
				fmt.Sscanf((*tlv12)[i:i+2], "%02x", &v)
				b = append(b, v)
			}
			tlvs = append(tlvs, TLV{Type: 0x12, Value: b})
		}
		if *genTLVs != "" {
			for _, item := range strings.Split(*genTLVs, ",") {
				parts := strings.SplitN(item, ":", 2)
				if len(parts) != 2 { continue }
				var t uint8
				fmt.Sscanf(parts[0], "%x", &t)
				var b []byte
				if parts[1] != "-1" {
					for i := 0; i+1 < len(parts[1]); i += 2 {
						var v byte
						fmt.Sscanf(parts[1][i:i+2], "%02x", &v)
						b = append(b, v)
					}
				}
				tlvs = append(tlvs, TLV{Type: t, Value: b})
			}
		}
		if *tlvHex != "" {
			var b []byte
			for i := 0; i+1 < len(*tlvHex); i += 2 {
				var v byte
				fmt.Sscanf((*tlvHex)[i:i+2], "%02x", &v)
				b = append(b, v)
			}
			tlvs = append(tlvs, TLV{Type: 0x02, Value: b})
		}
		q.SetTimeout(6 * time.Second)
		resp, err := q.Call(uint32(*svc), uint16(*msg), tlvs)
		if err != nil {
			fmt.Printf("svc=0x%02x msg=0x%04x err=%v resp=% x\n", *svc, *msg, err, resp)
		} else {
			fmt.Printf("svc=0x%02x msg=0x%04x OK resp=% x\n", *svc, *msg, resp)
		}
		return
	}

	if *scan {
		q.SetTimeout(600 * time.Millisecond)
		for id := *from; id <= *to; id++ {
			resp, err := q.Call(uint32(*svc), uint16(id), nil)
			status := "ok"
			if err != nil {
				status = err.Error()
			} else if len(resp) > 0 {
				status = "resp:" + fmt.Sprintf("% x", resp[:min(len(resp), 12)])
			}
			if status != "timeout" && !strings.Contains(status, "timeout") {
				fmt.Printf("0x%04x %s\n", id, status)
			}
		}
		return
	}

	var keyBytes []byte
	if *keyhex != "" {
		for i := 0; i+1 < len(*keyhex); i += 2 {
			var v byte
			fmt.Sscanf((*keyhex)[i:i+2], "%02x", &v)
			keyBytes = append(keyBytes, v)
		}
	} else {
		keyBytes = []byte(*key)
	}
	info := make([]byte, 3+len(keyBytes))
	info[0] = byte(*feature)
	info[1] = byte(*op)
	info[2] = byte(len(keyBytes))
	copy(info[3:], keyBytes)
	tlvs := []TLV{
		{Type: 0x01, Value: info},
	}
	if *slot > 0 {
		tlvs = append(tlvs, TLV{Type: 0x10, Value: []byte{byte(*slot)}})
	}
	resp, err := q.Call(QMIServiceUIM, qmiUIMDepersonalization, tlvs)
	_ = binary.LittleEndian
	if err != nil {
		fmt.Printf("FAIL feature=%d op=%d key=%q err=%v", *feature, *op, *key, err)
		if rem, ok := FindTLV(resp, 0x10); ok && len(rem) >= 2 {
			fmt.Printf(" (verify_left=%d unblock_left=%d)", rem[0], rem[1])
		}
		fmt.Println()
		return
	}
	fmt.Printf("OK feature=%d op=%d key=%q resp=% x\n", *feature, *op, *key, resp)
}
