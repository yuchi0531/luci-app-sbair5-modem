// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/apdu"
)

// QMIUIMChannel implements apdu.SmartCardChannel over QMI UIM via QRTR.
//
// Uses:
//   - QMI_UIM_OPEN_LOGICAL_CHANNEL (0x0042) with FCI / raw AID / empty AID + SELECT
//   - QMI_UIM_LOGICAL_CHANNEL (0x003f) for CloseLogicalChannel (and open fallback)
//   - QMI_UIM_SEND_APDU (0x003b) for Transmit and MANAGE CHANNEL fallback
const (
	qmiUIMSendAPDU           uint16 = 0x003b
	qmiUIMLogicalChannel     uint16 = 0x003f
	qmiUIMOpenLogicalChannel uint16 = 0x0042
)

var _ apdu.SmartCardChannel = (*QMIUIMChannel)(nil)

type qmiCaller interface {
	Connect() error
	Close() error
	Call(service uint32, msgID uint16, tlvs []TLV) ([]TLV, error)
}

// QMIUIMChannel wraps a QMIClient as an apdu.SmartCardChannel for euicc-go/lpa.
type QMIUIMChannel struct {
	qmi           qmiCaller
	slot          uint8
	channel       byte
	ownsQMI       bool
	manageOpened  map[byte]bool
}

// NewQMIUIMChannel creates a channel targeting the given UIM slot (defaults to 1).
func NewQMIUIMChannel(qmi qmiCaller, slot uint8) *QMIUIMChannel {
	if slot == 0 {
		slot = 1
	}
	return &QMIUIMChannel{qmi: qmi, slot: slot}
}

// Connect ensures the underlying QMI transport is open and locked.
func (c *QMIUIMChannel) Connect() error {
	if c.qmi == nil {
		c.qmi = NewQMIClient()
		c.ownsQMI = true
	}
	return c.qmi.Connect()
}

// Disconnect releases the QMI transport only if owned by this channel.
func (c *QMIUIMChannel) Disconnect() error {
	if c.ownsQMI && c.qmi != nil {
		return c.qmi.Close()
	}
	return nil
}

func buildOpenLogicalChannelTLVs(slot uint8, aid []byte) []TLV {
	val := make([]byte, 1+len(aid))
	val[0] = byte(len(aid))
	copy(val[1:], aid)
	return []TLV{
		{Type: 0x01, Value: []byte{slot}},
		{Type: 0x10, Value: val},
	}
}

func buildCloseLogicalChannelTLVs(slot uint8, ch byte) []TLV {
	return []TLV{
		{Type: 0x01, Value: []byte{slot}},
		{Type: 0x11, Value: []byte{ch}},
	}
}

func buildSendAPDUTLVs(slot uint8, ch byte, command []byte) []TLV {
	apduVal := make([]byte, 2+len(command))
	binary.LittleEndian.PutUint16(apduVal[0:2], uint16(len(command)))
	copy(apduVal[2:], command)
	tlvs := []TLV{
		{Type: 0x01, Value: []byte{slot}},
		{Type: 0x02, Value: apduVal},
	}
	if ch != 0 {
		tlvs = append(tlvs, TLV{Type: 0x10, Value: []byte{ch}})
	}
	return tlvs
}

func parseSendAPDUResponse(tlvs []TLV) ([]byte, error) {
	v, ok := FindTLV(tlvs, 0x10)
	if !ok || len(v) < 2 {
		return nil, fmt.Errorf("QMI_UIM_SEND_APDU: missing TLV 0x10 APDU response")
	}
	n := int(binary.LittleEndian.Uint16(v[0:2]))
	if n < 2 || 2+n > len(v) {
		return nil, fmt.Errorf("QMI_UIM_SEND_APDU: invalid APDU response length %d (have %d)", n, len(v)-2)
	}
	out := make([]byte, n)
	copy(out, v[2:2+n])
	return out, nil
}

func formatQMICardError(prefix string, tlvs []TLV, err error) error {
	if sw, ok := FindTLV(tlvs, 0x11); ok && len(sw) >= 2 {
		return fmt.Errorf("%s: %w (SW=%02X%02X)", prefix, err, sw[0], sw[1])
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func extractChannelID(tlvs []TLV) (byte, error) {
	v, ok := FindTLV(tlvs, 0x10)
	if !ok || len(v) < 1 {
		return 0, fmt.Errorf("missing TLV 0x10 channel_id")
	}
	return v[0], nil
}

func (c *QMIUIMChannel) selectAIDOnChannel(ch byte, aid []byte) error {
	prev := c.channel
	c.channel = ch
	sel := make([]byte, 5+len(aid))
	sel[0] = channelBasicCLA(ch)
	sel[1] = 0xA4
	sel[2] = 0x04
	sel[3] = 0x00
	sel[4] = byte(len(aid))
	copy(sel[5:], aid)

	resp, err := c.Transmit(sel)
	if err != nil {
		c.channel = prev
		return err
	}
	if len(resp) < 2 {
		c.channel = prev
		return fmt.Errorf("short SELECT response (%d bytes)", len(resp))
	}
	sw1, sw2 := resp[len(resp)-2], resp[len(resp)-1]
	if sw1 != 0x90 || sw2 != 0x00 {
		c.channel = prev
		return fmt.Errorf("SELECT SW=%02X%02X", sw1, sw2)
	}
	return nil
}

func (c *QMIUIMChannel) openManageChannel(aid []byte) (byte, error) {
	resp, err := c.exchangeOn(0, []byte{0x00, 0x70, 0x00, 0x00, 0x01})
	if err != nil {
		return 0, fmt.Errorf("MANAGE CHANNEL open: %w", err)
	}
	if len(resp) < 3 {
		return 0, fmt.Errorf("MANAGE CHANNEL open: short reply (%d bytes)", len(resp))
	}
	sw1, sw2 := resp[len(resp)-2], resp[len(resp)-1]
	if sw1 != 0x90 || sw2 != 0x00 {
		return 0, fmt.Errorf("MANAGE CHANNEL open: SW=%02X%02X", sw1, sw2)
	}
	ch := resp[0]
	if ch == 0 {
		return 0, fmt.Errorf("MANAGE CHANNEL open: invalid channel 0")
	}
	if c.manageOpened == nil {
		c.manageOpened = map[byte]bool{}
	}
	c.manageOpened[ch] = true
	if err := c.selectAIDOnChannel(ch, aid); err != nil {
		_ = c.CloseLogicalChannel(ch)
		return 0, err
	}
	return ch, nil
}

// OpenLogicalChannel opens a logical channel to aid using four strategies in order:
//   - A: 0x0042 with TLV 0x01=slot, TLV 0x10=1Blen+AID, TLV 0x11=0x00 (FCP)
//   - B: 0x0042 with TLV 0x01=slot, TLV 0x10=raw AID, TLV 0x11=0x00
//   - C: 0x0042 with TLV 0x01=slot only (empty AID) + SELECT by AID via 0x003b
//   - D: 0x003b (channel=0 omitted) MANAGE CHANNEL open + SELECT by AID
// Falls back to legacy 0x003f if 0x0042 is unsupported.
func (c *QMIUIMChannel) OpenLogicalChannel(aid []byte) (byte, error) {
	var errs []string

	// Method A: 0x0042 with 1Blen+AID and FCI=0x00
	tlvsA := append(buildOpenLogicalChannelTLVs(c.slot, aid), TLV{Type: 0x11, Value: []byte{0x00}})
	if resp, err := c.qmi.Call(QMIServiceUIM, qmiUIMOpenLogicalChannel, tlvsA); err == nil {
		if ch, cerr := extractChannelID(resp); cerr == nil {
			c.channel = ch
			return ch, nil
		} else {
			errs = append(errs, "A(0x0042+len+FCP): "+cerr.Error())
		}
	} else {
		errs = append(errs, formatQMICardError("A(0x0042+len+FCP)", resp, err).Error())
	}

	// Method B: 0x0042 with raw AID (no length prefix) and FCI=0x00
	tlvsB := []TLV{
		{Type: 0x01, Value: []byte{c.slot}},
		{Type: 0x10, Value: append([]byte(nil), aid...)},
		{Type: 0x11, Value: []byte{0x00}},
	}
	if resp, err := c.qmi.Call(QMIServiceUIM, qmiUIMOpenLogicalChannel, tlvsB); err == nil {
		if ch, cerr := extractChannelID(resp); cerr == nil {
			c.channel = ch
			return ch, nil
		} else {
			errs = append(errs, "B(0x0042+raw+FCP): "+cerr.Error())
		}
	} else {
		errs = append(errs, formatQMICardError("B(0x0042+raw+FCP)", resp, err).Error())
	}

	// Method C: 0x0042 with slot only (empty AID) -> SELECT by AID via 0x003b
	tlvsC := []TLV{{Type: 0x01, Value: []byte{c.slot}}}
	if resp, err := c.qmi.Call(QMIServiceUIM, qmiUIMOpenLogicalChannel, tlvsC); err == nil {
		if ch, cerr := extractChannelID(resp); cerr == nil {
			if serr := c.selectAIDOnChannel(ch, aid); serr == nil {
				return ch, nil
			} else {
				_ = c.CloseLogicalChannel(ch)
				errs = append(errs, fmt.Sprintf("C(0x0042+empty+SELECT): %v", serr))
			}
		} else {
			errs = append(errs, "C(0x0042+empty): "+cerr.Error())
		}
	} else {
		errs = append(errs, formatQMICardError("C(0x0042+empty)", resp, err).Error())
	}

	// Method D: 0x003b (channel=0 omitted) MANAGE CHANNEL open + SELECT by AID
	if ch, err := c.openManageChannel(aid); err == nil {
		return ch, nil
	} else {
		errs = append(errs, fmt.Sprintf("D(0x003b+MANAGE): %v", err))
	}

	// Legacy 0x003f fallback
	if resp, err := c.qmi.Call(QMIServiceUIM, qmiUIMLogicalChannel, buildOpenLogicalChannelTLVs(c.slot, aid)); err == nil {
		if ch, cerr := extractChannelID(resp); cerr == nil {
			c.channel = ch
			return ch, nil
		} else {
			errs = append(errs, "E(0x003f): "+cerr.Error())
		}
	} else {
		errs = append(errs, formatQMICardError("E(0x003f)", resp, err).Error())
	}

	return 0, fmt.Errorf("open logical channel failed: %s", strings.Join(errs, "; "))
}

// CloseLogicalChannel closes channel ch via QMI_UIM_LOGICAL_CHANNEL (0x003f),
// falling back to MANAGE CHANNEL close if opened via raw APDU.
func (c *QMIUIMChannel) CloseLogicalChannel(ch byte) error {
	if c.manageOpened != nil && c.manageOpened[ch] {
		delete(c.manageOpened, ch)
		if _, err := c.exchangeOn(0, []byte{0x00, 0x70, 0x80, ch, 0x00}); err == nil {
			return nil
		}
	}
	_, err := c.qmi.Call(QMIServiceUIM, qmiUIMLogicalChannel, buildCloseLogicalChannelTLVs(c.slot, ch))
	return err
}

// CloseAllChannels reclaims logical channels 1..5 leaked by interrupted sessions.
func (c *QMIUIMChannel) CloseAllChannels() {
	for ch := byte(1); ch <= 5; ch++ {
		_ = c.CloseLogicalChannel(ch)
	}
}

func channelBasicCLA(ch byte) byte {
	if ch < 4 {
		return ch & 0x03
	}
	return 0x40 | ((ch - 4) & 0x0f)
}

// Transmit sends an APDU command, handling 61xx GET RESPONSE chaining,
// 6Cxx wrong-Le retries, and 91xx -> 9000 proactive-command normalisation.
func (c *QMIUIMChannel) Transmit(command []byte) ([]byte, error) {
	var data []byte
	for {
		b, err := c.exchange(command)
		if err != nil {
			return nil, err
		}
		sw1, sw2 := b[len(b)-2], b[len(b)-1]
		data = append(data, b[:len(b)-2]...)

		switch {
		case sw1 == 0x61:
			command = []byte{channelBasicCLA(c.channel), 0xC0, 0x00, 0x00, sw2}
		case sw1 == 0x6C:
			next := make([]byte, len(command))
			copy(next, command)
			next[len(next)-1] = sw2
			command = next
			data = data[:0]
		case sw1 == 0x91:
			return append(data, 0x90, 0x00), nil
		default:
			return append(data, sw1, sw2), nil
		}
	}
}

func (c *QMIUIMChannel) exchange(command []byte) ([]byte, error) {
	return c.exchangeOn(c.channel, command)
}

func (c *QMIUIMChannel) exchangeOn(ch byte, command []byte) ([]byte, error) {
	tlvs := buildSendAPDUTLVs(c.slot, ch, command)
	resp, err := c.qmi.Call(QMIServiceUIM, qmiUIMSendAPDU, tlvs)
	if err != nil {
		// Retry once with optional TLV 0x11 (procedure_bytes=0x00) in case modem requires it.
		tlvsWithProc := append(append([]TLV{}, tlvs...), TLV{Type: 0x11, Value: []byte{0x00}})
		if resp2, err2 := c.qmi.Call(QMIServiceUIM, qmiUIMSendAPDU, tlvsWithProc); err2 == nil {
			return parseSendAPDUResponse(resp2)
		}
		return nil, formatQMICardError("send APDU (0x003b)", resp, err)
	}
	return parseSendAPDUResponse(resp)
}
