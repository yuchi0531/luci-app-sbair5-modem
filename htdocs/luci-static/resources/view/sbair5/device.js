// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912
//
// デバイス情報画面 (QMI DMS + sysfs thermal + QRTR サービス一覧)。

'use strict';
'require view';
'require rpc';
'require ui';
'require dom';
'require tools.sbair5 as sbair5';

var callOverview = rpc.declare({ object: 'sbair5', method: 'overview' });
var callQRTR     = rpc.declare({ object: 'sbair5', method: 'qrtr_list' });

function tempTable(list) {
	if (!list || !list.length)
		return E('p', {}, '温度を取得できませんでした。');

	var sorted = list.slice().sort(function(a, b) {
		var x = parseFloat(a.celsius), y = parseFloat(b.celsius);
		if (isNaN(x)) return 1;
		if (isNaN(y)) return -1;
		return y - x;
	});

	var rows = [ E('tr', { 'class': 'tr table-titles' }, [
		E('th', { 'class': 'th' }, 'センサ'),
		E('th', { 'class': 'th' }, '温度')
	]) ];
	sorted.forEach(function(t) {
		var v = parseFloat(t.celsius);
		rows.push(E('tr', { 'class': 'tr' }, [
			E('td', { 'class': 'td left' }, t.sensor),
			E('td', { 'class': 'td left' }, [
				isNaN(v) ? String(t.celsius) : (v.toFixed(1) + ' ℃'),
				(!isNaN(v) && v >= 80)
					? E('span', { 'class': 'ifacebadge', 'style': 'margin-left:.5em' }, '高温')
					: ''
			])
		]));
	});
	return sbair5.table(rows);
}

function qrtrTable(svcs) {
	if (!svcs || !svcs.length)
		return E('p', {}, 'QRTR サービスが見つかりません。');
	var rows = [ E('tr', { 'class': 'tr table-titles' }, [
		E('th', { 'class': 'th' }, 'Service ID'),
		E('th', { 'class': 'th' }, '名称'),
		E('th', { 'class': 'th' }, 'Node'),
		E('th', { 'class': 'th' }, 'Port')
	]) ];
	svcs.forEach(function(s) {
		rows.push(E('tr', { 'class': 'tr' }, [
			E('td', { 'class': 'td left' }, String(s.service)),
			E('td', { 'class': 'td left' }, s.name || '-'),
			E('td', { 'class': 'td left' }, String(s.node)),
			E('td', { 'class': 'td left' }, String(s.port))
		]));
	});
	return sbair5.table(rows);
}

function render(data, qrtr) {
	data = data || {};
	var body = [];

	body.push(sbair5.section('モデム', [ sbair5.table([
		sbair5.row('メーカー', data.manufacturer),
		sbair5.row('機種', data.model),
		sbair5.row('ファームウェア', data.revision),
		sbair5.row('動作モード', data.op_mode),
		sbair5.row('IMEI', sbair5.mask(data.imei)),
		sbair5.row('IMEISV', sbair5.mask(data.imeisv))
	]) ]));

	body.push(sbair5.section('温度 (/sys/class/thermal)', [ tempTable(data.temperatures) ]));
	body.push(sbair5.section('QRTR サービス', [ qrtrTable(qrtr && qrtr.services) ]));
	body.push(sbair5.errorBox(data.errors));
	return body;
}

return view.extend({
	load: function() {
		return Promise.all([
			callOverview().catch(function(err) { return { errors: [ String(err) ] }; }),
			callQRTR().catch(function() { return { services: [] }; })
		]).then(function(r) {
			return { overview: r[0], qrtr: r[1] };
		});
	},

	render: function(res) {
		var self = this;
		self.data = res.overview;
		self.qrtr = res.qrtr;

		var container = E('div', {}, render(self.data, self.qrtr));
		var redraw = function() { dom.content(container, render(self.data, self.qrtr)); };

		var reload = function() {
			return Promise.all([ callOverview(), callQRTR() ]).then(function(r) {
				self.data = r[0];
				self.qrtr = r[1];
				redraw();
			}).catch(function(err) {
				ui.addNotification(null, E('p', {}, String(err)), 'warning');
			});
		};

		return E('div', { 'class': 'cbi-map' }, [
			sbair5.revealToggle('識別子 (IMEI / IMEISV) を表示する', redraw),
			E('div', { 'style': 'margin-bottom:1em' }, [
				E('button', {
					'class': 'cbi-button cbi-button-neutral',
					'click': ui.createHandlerFn(this, reload)
				}, '再読み込み')
			]),
			container
		]);
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
