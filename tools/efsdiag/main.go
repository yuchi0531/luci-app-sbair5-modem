// SPDX-License-Identifier: MIT
// efs: minimal Qualcomm DIAG EFS2 client (list/read/write) for the SDX55 Linux.
// Speaks DIAG_SUBSYS_CMD_F (0x4B) + DIAG_SUBSYS_FS (19) over /dev/diag with
// QCDM HDLC framing.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"time"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

const (
	diagSubsysCmdF = 0x4B
	subsysFS       = 19

	efsHello   = 0
	efsOpen    = 2
	efsClose   = 3
	efsRead    = 4
	efsWrite   = 5
	efsUnlink  = 8
	efsMkdir   = 9
	efsOpendir = 11
	efsReaddir = 12
	efsClosedir = 13
	efsStat    = 15
	efsFsImageOpen  = 54
	efsFsImageRead  = 55
	efsFsImageClose = 56
	efsPut = 38
	efsGet = 39
	efsSyncNoWait = 48
	nvWrite = 0x27
)

func crc16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	return crc ^ 0xFFFF
}

func hdlcEncode(payload []byte) []byte {
	body := make([]byte, len(payload)+2)
	copy(body, payload)
	binary.LittleEndian.PutUint16(body[len(payload):], crc16(payload))
	out := []byte{0x7e}
	for _, b := range body {
		if b == 0x7e || b == 0x7d {
			out = append(out, 0x7d, b^0x20)
		} else {
			out = append(out, b)
		}
	}
	return append(out, 0x7e)
}

func hdlcDecode(frame []byte) []byte {
	var out []byte
	esc := false
	for _, b := range frame {
		if b == 0x7e {
			continue
		}
		if esc {
			out = append(out, b^0x20)
			esc = false
			continue
		}
		if b == 0x7d {
			esc = true
			continue
		}
		out = append(out, b)
	}
	if len(out) < 2 {
		return nil
	}
	return out[:len(out)-2]
}

type diag struct {
	f *os.File
}

func (d *diag) request(payload []byte, timeout time.Duration) ([]byte, error) {
	frame := payload
	if os.Getenv("DIAG_RAW") == "" {
		frame = hdlcEncode(payload)
	}
	if _, err := d.f.Write(frame); err != nil {
		return nil, err
	}
	if os.Getenv("DIAG_RAW") != "" {
		// raw mode: read a single response packet
		buf := make([]byte, 8192)
		d.f.SetReadDeadline(time.Now().Add(timeout))
		n, err := d.f.Read(buf)
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 8192)
	var rxbuf []byte
	for time.Now().Before(deadline) {
		d.f.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := d.f.Read(buf)
		if n > 0 {
			for _, b := range buf[:n] {
				if b == 0x7e {
					if len(rxbuf) > 0 {
						if dec := hdlcDecode(rxbuf); len(dec) > 0 {
							if os.Getenv("DIAG_DEBUG") != "" {
								fmt.Fprintf(os.Stderr, "raw=% x dec=% x\n", rxbuf, dec)
							}
							return dec, nil
						}
						rxbuf = rxbuf[:0]
					}
					continue
				}
				rxbuf = append(rxbuf, b)
				if len(rxbuf) > 4000 {
					rxbuf = rxbuf[:0]
				}
			}
		}
		if err != nil && !os.IsTimeout(err) {
			// keep going: a reset deadline returns os.ErrDeadlineExceeded too
		}
	}
	return nil, fmt.Errorf("timeout")
}

func frameMatches(resp []byte, cmd uint16) ([]byte, bool) {
	for i := 0; i+4 <= len(resp); i++ {
		if resp[i] == diagSubsysCmdF {
			got := binary.LittleEndian.Uint16(resp[i+2 : i+4])
			if got == cmd {
				return resp[i+4:], true
			}
		}
		if i+3 <= len(resp) {
			got := binary.LittleEndian.Uint16(resp[i+1 : i+3])
			if got == cmd {
				return resp[i+3:], true
			}
		}
	}
	return nil, false
}

// readFrame reads exactly one complete HDLC frame (or returns timeout).
func (d *diag) readFrame(timeout time.Duration) ([]byte, error) {
	buf := make([]byte, 8192)
	var rxbuf []byte
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		d.f.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := d.f.Read(buf)
		if n > 0 {
			for _, b := range buf[:n] {
				if b == 0x7e {
					if len(rxbuf) > 0 {
						if dec := hdlcDecode(rxbuf); len(dec) > 0 {
							return dec, nil
						}
						rxbuf = rxbuf[:0]
					}
					continue
				}
				rxbuf = append(rxbuf, b)
				if len(rxbuf) > 4000 {
					rxbuf = rxbuf[:0]
				}
			}
		}
		if err != nil && !os.IsTimeout(err) {
			continue
		}
	}
	return nil, fmt.Errorf("timeout")
}

func (d *diag) efsCmd(cmd uint16, args []byte, timeout time.Duration) ([]byte, error) {
	sys := byte(subsysFS)
	if v := os.Getenv("EFS_SUBSYS"); v != "" {
		fmt.Sscanf(v, "%d", &sys)
	}
	p := []byte{diagSubsysCmdF, sys, 0, 0}
	binary.LittleEndian.PutUint16(p[2:], cmd)
	p = append(p, args...)
	if _, err := d.f.Write(hdlcEncode(p)); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	last := []byte(nil)
	for time.Now().Before(deadline) {
		sub := 500 * time.Millisecond
		if rem := time.Until(deadline); rem < sub {
			sub = rem
		}
		resp, err := d.readFrame(sub)
		if err != nil {
			continue
		}
		last = resp
		if body, ok := frameMatches(resp, cmd); ok {
			return body, nil
		}
	}
	if len(last) > 0 {
		return nil, fmt.Errorf("bad response: % x", last[:min(len(last), 16)])
	}
	return nil, fmt.Errorf("timeout")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func paths(p string) []byte {
	b := []byte(p)
	return append(b, 0)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func main() {
	if len(os.Args) < 3 {
		fmt.Println("usage: efs <ls|cat|put|rm|stat> <path> [local]")
		os.Exit(2)
	}
	dev := "/dev/diag"
	if v := os.Getenv("DIAG_DEV"); v != "" {
		dev = v
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	must(err)
	defer f.Close()
	d := &diag{f: f}

	// diag handshake: disable logging/echo so responses are not echoed back
	if _, err := d.request([]byte{0x07, 0, 0, 0, 0, 0, 0, 0}, 1500*time.Millisecond); err != nil {
		fmt.Fprintln(os.Stderr, "handshake:", err)
	}
	time.Sleep(200 * time.Millisecond)
	d.f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	discard := make([]byte, 4096)
	for {
		if _, err := d.f.Read(discard); err != nil {
			break
		}
	}
	// optional SPC unlock before EFS operations (same diag session)
	if spc := os.Getenv("EFS_SPC"); spc != "" {
		payload := append([]byte{0x41}, []byte(spc)...)
		resp, err := d.request(payload, 1500*time.Millisecond)
		if err != nil {
			fmt.Fprintln(os.Stderr, "spc:", err)
		} else {
			fmt.Fprintf(os.Stderr, "spc resp: % x\n", resp)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// EFS2 HELLO resets this diag client's EFS state (closes leaked dir fds)
	if _, err := d.efsCmd(efsHello, nil, 2*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "hello:", err)
	}

	op, path := os.Args[1], os.Args[2]
	if op == "peek" {
		var addr uint32
		fmt.Sscanf(path, "%x", &addr)
		n := uint16(16)
		if len(os.Args) > 3 {
			fmt.Sscanf(os.Args[3], "%x", &n)
		}
		req := []byte{0x02, byte(addr), byte(addr >> 8), byte(addr >> 16), byte(addr >> 24), byte(n), byte(n >> 8)}
		resp, err := d.request(req, 2*time.Second)
		if err != nil {
			fmt.Println("peek err:", err)
			return
		}
		fmt.Printf("peek: % x\n", resp)
		return
	}
	if op == "nvwrite" {
		var item uint16
		fmt.Sscanf(path, "%x", &item)
		data := make([]byte, 128)
		if len(os.Args) > 3 {
			var hexs string
			fmt.Sscanf(os.Args[3], "%s", &hexs)
			for i := 0; i+1 < len(hexs) && i/2 < 128; i += 2 {
				var v byte
				fmt.Sscanf(hexs[i:i+2], "%02x", &v)
				data[i/2] = v
			}
		}
		cmd := make([]byte, 2+len(data)+2)
		binary.LittleEndian.PutUint16(cmd[0:2], item)
		copy(cmd[2:], data)
		resp, err := d.request(append([]byte{nvWrite}, cmd...), 2*time.Second)
		if err != nil {
			fmt.Println("nvwrite err:", err)
			return
		}
		fmt.Printf("nvwrite: % x\n", resp)
		return
	}
	if op == "getitem" {
		resp, err := d.efsCmd(efsGet, paths(path), 5*time.Second)
		if err != nil {
			fmt.Println("getitem err:", err)
			return
		}
		if len(resp) < 8 {
			fmt.Printf("short getitem resp: % x\n", resp)
			return
		}
		dlen := int32(binary.LittleEndian.Uint32(resp[0:4]))
		errno := int32(binary.LittleEndian.Uint32(resp[4:8]))
		if errno != 0 {
			fmt.Printf("getitem errno %d\n", errno)
			return
		}
		data := resp[8:]
		if int(dlen) <= len(data) {
			data = data[:dlen]
		}
		os.Stdout.Write(data)
		fmt.Fprintf(os.Stderr, "\ngetitem: %d bytes\n", len(data))
		return
	}
	if op == "putitem" {
		if len(os.Args) < 4 {
			fmt.Println("usage: putitem <local> <remote>")
			return
		}
		data, err := os.ReadFile(path)
		must(err)
		remote := os.Args[3]
		flags := int32(0)
		mode := int16(0o644)
		cmd := make([]byte, 10)
		binary.LittleEndian.PutUint16(cmd[0:2], uint16(len(data)))
		binary.LittleEndian.PutUint32(cmd[4:8], uint32(flags))
		binary.LittleEndian.PutUint16(cmd[8:10], uint16(mode))
		cmd = append(cmd, data...)
		cmd = append(cmd, paths(remote)...)
		resp, err := d.efsCmd(efsPut, cmd, 5*time.Second)
		if err != nil {
			fmt.Println("putitem err:", err)
			return
		}
		fmt.Printf("putitem resp: % x\n", resp)
		return
	}
	if op == "fsimage" {
		// usage: fsimage <efs-path> <local-out>
		outPath := "/tmp/fsimage.tar"
		if len(os.Args) > 3 {
			outPath = os.Args[3]
		}
		opArgs := []byte{0, 0, 0} // seq=0, imageType=0 (TAR)
		args := append(opArgs, paths(path)...)
		resp, err := d.efsCmd(efsFsImageOpen, args, 15*time.Second)
		if err != nil {
			fmt.Println("open err:", err)
			return
		}
		fmt.Printf("open resp: % x\n", resp)
		if len(resp) < 10 {
			fmt.Println("short open resp")
			return
		}
		handle := binary.LittleEndian.Uint32(resp[2:6])
		errno := int32(binary.LittleEndian.Uint32(resp[6:10]))
		if errno != 0 {
			fmt.Printf("open errno %d\n", errno)
			return
		}
		f, err := os.Create(outPath)
		if err != nil {
			fmt.Println("create:", err)
			return
		}
		defer f.Close()
		var seq uint16
		var total int64
		for {
			rd := make([]byte, 6)
			binary.LittleEndian.PutUint32(rd[0:4], handle)
			binary.LittleEndian.PutUint16(rd[4:6], seq)
			r, err := d.efsCmd(efsFsImageRead, rd, 15*time.Second)
			if err != nil {
				fmt.Println("read err:", err)
				break
			}
			if seq == 0 {
				fmt.Printf("read0 resp: % x\n", r[:min(len(r), 32)])
			}
			if len(r) < 8 {
				fmt.Println("short read resp")
				break
			}
			// layout guess: [seq u16][len u16][errno i32][data...]
			rerrno := int32(binary.LittleEndian.Uint32(r[4:8]))
			data := r[8:]
			if rerrno != 0 {
				fmt.Printf("read errno %d\n", rerrno)
				break
			}
			if len(data) > 0 {
				f.Write(data)
				total += int64(len(data))
			}
			seq++
			// end condition: empty data
			if len(data) == 0 {
				break
			}
		}
		cl := make([]byte, 4)
		binary.LittleEndian.PutUint32(cl, handle)
		_, _ = d.efsCmd(efsFsImageClose, cl, 3*time.Second)
		fmt.Printf("wrote %d bytes to %s\n", total, outPath)
		return
	}
	if op == "raw" {
		var b []byte
		for i := 0; i+1 < len(path); i += 2 {
			var v byte
			fmt.Sscanf(path[i:i+2], "%02x", &v)
			b = append(b, v)
		}
		_ = d.f.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
		d.f.Write(hdlcEncode(b))
		buf := make([]byte, 16384)
		var acc []byte
		for i := 0; i < 4; i++ {
			n, err := d.f.Read(buf)
			if n > 0 { acc = append(acc, buf[:n]...) }
			if err != nil { break }
		}
		fmt.Printf("rx=% x\n", acc)
		return
	}
	switch op {
	case "ls":
		args := make([]byte, 0, len(path)+1)
		args = append(args, paths(path)...)
		resp, err := d.efsCmd(efsOpendir, args, 5*time.Second)
		must(err)
		if len(resp) < 8 {
			fmt.Printf("short opendir resp: % x\n", resp); return
		}
		fd := binary.LittleEndian.Uint32(resp[0:4])
		if e := int32(binary.LittleEndian.Uint32(resp[4:8])); e != 0 {
			fmt.Printf("opendir errno %d\n", e); return
		}
		seq := uint32(1)
		for {
			a := make([]byte, 8)
			binary.LittleEndian.PutUint32(a[0:4], fd)
			binary.LittleEndian.PutUint32(a[4:8], seq)
			r, err := d.efsCmd(efsReaddir, a, 5*time.Second)
			if err != nil {
				fmt.Println("readdir:", err); break
			}
			if len(r) < 36 {
				break
			}
			errno := int32(binary.LittleEndian.Uint32(r[8:12]))
			typ := int32(binary.LittleEndian.Uint32(r[12:16]))
			size := int32(binary.LittleEndian.Uint32(r[20:24]))
			name := r[36:]
			name = name[:len(name)-1]
			if errno != 0 {
				break
			}
			if len(name) == 0 {
				break
			}
			fmt.Printf("%-40s type=%d size=%d\n", string(name), typ, size)
			seq++
		}
		c := make([]byte, 4)
		binary.LittleEndian.PutUint32(c, fd)
		_, _ = d.efsCmd(efsClosedir, c, 2*time.Second)

	case "nvscan":
		var from, to uint16
		fmt.Sscanf(os.Args[2], "%x", &from)
		if len(os.Args) > 3 {
			fmt.Sscanf(os.Args[3], "%x", &to)
		} else {
			to = from + 0xff
		}
		for it := from; it <= to; it++ {
			req := []byte{0x26, byte(it), byte(it >> 8)}
			resp, err := d.request(req, 400*time.Millisecond)
			if err != nil || len(resp) < 5 {
				continue
			}
			data := resp[3:]
			// skip the fixed "placeholder" payload the modem returns for unprovisioned items
			if len(data) == 0 {
				continue
			}
			allFF, allZero := true, true
			for _, b := range data {
				if b != 0xff {
					allFF = false
				}
				if b != 0x00 {
					allZero = false
				}
			}
			if allFF || allZero {
				continue
			}
			fmt.Printf("%04x % x\n", it, data)
		}
		return

	case "reset":
		for fd := uint32(0); fd < 64; fd++ {
			c := make([]byte, 4)
			binary.LittleEndian.PutUint32(c, fd)
			_, _ = d.efsCmd(efsClosedir, c, 500*time.Millisecond)
		}
		fmt.Println("closedir sweep done")

	case "nv":
		var item uint16
		fmt.Sscanf(path, "%x", &item)
		req := []byte{0x26, byte(item), byte(item >> 8)}
		resp, err := d.request(req, 3*time.Second)
		if err != nil {
			fmt.Println("nv err:", err)
			return
		}
		fmt.Printf("nv %04x: % x\n", item, resp)

	case "walk":
		filter := ""
		if len(os.Args) > 3 {
			filter = os.Args[3]
		}
		var walk func(dir string, depth int)
		walk = func(dir string, depth int) {
			args := append([]byte{}, paths(dir)...)
			resp, err := d.efsCmd(efsOpendir, args, 5*time.Second)
			if err != nil || len(resp) < 8 {
				return
			}
			fd := binary.LittleEndian.Uint32(resp[0:4])
			closeDir := func() {
				c := make([]byte, 4)
				binary.LittleEndian.PutUint32(c, fd)
				_, _ = d.efsCmd(efsClosedir, c, 2*time.Second)
			}
			if e := int32(binary.LittleEndian.Uint32(resp[4:8])); e != 0 {
				return
			}
			seq := uint32(1)
			for {
				a := make([]byte, 8)
				binary.LittleEndian.PutUint32(a[0:4], fd)
				binary.LittleEndian.PutUint32(a[4:8], seq)
				r, err := d.efsCmd(efsReaddir, a, 5*time.Second)
				if err != nil || len(r) < 36 {
					break
				}
				errno := int32(binary.LittleEndian.Uint32(r[8:12]))
				typ := int32(binary.LittleEndian.Uint32(r[12:16]))
				size := int32(binary.LittleEndian.Uint32(r[20:24]))
				name := r[36:]
				name = name[:len(name)-1]
				if errno != 0 || len(name) == 0 {
					break
				}
				full := dir + "/" + string(name)
				if filter == "" || contains(strings.ToLower(full), filter) {
					fmt.Printf("%-72s type=%d size=%d\n", full, typ, size)
				}
				if typ == 1 && depth > 1 && string(name) != "." && string(name) != ".." {
					walk(full, depth-1)
				}
				seq++
			}
			closeDir()
		}
		walk(path, 4)

	case "cat":
		flags := uint32(0)
		if v := os.Getenv("EFS_FLAGS"); v != "" {
			fmt.Sscanf(v, "%x", &flags)
		}
		a := make([]byte, 8)
		binary.LittleEndian.PutUint32(a[0:4], flags)
		binary.LittleEndian.PutUint32(a[4:8], 0)
		args := append(a, paths(path)...)
		resp, err := d.efsCmd(efsOpen, args, 5*time.Second)
		must(err)
		if len(resp) < 8 {
			fmt.Println("short open resp"); return
		}
		fd := binary.LittleEndian.Uint32(resp[0:4])
		if e := int32(binary.LittleEndian.Uint32(resp[4:8])); e != 0 {
			fmt.Printf("open errno %d\n", e); return
		}
		var off uint32
		out := os.Stdout
		for {
			a := make([]byte, 12)
			binary.LittleEndian.PutUint32(a[0:4], fd)
			binary.LittleEndian.PutUint32(a[4:8], 1024)
			binary.LittleEndian.PutUint32(a[8:12], off)
			r, err := d.efsCmd(efsRead, a, 5*time.Second)
			if err != nil {
				fmt.Fprintln(os.Stderr, "read:", err); break
			}
			if len(r) < 20 {
				break
			}
			nread := int32(binary.LittleEndian.Uint32(r[8:12]))
			errno := int32(binary.LittleEndian.Uint32(r[12:16]))
			data := r[16:]
			if errno != 0 {
				fmt.Fprintf(os.Stderr, "read errno %d\n", errno); break
			}
			out.Write(data)
			if int(nread) < 1024 || len(data) < 1024 {
				break
			}
			off += uint32(nread)
		}
		c := make([]byte, 4)
		binary.LittleEndian.PutUint32(c, fd)
		_, _ = d.efsCmd(efsClose, c, 2*time.Second)

	case "put":
		if len(os.Args) < 4 {
			fmt.Println("usage: efs put <local> <remote>")
			os.Exit(2)
		}
		data, err := os.ReadFile(path)
		must(err)
		remote := os.Args[3]
		a := make([]byte, 8)
		binary.LittleEndian.PutUint32(a[0:4], 0x241) // O_WRONLY|O_CREAT|O_TRUNC
		binary.LittleEndian.PutUint32(a[4:8], 0644)
		args := append(a, paths(remote)...)
		resp, err := d.efsCmd(efsOpen, args, 5*time.Second)
		must(err)
		if len(resp) < 8 {
			fmt.Println("short open resp"); return
		}
		fd := binary.LittleEndian.Uint32(resp[0:4])
		if e := int32(binary.LittleEndian.Uint32(resp[4:8])); e != 0 {
			fmt.Printf("open errno %d\n", e); return
		}
		var off uint32
		for off < uint32(len(data)) {
			chunk := data[off:]
			if len(chunk) > 1024 {
				chunk = chunk[:1024]
			}
			a := make([]byte, 8, 8+len(chunk))
			binary.LittleEndian.PutUint32(a[0:4], fd)
			binary.LittleEndian.PutUint32(a[4:8], off)
			a = append(a, chunk...)
			r, err := d.efsCmd(efsWrite, a, 5*time.Second)
			if err != nil {
				fmt.Fprintln(os.Stderr, "write:", err); break
			}
			if len(r) < 16 {
				break
			}
			nw := int32(binary.LittleEndian.Uint32(r[8:12]))
			if nw <= 0 {
				fmt.Fprintf(os.Stderr, "write nw=%d\n", nw)
				break
			}
			off += uint32(nw)
		}
		c := make([]byte, 4)
		binary.LittleEndian.PutUint32(c, fd)
		_, _ = d.efsCmd(efsClose, c, 2*time.Second)
		fmt.Printf("wrote %d bytes to %s\n", off, remote)

	case "rm":
		_, err := d.efsCmd(efsUnlink, paths(path), 5*time.Second)
		must(err)
		fmt.Println("removed", path)

	case "stat":
		resp, err := d.efsCmd(efsStat, paths(path), 5*time.Second)
		must(err)
		fmt.Printf("stat raw: % x\n", resp)
	default:
		fmt.Println("unknown op")
	}
}
