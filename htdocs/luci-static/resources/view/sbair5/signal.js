// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912
//
// 電波状況画面 (QMI NAS / DMS via rpcd sbair5).

'use strict';
'require view';
'require poll';
'require rpc';
'require dom';
'require ui';
'require tools.sbair5 as sbair5';

var callOverview    = rpc.declare({ object: 'sbair5', method: 'overview' });
var callResetStart  = rpc.declare({ object: 'sbair5', method: 'modem_reset' });
var callResetStatus = rpc.declare({ object: 'sbair5', method: 'modem_reset_status' });

function statusRow(self) {
	var data = self.data || {};
	var dbm = data.rsrp_dbm || data.nr_rsrp_dbm || data.rssi_dbm || null;
	var label = data.rsrp_dbm ? 'RSRP' : (data.nr_rsrp_dbm ? 'NR RSRP' : (data.rssi_dbm ? 'RSSI' : ''));
	return E('div', { 'class': 'cbi-section sbair-section' },
		E('div', { 'style': 'display:flex;align-items:center;gap:1em;flex-wrap:wrap' }, [
			sbair5.signalBadge(dbm, label),
			E('span', {}, data.registered
				? ((data.operator || data.plmn || '') + ' ' + (data.access_tech || '')).trim()
				: (data.registration || '未登録'))
		]));
}

function resetSection(self) {
	var job = self.data.reset || {};
	var running = (job.state === 'running');
	var children = [];

	if (running) {
		children.push(E('div', { 'class': 'alert-message' }, [
			E('span', { 'class': 'spinning' }, ' '),
			'リセット中: ' + (job.step || '') + ' — 30〜60 秒かかります。'
		]));
	} else if (job.state === 'error') {
		children.push(E('div', { 'class': 'alert-message warning' },
			(job.step ? job.step + ': ' : '') + (job.message || '失敗しました。')));
	} else if (job.state === 'done') {
		children.push(E('div', { 'class': 'alert-message success' },
			job.message || '完了しました。'));
	}

	children.push(E('button', {
		'class': 'cbi-button cbi-button-action',
		'disabled': running ? '' : null,
		'click': ui.createHandlerFn(self, 'confirmReset')
	}, 'モデムをリセット'));

	children.push(E('div', { 'class': 'cbi-value-description' }, [
		'QMI DMS_SET_OP_MODE で LPM (0x01) → Online (0x00) へ切り替え、再登録と WAN 再起動を行います。'
	]));

	return sbair5.section('モデムのリセット', children);
}

function render(self) {
	var data = self.data || {};
	var body = [];

	body.push(sbair5.section('ネットワーク登録', [ sbair5.table([
		sbair5.row('登録状態', data.registration, data.registered ? null : '未接続'),
		sbair5.row('事業者', data.operator),
		sbair5.row('PLMN', data.plmn),
		sbair5.row('接続方式', data.access_tech),
		sbair5.row('TAC', data.tac),
		sbair5.row('Cell ID', sbair5.mask(data.cell_id)),
		sbair5.row('SIM 状態', data.sim_status, data.perso_locked ? 'SIM ロック中' : null)
	]) ]));

	var sigRows = [
		sbair5.row('LTE RSSI', data.rssi_dbm ? data.rssi_dbm + ' dBm' : null),
		sbair5.row('LTE RSRP', data.rsrp_dbm ? data.rsrp_dbm + ' dBm' : null),
		sbair5.row('LTE RSRQ', data.rsrq_db ? data.rsrq_db + ' dB' : null),
		sbair5.row('LTE SNR', data.snr_db ? data.snr_db + ' dB' : null),
		sbair5.row('5G NR RSRP', data.nr_rsrp_dbm ? data.nr_rsrp_dbm + ' dBm' : null),
		sbair5.row('5G NR RSRQ', data.nr_rsrq_db ? data.nr_rsrq_db + ' dB' : null),
		sbair5.row('5G NR SNR', data.nr_snr_db ? data.nr_snr_db + ' dB' : null)
	];
	if (data.lte_earfcn || data.lte_pci)
		sigRows.push(sbair5.row('LTE セル', 'EARFCN ' + (data.lte_earfcn || '-') + ' / PCI ' + (data.lte_pci || '-')));
	if (data.nr_arfcn || data.nr_pci)
		sigRows.push(sbair5.row('5G NR セル', 'NR-ARFCN ' + (data.nr_arfcn || '-') + ' / PCI ' + (data.nr_pci || '-')));

	var signal = [];
	if (!data.registered)
		signal.push(E('div', { 'class': 'alert-message warning' },
			'ネットワークに登録されていません。以下は受信できているセルの測定値です。'));
	signal.push(sbair5.table(sigRows));
	body.push(sbair5.section('電波', signal));

	body.push(resetSection(self));
	body.push(sbair5.errorBox(data.errors));
	return body;
}

return view.extend({
	load: function() {
		return Promise.all([
			callOverview().catch(function(err) { return { errors: [ String(err) ] }; }),
			callResetStatus().catch(function() { return { state: 'idle' }; })
		]).then(function(r) {
			var d = r[0] || {};
			d.reset = r[1];
			return d;
		});
	},

	render: function(data) {
		var self = this;
		self.data = data;

		var status = E('div', {}, statusRow(self));
		var container = E('div', {}, render(self));
		var redraw = function() {
			dom.content(status, statusRow(self));
			dom.content(container, render(self));
		};
		self.redraw = redraw;

		self.watchReset = function() {
			return callResetStatus().then(function(j) {
				var was = self.data.reset && self.data.reset.state;
				self.data.reset = j;
				if (j.state !== 'running' && was === 'running') {
					poll.remove(self.watchReset);
					return callOverview().then(function(o) {
						o.reset = j;
						self.data = o;
						redraw();
					});
				}
				redraw();
			}).catch(function() {});
		};
		if (data.reset && data.reset.state === 'running')
			poll.add(self.watchReset, 3);

		poll.add(function() {
			if (self.data.reset && self.data.reset.state === 'running')
				return;
			return callOverview().then(function(res) {
				res.reset = self.data.reset;
				self.data = res;
				redraw();
			}).catch(function() {});
		}, 15);

		return E('div', { 'class': 'cbi-map' }, [
			status,
			sbair5.revealToggle('識別子 (Cell ID) を表示する', redraw),
			container
		]);
	},

	confirmReset: function() {
		var self = this;
		return ui.showModal('モデムのリセット', [
			E('p', {}, 'モデムを LPM (0x01) → Online (0x00) に切り替え、WAN を張り直します。'),
			E('ul', {}, [
				E('li', {}, '一時的に通信が切断されます'),
				E('li', {}, '30〜60 秒かかります')
			]),
			E('div', { 'class': 'right' }, [
				E('button', { 'class': 'cbi-button', 'click': ui.hideModal }, 'やめる'),
				' ',
				E('button', {
					'class': 'cbi-button cbi-button-action',
					'click': ui.createHandlerFn(self, function() {
						return callResetStart().then(function(res) {
							ui.hideModal();
							if (res && res.error) {
								ui.addNotification(null, E('p', {}, res.error), 'warning');
								return;
							}
							self.data.reset = { state: 'running', step: '起動' };
							poll.add(self.watchReset, 3);
							self.redraw();
						});
					})
				}, 'リセットする')
			])
		]);
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
