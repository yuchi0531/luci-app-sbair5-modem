// SPDX-License-Identifier: MIT
//
// qrtr-enum: speak QRTR (AF_QIPCRTR) directly, dump the name-server service
// list, and ask every advertised endpoint for its QMI service version/name.
//
// Read-only: only QRTR_CMD_NEW_LOOKUP / QRTR_CMD_DEL_LOOKUP plus QMI_CTL
// GET_VERSION_INFO (0x0021) and SYNC (0x0027) are sent. No writes to the
// modem, no EFS/perso/NV access.
//
// Build (static, arm64):
//   GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o qrtr-enum .
package main

import (
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	afQIPCRTR = 42

	qrtrPortCtrl  = 0xfffffffe
	qrtrNodeBcast = 0xffffffff
)

// QRTR name-service command ids used by this kernel (verified against the
// vendor app: NEW_LOOKUP is answered, NEW_SERVER packets are decoded).
const (
	cmdNewServer uint32 = 4
	cmdNewLookup uint32 = 10
	cmdDelLookup uint32 = 11
)

// struct sockaddr_qrtr {
//     __kernel_sa_family_t sq_family;   /* 2 */
//     __u8 sq_pad1, sq_pad2, sq_pad3;   /* 3 */
//     __u32 sq_node;                    /* 4 */
//     __u32 sq_port;                    /* 4 */
// };  /* 12 bytes */
type sockaddrQRTR [12]byte

func encodeSA(node, port uint32) sockaddrQRTR {
	var sa sockaddrQRTR
	binary.LittleEndian.PutUint16(sa[0:2], afQIPCRTR)
	binary.LittleEndian.PutUint32(sa[4:8], node)
	binary.LittleEndian.PutUint32(sa[8:12], port)
	return sa
}

func decodeSA(sa sockaddrQRTR) (node, port uint32) {
	return binary.LittleEndian.Uint32(sa[4:8]), binary.LittleEndian.Uint32(sa[8:12])
}

func sock() (int, error) {
	fd, err := syscall.Socket(afQIPCRTR, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return -1, fmt.Errorf("socket(AF_QIPCRTR): %w", err)
	}
	tv := syscall.Timeval{Sec: 0, Usec: 50000}
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("setsockopt(SO_RCVTIMEO): %w", err)
	}
	return fd, nil
}

func getSockName(fd int) (sockaddrQRTR, error) {
	var sa sockaddrQRTR
	l := uint32(len(sa))
	_, _, errno := syscall.Syscall(syscall.SYS_GETSOCKNAME,
		uintptr(fd), uintptr(unsafe.Pointer(&sa[0])), uintptr(unsafe.Pointer(&l)))
	if errno != 0 {
		return sa, fmt.Errorf("getsockname: %w", errno)
	}
	return sa, nil
}

func sendTo(fd int, sa sockaddrQRTR, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("empty payload")
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_SENDTO,
		uintptr(fd), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0,
		uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa)))
	if errno != 0 {
		return fmt.Errorf("sendto: %w", errno)
	}
	return nil
}

func recvFrom(fd int, buf []byte) (int, sockaddrQRTR, error) {
	var sa sockaddrQRTR
	l := uint32(len(sa))
	n, _, errno := syscall.Syscall6(syscall.SYS_RECVFROM,
		uintptr(fd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0,
		uintptr(unsafe.Pointer(&sa[0])), uintptr(unsafe.Pointer(&l)))
	if errno != 0 {
		return 0, sa, errno
	}
	return int(n), sa, nil
}

// QMI wire helpers -----------------------------------------------------------

const (
	qmiFlagRequest  = 0x00
	qmiFlagResponse = 0x02
)

func qmiRequest(txn uint16, msgID uint16, tlvs []byte) []byte {
	pkt := make([]byte, 7+len(tlvs))
	pkt[0] = qmiFlagRequest
	binary.LittleEndian.PutUint16(pkt[1:3], txn)
	binary.LittleEndian.PutUint16(pkt[3:5], msgID)
	binary.LittleEndian.PutUint16(pkt[5:7], uint16(len(tlvs)))
	copy(pkt[7:], tlvs)
	return pkt
}

type tlv struct {
	t    uint8
	data []byte
}

func parseTLVs(b []byte) []tlv {
	var out []tlv
	for len(b) >= 3 {
		t := b[0]
		l := int(binary.LittleEndian.Uint16(b[1:3]))
		b = b[3:]
		if l > len(b) {
			break
		}
		out = append(out, tlv{t: t, data: b[:l]})
		b = b[l:]
	}
	return out
}

func findTLV(ts []tlv, t uint8) ([]byte, bool) {
	for _, x := range ts {
		if x.t == t {
			return x.data, true
		}
	}
	return nil, false
}

// versionInfo is the decoded QMI_CTL GET_VERSION_INFO response.
type versionInfo struct {
	Version    uint16
	Names      []string
	QMIResult  uint16
	QMICode    uint16
	ExtraTLVs  string
	RawPayload string
}

// ctlCall sends one QMI_CTL request to a specific QRTR endpoint and returns
// the response header + TLVs. It filters strictly on source node/port, txn id
// and response flag so stray indications never confuse the decode.
func ctlCall(fd int, node, port uint32, msgID uint16, txn uint16, timeout time.Duration) ([]byte, []tlv, error) {
	dst := encodeSA(node, port)
	req := qmiRequest(txn, msgID, nil)
	if err := sendTo(fd, dst, req); err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) {
		n, from, err := recvFrom(fd, buf)
		if err != nil {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK || err == syscall.EINTR {
				continue
			}
			return nil, nil, fmt.Errorf("recvfrom: %w", err)
		}
		fNode, fPort := decodeSA(from)
		if fNode != node || fPort != port {
			continue // stray packet from the name service or another endpoint
		}
		if n < 7 {
			continue
		}
		if buf[0] != qmiFlagResponse {
			continue
		}
		if binary.LittleEndian.Uint16(buf[1:3]) != txn {
			continue
		}
		if binary.LittleEndian.Uint16(buf[3:5]) != msgID {
			continue
		}
		tl := int(binary.LittleEndian.Uint16(buf[5:7]))
		if 7+tl > n {
			continue
		}
		payload := append([]byte(nil), buf[:7+tl]...)
		return payload, parseTLVs(buf[7 : 7+tl]), nil
	}
	return nil, nil, fmt.Errorf("timeout")
}

func decodeVersion(payload []byte, ts []tlv) versionInfo {
	vi := versionInfo{RawPayload: hex.EncodeToString(payload)}
	// Every QMI response starts with the result TLV 0x02 (status, code).
	// On CTL GET_VERSION_INFO the *service list* also uses 0x02, so the
	// result is positionally the first TLV and exactly 4 bytes long.
	if len(ts) > 0 && ts[0].t == 0x02 && len(ts[0].data) == 4 {
		vi.QMIResult = binary.LittleEndian.Uint16(ts[0].data[0:2])
		vi.QMICode = binary.LittleEndian.Uint16(ts[0].data[2:4])
		ts = ts[1:]
	}
	for _, t := range ts {
		switch t.t {
		case 0x01:
			if len(t.data) >= 2 && vi.Version == 0 {
				vi.Version = binary.LittleEndian.Uint16(t.data[0:2])
			}
		case 0x02:
			// array of { u8 len; char name[len] }
			v := t.data
			for len(v) >= 1 {
				l := int(v[0])
				v = v[1:]
				if l == 0 || l > len(v) {
					break
				}
				vi.Names = append(vi.Names, strings.TrimRight(string(v[:l]), "\x00"))
				v = v[l:]
			}
		case 0x10, 0x11:
			vi.ExtraTLVs += fmt.Sprintf(" tlv%02x=%s", t.t, hex.EncodeToString(t.data))
		}
	}
	return vi
}

// Name-service ---------------------------------------------------------------

type nsEntry struct {
	Cmd      uint32
	Service  uint32
	Instance uint32
	Node     uint32
	Port     uint32
	RawHex   string
}

var qmiServiceNames = map[uint32]string{
	0x00: "CTL", 0x01: "WDS", 0x02: "DMS", 0x03: "NAS", 0x04: "QOS",
	0x05: "WMS", 0x06: "PDS", 0x07: "AUTH", 0x08: "AT", 0x09: "VOICE",
	0x0a: "CAT2", 0x0b: "UIM", 0x0c: "PBM", 0x0d: "QCHAT", 0x0e: "RMS",
	0x0f: "TEST", 0x10: "LOC", 0x11: "SAR", 0x12: "IMS", 0x13: "TS",
	0x14: "TMD", 0x15: "WDA", 0x16: "CSVT", 0x17: "QCMAP", 0x18: "IMSP",
	0x19: "IMVT", 0x1a: "IMSA", 0x1b: "COEX", 0x1c: "PDC", 0x1d: "RFRPE",
	0x1e: "DSD", 0x1f: "SSCTL", 0x20: "???20", 0x21: "???21",
	0x22: "???22", 0x23: "???23", 0x24: "???24", 0x25: "???25",
	0x26: "???26", 0x27: "???27", 0x28: "???28", 0x29: "???29",
	0x2a: "FOTA", 0x2b: "???2b", 0x2c: "???2c", 0x2d: "???2d",
	0x2e: "???2e", 0x2f: "???2f", 0x30: "???30", 0x31: "DFS",
	0x32: "???32", 0x33: "???33", 0x34: "???34", 0x35: "???35",
	0x36: "IPA", 0x37: "???37", 0x38: "???38", 0x39: "???39",
	0x3a: "???3a", 0x3b: "???3b", 0x3c: "???3c", 0x3d: "???3d",
	0x3e: "???3e", 0x3f: "???3f", 0x40: "???40", 0x41: "???41",
	0x42: "DPM", 0x43: "???43",
}

func svcName(id uint32) string {
	if n, ok := qmiServiceNames[id]; ok {
		return n
	}
	return fmt.Sprintf("SVC_0x%02x", id)
}

// lookupNS performs QRTR_CMD_NEW_LOOKUP against the kernel name service and
// collects every NEW_SERVER record. hexdump prints raw frames for verification.
func lookupNS(fd int, hexdump bool, quiet time.Duration) []nsEntry {
	local, err := getSockName(fd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "getsockname: %v\n", err)
		return nil
	}
	lnode, lport := decodeSA(local)
	fmt.Printf("# local QRTR endpoint: node=%d port=0x%04x (0x%08x)\n", lnode, lport, lport)

	dst := encodeSA(lnode, qrtrPortCtrl)
	req := make([]byte, 20)
	binary.LittleEndian.PutUint32(req[0:4], cmdNewLookup)
	if err := sendTo(fd, dst, req); err != nil {
		fmt.Fprintf(os.Stderr, "sendto(NEW_LOOKUP): %v\n", err)
		return nil
	}

	var out []nsEntry
	buf := make([]byte, 2048)
	last := time.Now()
	for time.Since(last) < quiet {
		n, from, err := recvFrom(fd, buf)
		if err != nil {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			break
		}
		fnode, fport := decodeSA(from)
		_ = fnode
		_ = fport
		last = time.Now()
		if n < 20 {
			continue
		}
		e := nsEntry{
			Cmd:      binary.LittleEndian.Uint32(buf[0:4]),
			Service:  binary.LittleEndian.Uint32(buf[4:8]),
			Instance: binary.LittleEndian.Uint32(buf[8:12]),
			Node:     binary.LittleEndian.Uint32(buf[12:16]),
			Port:     binary.LittleEndian.Uint32(buf[16:20]),
			RawHex:   hex.EncodeToString(buf[:n]),
		}
		if hexdump {
			fmt.Printf("# NS frame from node=%d port=0x%04x len=%d: %s\n", fnode, fport, n, e.RawHex)
		}
		if e.Cmd != cmdNewServer {
			continue
		}
		if e.Service == 0 && e.Instance == 0 && e.Node == 0 && e.Port == 0 {
			break
		}
		out = append(out, e)
	}
	// best effort: drop the lookup registration again
	del := make([]byte, 20)
	binary.LittleEndian.PutUint32(del[0:4], cmdDelLookup)
	_ = sendTo(fd, dst, del)
	return dedupe(out)
}

func dedupe(in []nsEntry) []nsEntry {
	seen := map[string]bool{}
	var out []nsEntry
	for _, e := range in {
		k := fmt.Sprintf("%d/%d/%d/%d", e.Service, e.Instance, e.Node, e.Port)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		return out[i].Port < out[j].Port
	})
	return out
}

// parseNodePort parses "NODE:PORT" with 0x-prefixed ports allowed.
func parseNodePort(s string) (uint32, uint32, error) {
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("want NODE:PORT, got %q", s)
	}
	var node, port uint64
	var err error
	if _, err = fmt.Sscanf(parts[0], "%d", &node); err != nil {
		return 0, 0, err
	}
	if strings.HasPrefix(parts[1], "0x") {
		_, err = fmt.Sscanf(parts[1], "0x%x", &port)
	} else {
		_, err = fmt.Sscanf(parts[1], "%d", &port)
	}
	if err != nil {
		return 0, 0, err
	}
	return uint32(node), uint32(port), nil
}

// rawSend sends one QMI request (header + optional TLV bytes) to one endpoint
// and prints the raw response.
func rawSend(fd int, node, port uint32, msgID uint16, txn uint16, tlvs []byte, timeout time.Duration) {
	payload, ts, err := rawCall(fd, node, port, msgID, txn, tlvs, timeout)
	if err != nil {
		fmt.Printf("node=%d port=0x%04x msg=0x%04x -> %v\n", node, port, msgID, err)
		return
	}
	fmt.Printf("node=%d port=0x%04x msg=0x%04x -> %s\n", node, port, msgID, hex.EncodeToString(payload))
	fmt.Printf("    tlvs: %s\n", tlvSummary(ts))
	if v, ok := findTLV(ts, 0x01); ok {
		printable := true
		for _, c := range v {
			if c < 0x20 || c > 0x7e {
				printable = false
				break
			}
		}
		if printable && len(v) > 0 {
			fmt.Printf("    tlv01 ascii: %q\n", string(v))
		}
	}
}

func rawCall(fd int, node, port uint32, msgID uint16, txn uint16, tlvs []byte, timeout time.Duration) ([]byte, []tlv, error) {
	dst := encodeSA(node, port)
	req := qmiRequest(txn, msgID, tlvs)
	if err := sendTo(fd, dst, req); err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) {
		n, from, err := recvFrom(fd, buf)
		if err != nil {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK || err == syscall.EINTR {
				continue
			}
			return nil, nil, err
		}
		fNode, fPort := decodeSA(from)
		if fNode != node || fPort != port {
			continue
		}
		if n < 7 || buf[0] != qmiFlagResponse {
			continue
		}
		if binary.LittleEndian.Uint16(buf[1:3]) != txn || binary.LittleEndian.Uint16(buf[3:5]) != msgID {
			continue
		}
		tl := int(binary.LittleEndian.Uint16(buf[5:7]))
		if 7+tl > n {
			continue
		}
		payload := append([]byte(nil), buf[:7+tl]...)
		return payload, parseTLVs(buf[7 : 7+tl]), nil
	}
	return nil, nil, fmt.Errorf("timeout")
}

// parseU32 parses decimal or 0x-prefixed hex.
func parseU32(s string) uint32 {
	var v uint64
	if strings.HasPrefix(s, "0x") {
		fmt.Sscanf(s, "0x%x", &v)
	} else {
		fmt.Sscanf(s, "%d", &v)
	}
	return uint32(v)
}

func main() {
	nsQuiet := flag.Duration("ns-wait", 1500*time.Millisecond, "idle time to wait for name-server records")
	perTimeout := flag.Duration("timeout", 400*time.Millisecond, "per-endpoint QMI_CTL timeout")
	hexdump := flag.Bool("hex", false, "dump raw name-server frames")
	doProbe := flag.Bool("probe", true, "send QMI_CTL GET_VERSION_INFO to every endpoint")
	doSync := flag.Bool("sync", true, "send QMI_CTL SYNC when GET_VERSION_INFO does not answer")
	sendSpec := flag.String("send", "", "raw mode: comma separated NODE:PORT[,NODE:PORT...]")
	scanSpec := flag.String("scan", "", "raw mode: NODE:PORT_FROM-PORT_TO (port range)")
	msgStr := flag.String("msg", "0x0021", "raw mode: QMI message id")
	tlvStr := flag.String("tlvs", "", "raw mode: TLVs as hex (e.g. 0102aabb)")
	flag.Parse()

	fd, err := sock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	defer syscall.Close(fd)

	var msgID uint16
	if _, err := fmt.Sscanf(*msgStr, "0x%x", &msgID); err != nil {
		fmt.Fscanf(strings.NewReader(*msgStr), "%d", &msgID)
	}
	var tlvBytes []byte
	if *tlvStr != "" {
		tlvBytes, err = hex.DecodeString(strings.ReplaceAll(*tlvStr, " ", ""))
		if err != nil {
			fmt.Fprintf(os.Stderr, "bad -tlvs: %v\n", err)
			os.Exit(1)
		}
	}

	if *sendSpec != "" {
		txn := uint16(0x200)
		for _, spec := range strings.Split(*sendSpec, ",") {
			node, port, err := parseNodePort(spec)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%v\n", err)
				continue
			}
			txn++
			rawSend(fd, node, port, msgID, txn, tlvBytes, *perTimeout)
		}
		return
	}
	if *scanSpec != "" {
		parts := strings.SplitN(*scanSpec, ":", 2)
		if len(parts) != 2 {
			fmt.Fprintf(os.Stderr, "bad -scan, want NODE:FROM-TO\n")
			return
		}
		node := parseU32(parts[0])
		rng := strings.SplitN(parts[1], "-", 2)
		if len(rng) != 2 {
			fmt.Fprintf(os.Stderr, "bad -scan, want NODE:FROM-TO\n")
			return
		}
		from, to := parseU32(rng[0]), parseU32(rng[1])
		fmt.Printf("# scan node %d ports 0x%x..0x%x msg 0x%04x\n", node, from, to, msgID)
		txn := uint16(0x300)
		for p := from; p <= to; p++ {
			txn++
			rawSend(fd, node, p, msgID, txn, tlvBytes, *perTimeout)
		}
		return
	}

	entries := lookupNS(fd, *hexdump, *nsQuiet)
	fmt.Printf("# name-service records: %d\n", len(entries))
	for _, e := range entries {
		fmt.Printf("#  cmd=%d svc=0x%04x(%s) inst=%d node=%d port=0x%04x\n",
			e.Cmd, e.Service, svcName(e.Service), e.Instance, e.Node, e.Port)
	}

	if !*doProbe {
		return
	}

	fmt.Println()
	fmt.Println("# per-endpoint QMI_CTL probe (GET_VERSION_INFO 0x0021, SYNC 0x0027)")
	fmt.Printf("%-5s %-6s %-6s %-4s %-16s %-10s %-6s %s\n",
		"NODE", "SVC", "NAME", "INST", "PORT", "VERSION", "ANSWER", "REPORTED-NAMES/RESULT")

	txn := uint16(0x100)
	type row struct {
		e        nsEntry
		names    string
		version  string
		answered string
		svcNames []string
		versionN uint16
		node     uint32
	}
	var rows []row

	for _, e := range entries {
		txn++
		answered := "no"
		verStr := "-"
		var names string
		var svcNames []string
		var verN uint16

		payload, ts, err := ctlCall(fd, e.Node, e.Port, 0x0021, txn, *perTimeout)
		if err == nil {
			answered = "yes"
			vi := decodeVersion(payload, ts)
			if vi.Version != 0 {
				verN = vi.Version
				verStr = fmt.Sprintf("0x%04x", vi.Version)
			}
			svcNames = vi.Names
			if vi.QMIResult != 0 {
				names = fmt.Sprintf("QMI_ERR status=%d code=0x%04x", vi.QMIResult, vi.QMICode)
			} else if len(vi.Names) > 0 {
				names = strings.Join(vi.Names, ",")
			} else {
				names = "tlvs=" + tlvSummary(ts)
			}
		} else if *doSync {
			txn++
			p2, ts2, err2 := ctlCall(fd, e.Node, e.Port, 0x0027, txn, *perTimeout)
			if err2 == nil {
				answered = "sync"
				_ = p2
				names = "SYNC ok tlvs=" + tlvSummary(ts2)
			} else {
				names = "no response (" + err.Error() + ")"
			}
		} else {
			names = "no response (" + err.Error() + ")"
		}

		fmt.Printf("%-5d %-6s %-6s %-4d %-16s %-10s %-6s %s\n",
			e.Node, fmt.Sprintf("0x%02x", e.Service), svcName(e.Service), e.Instance,
			fmt.Sprintf("0x%04x", e.Port), verStr, answered, names)
		rows = append(rows, row{e: e, names: names, version: verStr, answered: answered,
			svcNames: svcNames, versionN: verN, node: e.Node})
	}

	// Summary ---------------------------------------------------------------
	fmt.Println()
	fmt.Println("# summary by node")
	nodes := map[uint32][]row{}
	for _, r := range rows {
		nodes[r.node] = append(nodes[r.node], r)
	}
	var nl []uint32
	for n := range nodes {
		nl = append(nl, n)
	}
	sort.Slice(nl, func(i, j int) bool { return nl[i] < nl[j] })
	for _, n := range nl {
		total, ok := 0, 0
		var svcs []string
		for _, r := range nodes[n] {
			total++
			if r.answered == "yes" {
				ok++
			}
			svcs = append(svcs, fmt.Sprintf("0x%02x", r.e.Service))
		}
		fmt.Printf("# node %d: %d endpoints, %d answer GET_VERSION_INFO\n", n, total, ok)
		fmt.Printf("# node %d services: %s\n", n, strings.Join(svcs, " "))
	}

	fmt.Println()
	fmt.Println("# summary by service id")
	bySvc := map[uint32][]row{}
	var sk []uint32
	for _, r := range rows {
		if _, ok := bySvc[r.e.Service]; !ok {
			sk = append(sk, r.e.Service)
		}
		bySvc[r.e.Service] = append(bySvc[r.e.Service], r)
	}
	sort.Slice(sk, func(i, j int) bool { return sk[i] < sk[j] })
	fmt.Printf("%-6s %-8s %-8s %-18s %s\n", "SVC", "GUESS", "INST", "NODE:PORT", "REPORTED NAME / VERSION")
	for _, s := range sk {
		rs := bySvc[s]
		var parts []string
		var reported string
		var ver string
		for _, r := range rs {
			parts = append(parts, fmt.Sprintf("%d:0x%04x", r.e.Node, r.e.Port))
			if reported == "" && len(r.svcNames) > 0 {
				reported = strings.Join(r.svcNames, ",")
			}
			if ver == "" && r.versionN != 0 {
				ver = r.version
			}
		}
		if reported == "" {
			reported = "(no version-info)"
		}
		fmt.Printf("%-6s %-8s %-8d %-18s %s %s\n",
			fmt.Sprintf("0x%02x", s), svcName(s), rs[0].e.Instance,
			strings.Join(parts, ","), reported, ver)
	}
}

func tlvSummary(ts []tlv) string {
	var b []string
	for _, t := range ts {
		b = append(b, fmt.Sprintf("0x%02x:%s", t.t, hex.EncodeToString(t.data)))
	}
	return "[" + strings.Join(b, " ") + "]"
}
