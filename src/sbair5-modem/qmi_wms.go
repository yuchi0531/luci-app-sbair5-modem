// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// QMI WMS service (0x05) and JSON SMS persistence (/etc/sbair5/sms.json).

const (
	qmiWMSRawRead      uint16 = 0x0022
	qmiWMSDelete       uint16 = 0x0024
	qmiWMSListMessages uint16 = 0x0031

	wmsStorageUIM uint8 = 0x00
	wmsStorageNV  uint8 = 0x01

	wmsTagMTRead    uint8 = 0x00
	wmsTagMTNotRead uint8 = 0x01

	wmsModeGSMWCDMA uint8 = 0x01
)

var smsStorePath = "/etc/sbair5/sms.json"

type wmsListItem struct {
	Storage uint8
	Index   uint32
	Tag     uint8
}

type smsPart struct {
	Storage uint8
	Index   uint32
	Unread  bool
	Raw     string
	PDU     *smsPDU
}

// SMSMessage represents a reassembled SMS message in the store or modem.
type SMSMessage struct {
	Hash    string   `json:"hash"`
	ICCID   string   `json:"iccid,omitempty"`
	From    string   `json:"from"`
	Time    string   `json:"time,omitempty"`
	Text    string   `json:"text"`
	Unread  bool     `json:"unread"`
	Parts   int      `json:"parts,omitempty"`
	Missing []int    `json:"missing,omitempty"`
	Indexes []uint32 `json:"indexes,omitempty"`
	Storage uint8    `json:"storage,omitempty"`

	when time.Time
	raw  []string
}

// SMSSIMSummary summarizes stored SMS counts per SIM ICCID.
type SMSSIMSummary struct {
	ICCID  string `json:"iccid"`
	Count  int    `json:"count"`
	Unread int    `json:"unread"`
}

type smsStore struct {
	Messages []SMSMessage `json:"messages"`
}

func messageHash(raw []string) string {
	h := sha256.Sum256([]byte(strings.Join(raw, "|")))
	return hex.EncodeToString(h[:16])
}

func parseWMSListResponse(tlvs []TLV, storage uint8) []wmsListItem {
	v, ok := FindTLV(tlvs, 0x01)
	if !ok || len(v) < 4 {
		return nil
	}
	cnt := int(binary.LittleEndian.Uint32(v[0:4]))
	off := 4
	out := make([]wmsListItem, 0, cnt)
	for i := 0; i < cnt && off+5 <= len(v); i++ {
		idx := binary.LittleEndian.Uint32(v[off : off+4])
		tag := v[off+4]
		off += 5
		out = append(out, wmsListItem{Storage: storage, Index: idx, Tag: tag})
	}
	return out
}

func parseWMSRawReadResponse(tlvs []TLV) (tag uint8, format uint8, raw []byte, err error) {
	v, ok := FindTLV(tlvs, 0x01)
	if !ok || len(v) < 4 {
		return 0, 0, nil, fmt.Errorf("WMS_RAW_READ: missing TLV 0x01")
	}
	tag = v[0]
	format = v[1]
	n := int(binary.LittleEndian.Uint16(v[2:4]))
	if 4+n > len(v) {
		return 0, 0, nil, fmt.Errorf("WMS_RAW_READ: truncated raw data (%d > %d)", n, len(v)-4)
	}
	out := make([]byte, n)
	copy(out, v[4:4+n])
	return tag, format, out, nil
}

func wmsListItems(q *QMIClient) ([]wmsListItem, []string) {
	var all []wmsListItem
	var errs []string
	for _, st := range []uint8{wmsStorageNV, wmsStorageUIM} {
		tlvs, err := q.Call(QMIServiceWMS, qmiWMSListMessages, []TLV{
			{Type: 0x01, Value: []byte{st}},
			{Type: 0x12, Value: []byte{wmsModeGSMWCDMA}},
		})
		if err != nil {
			errs = append(errs, fmt.Sprintf("WMS_LIST_MESSAGES(storage=%d): %v", st, err))
			continue
		}
		all = append(all, parseWMSListResponse(tlvs, st)...)
	}
	return all, errs
}

func wmsReadParts(q *QMIClient) ([]smsPart, []string) {
	items, errs := wmsListItems(q)
	var parts []smsPart
	for _, it := range items {
		// Only read MT messages (0=MT_READ, 1=MT_NOT_READ)
		if it.Tag != wmsTagMTRead && it.Tag != wmsTagMTNotRead {
			continue
		}
		var sid [5]byte
		sid[0] = it.Storage
		binary.LittleEndian.PutUint32(sid[1:5], it.Index)
		tlvs, err := q.Call(QMIServiceWMS, qmiWMSRawRead, []TLV{
			{Type: 0x01, Value: sid[:]},
			{Type: 0x10, Value: []byte{wmsModeGSMWCDMA}},
		})
		if err != nil {
			errs = append(errs, fmt.Sprintf("WMS_RAW_READ(%d,%d): %v", it.Storage, it.Index, err))
			continue
		}
		tag, _, raw, err := parseWMSRawReadResponse(tlvs)
		if err != nil {
			errs = append(errs, fmt.Sprintf("#%d: %v", it.Index, err))
			continue
		}
		pdu, err := decodeDeliverBytes(raw)
		if err != nil {
			errs = append(errs, fmt.Sprintf("#%d: %v", it.Index, err))
			continue
		}
		parts = append(parts, smsPart{
			Storage: it.Storage,
			Index:   it.Index,
			Unread:  tag == wmsTagMTNotRead,
			Raw:     strings.ToUpper(hex.EncodeToString(raw)),
			PDU:     pdu,
		})
	}
	return parts, errs
}

func reassembleSMS(parts []smsPart) []SMSMessage {
	type key struct {
		from string
		ref  int
		tot  int
	}
	groups := map[key][]smsPart{}
	var out []SMSMessage

	for _, p := range parts {
		if p.PDU.Concat == nil {
			out = append(out, SMSMessage{
				Indexes: []uint32{p.Index},
				Storage: p.Storage,
				From:    p.PDU.From,
				Time:    p.PDU.Time.Format(time.RFC3339),
				Text:    p.PDU.Text,
				Unread:  p.Unread,
				when:    p.PDU.Time,
				raw:     []string{p.Raw},
			})
			continue
		}
		c := p.PDU.Concat
		k := key{p.PDU.From, c.Ref, c.Total}
		groups[k] = append(groups[k], p)
	}

	for k, g := range groups {
		sort.Slice(g, func(i, j int) bool { return g[i].PDU.Concat.Seq < g[j].PDU.Concat.Seq })
		var text strings.Builder
		m := SMSMessage{From: k.from, Parts: k.tot, Storage: g[0].Storage}
		seen := map[int]bool{}
		for _, p := range g {
			text.WriteString(p.PDU.Text)
			m.Indexes = append(m.Indexes, p.Index)
			m.raw = append(m.raw, p.Raw)
			seen[p.PDU.Concat.Seq] = true
			if p.Unread {
				m.Unread = true
			}
			if m.when.IsZero() || p.PDU.Concat.Seq == 1 {
				m.when = p.PDU.Time
			}
		}
		for s := 1; s <= k.tot; s++ {
			if !seen[s] {
				m.Missing = append(m.Missing, s)
			}
		}
		m.Text = text.String()
		m.Time = m.when.Format(time.RFC3339)
		out = append(out, m)
	}

	for i := range out {
		out[i].Hash = messageHash(out[i].raw)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].when.Equal(out[j].when) {
			return out[i].Indexes[0] > out[j].Indexes[0]
		}
		return out[i].when.After(out[j].when)
	})
	if out == nil {
		return []SMSMessage{}
	}
	return out
}

func loadSMSStore() (smsStore, error) {
	b, err := os.ReadFile(smsStorePath)
	if err != nil {
		if os.IsNotExist(err) {
			return smsStore{Messages: []SMSMessage{}}, nil
		}
		return smsStore{}, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return smsStore{Messages: []SMSMessage{}}, nil
	}
	var st smsStore
	if err := json.Unmarshal(b, &st); err != nil {
		return smsStore{}, err
	}
	if st.Messages == nil {
		st.Messages = []SMSMessage{}
	}
	return st, nil
}

func saveSMSStore(st smsStore) error {
	return writeJSONAtomic(smsStorePath, st)
}

func wmsDeleteIndex(q *QMIClient, storage uint8, index uint32) error {
	var idx [4]byte
	binary.LittleEndian.PutUint32(idx[:], index)
	_, err := q.Call(QMIServiceWMS, qmiWMSDelete, []TLV{
		{Type: 0x01, Value: []byte{storage}},
		{Type: 0x10, Value: idx[:]},
		{Type: 0x12, Value: []byte{wmsModeGSMWCDMA}},
	})
	return err
}

func smsStatus(q *QMIClient) map[string]any {
	items, errs := wmsListItems(q)
	unread := 0
	for _, it := range items {
		if it.Tag == wmsTagMTNotRead {
			unread++
		}
	}
	out := map[string]any{
		"used":   len(items),
		"unread": unread,
		"store":  smsStorePath,
	}
	if len(errs) > 0 && len(items) == 0 {
		out["errors"] = errs
	}
	return out
}

func smsListModem(q *QMIClient) map[string]any {
	parts, errs := wmsReadParts(q)
	msgs := reassembleSMS(parts)
	out := map[string]any{
		"messages": msgs,
		"count":    len(msgs),
	}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return out
}

func smsImport(q *QMIClient) map[string]any {
	st, err := uimGetCardStatus(q)
	iccid := ""
	if err == nil {
		_, iccid, _, _ = simStatusSummary(st)
	}
	if iccid == "" {
		iccid = "unknown"
	}

	parts, errs := wmsReadParts(q)
	msgs := reassembleSMS(parts)

	store, err := loadSMSStore()
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("SMS ストアを読めません: %v", err)}
	}
	existing := map[string]bool{}
	for _, m := range store.Messages {
		existing[m.Hash] = true
	}
	added := 0
	for _, m := range msgs {
		if existing[m.Hash] {
			continue
		}
		m.ICCID = iccid
		store.Messages = append(store.Messages, m)
		existing[m.Hash] = true
		added++
	}
	sort.Slice(store.Messages, func(i, j int) bool {
		return store.Messages[i].Time > store.Messages[j].Time
	})
	if err := saveSMSStore(store); err != nil {
		return map[string]any{"error": fmt.Sprintf("SMS ストアに書けません: %v", err)}
	}
	out := map[string]any{
		"result": "ok",
		"iccid":  iccid,
		"read":   len(msgs),
		"added":  added,
	}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return out
}

func smsSIMs() map[string]any {
	store, err := loadSMSStore()
	if err != nil {
		return map[string]any{"error": err.Error(), "db": smsStorePath}
	}
	counts := map[string]*SMSSIMSummary{}
	for _, m := range store.Messages {
		id := m.ICCID
		if id == "" {
			id = "unknown"
		}
		s, ok := counts[id]
		if !ok {
			s = &SMSSIMSummary{ICCID: id}
			counts[id] = s
		}
		s.Count++
		if m.Unread {
			s.Unread++
		}
	}
	sims := make([]SMSSIMSummary, 0, len(counts))
	for _, s := range counts {
		sims = append(sims, *s)
	}
	sort.Slice(sims, func(i, j int) bool { return sims[i].ICCID < sims[j].ICCID })
	return map[string]any{"sims": sims, "db": smsStorePath}
}

func smsMessages(iccid string, limit int) map[string]any {
	store, err := loadSMSStore()
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var out []SMSMessage
	for _, m := range store.Messages {
		if iccid != "" && m.ICCID != iccid {
			continue
		}
		out = append(out, m)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	if out == nil {
		out = []SMSMessage{}
	}
	return map[string]any{"messages": out, "count": len(out)}
}

func smsDelete(q *QMIClient, hash string) map[string]any {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return map[string]any{"error": "hash が指定されていません。"}
	}
	store, err := loadSMSStore()
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var kept []SMSMessage
	var target *SMSMessage
	for i := range store.Messages {
		if store.Messages[i].Hash == hash {
			m := store.Messages[i]
			target = &m
			continue
		}
		kept = append(kept, store.Messages[i])
	}
	store.Messages = kept
	if err := saveSMSStore(store); err != nil {
		return map[string]any{"error": err.Error()}
	}

	var errs []string
	if target != nil {
		for _, idx := range target.Indexes {
			if err := wmsDeleteIndex(q, target.Storage, idx); err != nil {
				errs = append(errs, fmt.Sprintf("#%d: %v", idx, err))
			}
		}
	}
	out := map[string]any{"result": "ok"}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return out
}

func smsPurge(q *QMIClient, iccid string) map[string]any {
	store, err := loadSMSStore()
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var kept []SMSMessage
	var errs []string
	for _, m := range store.Messages {
		if iccid == "" || m.ICCID == iccid {
			for _, idx := range m.Indexes {
				if err := wmsDeleteIndex(q, m.Storage, idx); err != nil {
					errs = append(errs, fmt.Sprintf("#%d: %v", idx, err))
				}
			}
			continue
		}
		kept = append(kept, m)
	}
	if kept == nil {
		kept = []SMSMessage{}
	}
	store.Messages = kept
	if err := saveSMSStore(store); err != nil {
		return map[string]any{"error": err.Error()}
	}
	out := map[string]any{"result": "ok"}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return out
}
