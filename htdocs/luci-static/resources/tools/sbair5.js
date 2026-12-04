// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912
//
// Shared UI helpers for luci-app-sbair5-modem.

'use strict';
'require baseclass';

// Identifiers (IMEI / ICCID / EID / Cell ID) are masked by default.
var revealed = false;
var debugMode = false;
var sectionStyled = false;

function injectSectionStyle() {
	if (sectionStyled || typeof document === 'undefined')
		return;
	sectionStyled = true;
	var s = document.createElement('style');
	s.textContent =
		'.sbair-section{margin-bottom:18px}' +
		'.sbair-section > .table:last-child,.sbair-section > pre:last-child{margin-bottom:0}';
	document.head.appendChild(s);
}

return baseclass.extend({
	isRevealed: function() {
		return revealed;
	},

	setRevealed: function(v) {
		revealed = !!v;
	},

	isDebug: function() {
		return debugMode;
	},

	debugToggle: function(redraw) {
		return E('label', {
			'style': 'display:block;margin-top:2em;opacity:.7;font-size:90%'
		}, [
			E('input', {
				'type': 'checkbox',
				'class': 'cbi-input-checkbox',
				'checked': debugMode ? '' : null,
				'change': function(ev) {
					debugMode = ev.target.checked;
					redraw();
				}
			}),
			' デバッグ表示 (詳細情報を出す)'
		]);
	},

	mask: function(s) {
		if (!s)
			return '-';
		s = String(s);
		if (revealed)
			return s;
		if (s.length <= 4)
			return '*'.repeat(s.length);
		if (s.length < 12)
			return s.slice(0, 4) + '*'.repeat(s.length - 4);
		return s.slice(0, 4) + '*'.repeat(s.length - 6) + s.slice(-2);
	},

	row: function(label, value, extra) {
		var v;
		if (value === undefined || value === null || value === '')
			v = '-';
		else if (typeof Node === 'function' && value instanceof Node)
			v = value;
		else
			v = String(value);
		return E('tr', { 'class': 'tr' }, [
			E('td', { 'class': 'td left', 'width': '35%' }, label),
			E('td', { 'class': 'td left' }, [
				v,
				extra ? E('span', { 'class': 'ifacebadge', 'style': 'margin-left:.5em' }, extra) : ''
			])
		]);
	},

	section: function(title, children) {
		injectSectionStyle();
		return E('div', { 'class': 'cbi-section sbair-section' },
			[ E('h3', {}, title) ].concat(children));
	},

	table: function(rows) {
		return E('table', { 'class': 'table' }, rows);
	},

	revealToggle: function(label, redraw) {
		return E('label', { 'style': 'display:block;margin-bottom:1em' }, [
			E('input', {
				'type': 'checkbox',
				'class': 'cbi-input-checkbox',
				'checked': revealed ? '' : null,
				'change': function(ev) {
					revealed = ev.target.checked;
					redraw();
				}
			}),
			' ' + label
		]);
	},

	signalPercent: function(dbm) {
		var v = parseFloat(dbm);
		if (isNaN(v))
			return null;
		return Math.max(0, Math.min(100, Math.round((v + 110) / 30 * 100)));
	},

	signalIcon: function(pct) {
		var name = 'signal-none';
		if (pct !== null) {
			if (pct <= 0)      name = 'signal-0';
			else if (pct < 25) name = 'signal-0-25';
			else if (pct < 50) name = 'signal-25-50';
			else if (pct < 75) name = 'signal-50-75';
			else               name = 'signal-75-100';
		}
		return L.resource('icons/%s.png'.format(name));
	},

	signalBadge: function(dbm, label) {
		var pct = this.signalPercent(dbm);
		return E('span', {
			'class': 'ifacebadge',
			'title': (dbm != null && dbm !== '') ? (dbm + ' dBm') : '不明'
		}, [
			E('img', { 'src': this.signalIcon(pct) }),
			' ',
			(pct === null) ? '不明' : (pct + '%'),
			label ? E('span', { 'style': 'margin-left:.5em;opacity:.7' }, label) : ''
		]);
	},

	errorBox: function(errors) {
		if (!errors || !errors.length)
			return '';
		injectSectionStyle();
		return E('div', { 'class': 'cbi-section sbair-section' }, [
			E('h3', {}, '取得できなかった項目'),
			E('pre', { 'style': 'white-space:pre-wrap' }, errors.join('\n'))
		]);
	}
});
