// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// QRTR / QMI transport for Qualcomm SDX55 over AF_QIPCRTR (42).

const (
	afQIPCRTR         = 42
	qrtrNodeBroadcast = 0xffffffff
	qrtrPortControl   = 0xfffffffe

	qrtrTypeData      uint32 = 1
	qrtrTypeNewServer uint32 = 4
	qrtrTypeNewLookup uint32 = 10

	qmiFlagRequest    uint8 = 0x00
	qmiFlagResponse   uint8 = 0x02
	qmiFlagIndication uint8 = 0x04

	qmiLockPath = "/tmp/sbair5-qmi.lock"
)

// Standard QMI service numbers.
const (
	QMIServiceWDS uint32 = 1
	QMIServiceDMS uint32 = 2
	QMIServiceNAS uint32 = 3
	QMIServiceWMS uint32 = 5
	QMIServiceUIM uint32 = 11
)

var qmiServiceNames = map[uint32]string{
	1: "WDS", 2: "DMS", 3: "NAS", 4: "QOS", 5: "WMS", 6: "PDS",
	7: "AUTH", 8: "AT", 9: "VOICE", 11: "UIM", 12: "PBM", 15: "TEST",
	16: "LOC", 17: "SAR", 20: "TS", 21: "TMD", 22: "WDA", 24: "CSVT",
	25: "QCMAP", 26: "IMSP", 27: "IMSVT", 28: "IMSA", 29: "COEX",
	30: "PDC", 34: "DSD", 36: "RMS", 42: "FOTA", 49: "DFS", 54: "IPA",
	66: "DPM",
}

func qmiServiceName(id uint32) string {
	if s, ok := qmiServiceNames[id]; ok {
		return s
	}
	return "UNKNOWN"
}

// QRTRService describes one QRTR endpoint advertised by the modem.
type QRTRService struct {
	Service  uint32 `json:"service"`
	Name     string `json:"name"`
	Instance uint32 `json:"instance"`
	Node     uint32 `json:"node"`
	Port     uint32 `json:"port"`
}

// TLV is a single QMI Type-Length-Value field.
type TLV struct {
	Type  uint8
	Value []byte
}

// BuildTLVs serialises a slice of TLVs into QMI wire format.
func BuildTLVs(tlvs []TLV) []byte {
	total := 0
	for _, t := range tlvs {
		total += 3 + len(t.Value)
	}
	buf := make([]byte, 0, total)
	for _, t := range tlvs {
		buf = append(buf, t.Type, byte(len(t.Value)), byte(len(t.Value)>>8))
		buf = append(buf, t.Value...)
	}
	return buf
}

// ParseTLVs parses QMI TLV entries from payload bytes.
func ParseTLVs(data []byte) ([]TLV, error) {
	var out []TLV
	off := 0
	for off+3 <= len(data) {
		typ := data[off]
		tlen := int(binary.LittleEndian.Uint16(data[off+1 : off+3]))
		off += 3
		if off+tlen > len(data) {
			return out, fmt.Errorf("TLV 0x%02x truncated (need %d, have %d)", typ, tlen, len(data)-off)
		}
		val := make([]byte, tlen)
		copy(val, data[off:off+tlen])
		out = append(out, TLV{Type: typ, Value: val})
		off += tlen
	}
	if off != len(data) {
		return out, fmt.Errorf("trailing %d bytes after TLVs", len(data)-off)
	}
	return out, nil
}

// FindTLV returns the first TLV value matching typ.
func FindTLV(tlvs []TLV, typ uint8) ([]byte, bool) {
	for _, t := range tlvs {
		if t.Type == typ {
			return t.Value, true
		}
	}
	return nil, false
}

// FindTLVString reads a QMI string TLV, stripping any trailing NUL.
func FindTLVString(tlvs []TLV, typ uint8) (string, bool) {
	v, ok := FindTLV(tlvs, typ)
	if !ok {
		return "", false
	}
	for len(v) > 0 && v[len(v)-1] == 0 {
		v = v[:len(v)-1]
	}
	return string(v), true
}

// QMIError represents a non-zero QMI_RESULT TLV (0x02).
type QMIError struct {
	Status uint16
	Code   uint16
}

func (e *QMIError) Error() string {
	return fmt.Sprintf("QMI error (status=%d, code=0x%04x)", e.Status, e.Code)
}

// CheckQMIResult inspects TLV 0x02 (QMI Result Code) if present.
func CheckQMIResult(tlvs []TLV) error {
	v, ok := FindTLV(tlvs, 0x02)
	if !ok || len(v) < 4 {
		return nil
	}
	status := binary.LittleEndian.Uint16(v[0:2])
	code := binary.LittleEndian.Uint16(v[2:4])
	if status != 0 {
		return &QMIError{Status: status, Code: code}
	}
	return nil
}

// BuildQMIRequest encodes a 7-byte QMI header followed by TLVs.
func BuildQMIRequest(txnID uint16, msgID uint16, tlvs []TLV) []byte {
	body := BuildTLVs(tlvs)
	pkt := make([]byte, 7+len(body))
	pkt[0] = qmiFlagRequest
	binary.LittleEndian.PutUint16(pkt[1:3], txnID)
	binary.LittleEndian.PutUint16(pkt[3:5], msgID)
	binary.LittleEndian.PutUint16(pkt[5:7], uint16(len(body)))
	copy(pkt[7:], body)
	return pkt
}

// ParseQMIResponse decodes a 7-byte QMI header and its TLVs.
func ParseQMIResponse(pkt []byte) (flags uint8, txnID uint16, msgID uint16, tlvs []TLV, err error) {
	if len(pkt) < 7 {
		return 0, 0, 0, nil, fmt.Errorf("short QMI packet: %d bytes", len(pkt))
	}
	flags = pkt[0]
	txnID = binary.LittleEndian.Uint16(pkt[1:3])
	msgID = binary.LittleEndian.Uint16(pkt[3:5])
	tlvLen := int(binary.LittleEndian.Uint16(pkt[5:7]))
	if 7+tlvLen > len(pkt) {
		return flags, txnID, msgID, nil, fmt.Errorf("QMI packet truncated: header claims %d TLV bytes, got %d", tlvLen, len(pkt)-7)
	}
	tlvs, err = ParseTLVs(pkt[7 : 7+tlvLen])
	return flags, txnID, msgID, tlvs, err
}

// sockaddrQRTR matches Linux struct sockaddr_qrtr (12 bytes).
type sockaddrQRTR [12]byte

func encodeSockaddrQRTR(node, port uint32) sockaddrQRTR {
	var sa sockaddrQRTR
	binary.LittleEndian.PutUint16(sa[0:2], afQIPCRTR)
	binary.LittleEndian.PutUint32(sa[4:8], node)
	binary.LittleEndian.PutUint32(sa[8:12], port)
	return sa
}

func decodeSockaddrQRTR(sa sockaddrQRTR) (family uint16, node uint32, port uint32) {
	return binary.LittleEndian.Uint16(sa[0:2]),
		binary.LittleEndian.Uint32(sa[4:8]),
		binary.LittleEndian.Uint32(sa[8:12])
}

func qrtrGetSockName(fd int) (sockaddrQRTR, error) {
	var sa sockaddrQRTR
	saLen := uint32(len(sa))
	_, _, errno := unix.Syscall(unix.SYS_GETSOCKNAME,
		uintptr(fd),
		uintptr(unsafe.Pointer(&sa[0])),
		uintptr(unsafe.Pointer(&saLen)))
	if errno != 0 {
		return sa, fmt.Errorf("getsockname: %w", errno)
	}
	return sa, nil
}

func qrtrSendTo(fd int, sa sockaddrQRTR, data []byte) error {
	if len(data) == 0 {
		return errors.New("empty QRTR payload")
	}
	_, _, errno := unix.Syscall6(unix.SYS_SENDTO,
		uintptr(fd),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		0,
		uintptr(unsafe.Pointer(&sa[0])),
		uintptr(len(sa)))
	if errno != 0 {
		return fmt.Errorf("sendto: %w", errno)
	}
	return nil
}

func qrtrRecvFrom(fd int, buf []byte) (int, sockaddrQRTR, error) {
	var sa sockaddrQRTR
	saLen := uint32(len(sa))
	n, _, errno := unix.Syscall6(unix.SYS_RECVFROM,
		uintptr(fd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
		uintptr(unsafe.Pointer(&sa[0])),
		uintptr(unsafe.Pointer(&saLen)))
	if errno != 0 {
		return 0, sa, errno
	}
	return int(n), sa, nil
}

func qrtrPoll(fd int, timeout time.Duration) (bool, error) {
	ms := int(timeout.Milliseconds())
	if ms < 1 {
		ms = 1
	}
	pfds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(pfds, ms)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return false, err
		}
		return n > 0 && (pfds[0].Revents&unix.POLLIN) != 0, nil
	}
}

// listServices queries the kernel QRTR name server for all active services.
func listServices() ([]QRTRService, error) {
	fd, err := unix.Socket(afQIPCRTR, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, fmt.Errorf("socket(AF_QIPCRTR): %w", err)
	}
	defer unix.Close(fd)

	sq, err := qrtrGetSockName(fd)
	if err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(sq[8:12], qrtrPortControl)

	// qrtr_ctrl_pkt: cmd(4) + service(4) + instance(4) + node(4) + port(4) = 20 bytes
	var req [20]byte
	binary.LittleEndian.PutUint32(req[0:4], qrtrTypeNewLookup)
	if err := qrtrSendTo(fd, sq, req[:]); err != nil {
		return nil, fmt.Errorf("sendto(NEW_LOOKUP): %w", err)
	}

	var svcs []QRTRService
	var resp [64]byte
	for {
		ready, err := qrtrPoll(fd, 1500*time.Millisecond)
		if err != nil || !ready {
			break
		}
		n, _, err := qrtrRecvFrom(fd, resp[:])
		if err != nil || n < 20 {
			continue
		}
		cmd := binary.LittleEndian.Uint32(resp[0:4])
		if cmd != qrtrTypeNewServer {
			continue
		}
		svc := binary.LittleEndian.Uint32(resp[4:8])
		inst := binary.LittleEndian.Uint32(resp[8:12])
		node := binary.LittleEndian.Uint32(resp[12:16])
		port := binary.LittleEndian.Uint32(resp[16:20])
		if svc == 0 && inst == 0 && node == 0 && port == 0 {
			break
		}
		svcs = append(svcs, QRTRService{
			Service:  svc,
			Name:     qmiServiceName(svc),
			Instance: inst,
			Node:     node,
			Port:     port,
		})
	}
	return svcs, nil
}

// QMIClient manages a QRTR socket, service lookup cache, and cross-process flock.
type QMIClient struct {
	fd       int
	lockFD   *os.File
	services []QRTRService
	timeout  time.Duration
	txnID    uint32
}

// NewQMIClient creates a QMIClient with default 5s request timeout.
func NewQMIClient() *QMIClient {
	return &QMIClient{fd: -1, timeout: 5 * time.Second}
}

// SetTimeout sets the per-call response timeout.
func (q *QMIClient) SetTimeout(d time.Duration) {
	if d > 0 {
		q.timeout = d
	}
}

// lock serialises QMI/QRTR access across rpcd-spawned processes via flock.
func (q *QMIClient) lock() error {
	if os.Getenv("UIMDEP_NOLOCK") != "" {
		return nil
	}
	if q.lockFD != nil {
		return nil
	}
	f, err := os.OpenFile(qmiLockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		slog.Debug("[QMI] cannot open lock file, continuing unserialised", "err", err)
		return nil
	}
	for i := 0; ; i++ {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			q.lockFD = f
			return nil
		}
		if i >= 100 {
			f.Close()
			return fmt.Errorf("another sbair5-modem is using the modem (%s)", qmiLockPath)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Connect acquires the cross-process lock and opens the AF_QIPCRTR socket.
// It is idempotent so callers can share a single QMIClient safely.
func (q *QMIClient) Connect() error {
	if err := q.lock(); err != nil {
		return err
	}
	if q.fd >= 0 {
		return nil
	}
	fd, err := unix.Socket(afQIPCRTR, unix.SOCK_DGRAM, 0)
	if err != nil {
		return fmt.Errorf("socket(AF_QIPCRTR): %w", err)
	}
	q.fd = fd
	return nil
}

// Close closes the QRTR socket and releases the cross-process flock.
func (q *QMIClient) Close() error {
	var err error
	if q.fd >= 0 {
		err = unix.Close(q.fd)
		q.fd = -1
	}
	if q.lockFD != nil {
		_ = syscall.Flock(int(q.lockFD.Fd()), syscall.LOCK_UN)
		_ = q.lockFD.Close()
		q.lockFD = nil
	}
	return err
}

// Services returns the discovered QRTR services (cached after first lookup).
func (q *QMIClient) Services() ([]QRTRService, error) {
	if len(q.services) > 0 {
		return q.services, nil
	}
	svcs, err := listServices()
	if err != nil {
		return nil, err
	}
	q.services = svcs
	return svcs, nil
}

func (q *QMIClient) findEndpoint(service uint32) (QRTRService, error) {
	wantPort := uint32(0)
	if v := os.Getenv("QMI_SVC_PORT"); v != "" {
		fmt.Sscanf(v, "%d", &wantPort)
	}
	svcs, err := q.Services()
	if err != nil {
		return QRTRService{}, err
	}
	for _, s := range svcs {
		if s.Service == service && (wantPort == 0 || s.Port == wantPort) {
			return s, nil
		}
	}
	// Refresh once in case modem services came up after initial lookup.
	q.services = nil
	svcs, err = q.Services()
	if err != nil {
		return QRTRService{}, err
	}
	for _, s := range svcs {
		if s.Service == service {
			return s, nil
		}
	}
	return QRTRService{}, fmt.Errorf("QRTR service %d (%s) not found", service, qmiServiceName(service))
}

// Call sends one QMI request to service/msgID and returns the response TLVs.
// If TLV 0x02 reports a QMI error, both the parsed TLVs and the *QMIError are returned
// so callers can inspect error-detail TLVs (such as remaining retries or call end reason).
func (q *QMIClient) Call(service uint32, msgID uint16, tlvs []TLV) ([]TLV, error) {
	if err := q.Connect(); err != nil {
		return nil, err
	}
	ep, err := q.findEndpoint(service)
	if err != nil {
		return nil, err
	}

	txnID := uint16(atomic.AddUint32(&q.txnID, 1))
	if txnID == 0 {
		txnID = uint16(atomic.AddUint32(&q.txnID, 1))
	}
	req := BuildQMIRequest(txnID, msgID, tlvs)
	dst := encodeSockaddrQRTR(ep.Node, ep.Port)

	slog.Debug("[QMI] >", "svc", ep.Name, "msgid", fmt.Sprintf("0x%04x", msgID), "txn", txnID, "len", len(req))
	if err := qrtrSendTo(q.fd, dst, req); err != nil {
		return nil, fmt.Errorf("send %s 0x%04x: %w", ep.Name, msgID, err)
	}

	deadline := time.Now().Add(q.timeout)
	buf := make([]byte, 8192)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, fmt.Errorf("timeout waiting for %s 0x%04x (txn=%d)", ep.Name, msgID, txnID)
		}
		ready, err := qrtrPoll(q.fd, rem)
		if err != nil {
			return nil, fmt.Errorf("poll %s 0x%04x: %w", ep.Name, msgID, err)
		}
		if !ready {
			return nil, fmt.Errorf("timeout waiting for %s 0x%04x (txn=%d)", ep.Name, msgID, txnID)
		}
		n, from, err := qrtrRecvFrom(q.fd, buf)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
				continue
			}
			return nil, fmt.Errorf("recv %s 0x%04x: %w", ep.Name, msgID, err)
		}
		_, fromNode, fromPort := decodeSockaddrQRTR(from)
		if fromPort == qrtrPortControl || fromNode != ep.Node || fromPort != ep.Port {
			continue
		}
		flags, rTxn, rMsg, respTLVs, err := ParseQMIResponse(buf[:n])
		if err != nil {
			slog.Debug("[QMI] ignore malformed packet", "err", err)
			continue
		}
		if flags != qmiFlagResponse || rTxn != txnID || rMsg != msgID {
			continue
		}
		slog.Debug("[QMI] <", "svc", ep.Name, "msgid", fmt.Sprintf("0x%04x", msgID), "txn", txnID, "tlvs", len(respTLVs))
		if qerr := CheckQMIResult(respTLVs); qerr != nil {
			return respTLVs, qerr
		}
		return respTLVs, nil
	}
}
