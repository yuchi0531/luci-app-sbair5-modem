// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912
//
// 受信 SMS 管理画面 (QMI WMS + /etc/sbair5/sms.json)。

'use strict';
'require view';
'require poll';
'require rpc';
'require dom';
'require ui';
'require tools.sbair5 as sbair5';

var callSims     = rpc.declare({ object: 'sbair5', method: 'sms_sims' });
var callMessages = rpc.declare({ object: 'sbair5', method: 'sms_messages', params: [ 'iccid', 'limit' ] });
var callImport   = rpc.declare({ object: 'sbair5', method: 'sms_import' });
var callStatus   = rpc.declare({ object: 'sbair5', method: 'sms_status' });
var callDelete   = rpc.declare({ object: 'sbair5', method: 'sms_delete', params: [ 'hash' ] });
var callPurge    = rpc.declare({ object: 'sbair5', method: 'sms_purge', params: [ 'iccid' ] });

function when(iso) {
	if (!iso) return '';
	var m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(iso);
	if (!m) return iso;
	return m[1] + '-' + m[2] + '-' + m[3] + ' ' + m[4] + ':' + m[5];
}

function message(self, m) {
	var head = [
		E('strong', {}, sbair5.mask(m.from) || '(送信者不明)'),
		E('span', { 'style': 'color:#888;margin-left:1em' }, when(m.time))
	];
	if (m.unread)
		head.push(E('span', {
			'style': 'margin-left:1em;padding:0 .4em;border-radius:3px;' +
			         'background:#5a8;color:#fff;font-size:90%'
		}, '未読'));
	if (m.parts)
		head.push(E('span', { 'style': 'color:#888;margin-left:1em;font-size:90%' },
			m.parts + ' 分割'));

	var body = [ E('div', { 'style': 'margin-bottom:.3em' }, head) ];
	if (m.missing && m.missing.length)
		body.push(E('div', { 'class': 'alert-message warning', 'style': 'margin:.3em 0' },
			'分割の ' + m.missing.join(', ') + ' 番目が届いていません。'));
	body.push(E('div', { 'style': 'white-space:pre-wrap;word-break:break-word' }, m.text || ''));

	if (m.hash)
		body.push(E('div', { 'style': 'margin-top:.4em' }, E('button', {
			'class': 'cbi-button cbi-button-remove',
			'click': ui.createHandlerFn(self, function() { return self.confirmDelete(m); })
		}, '削除')));

	return E('div', {
		'style': 'padding:.6em .2em;border-top:1px solid rgba(128,128,128,.3)'
	}, body);
}

function render(self) {
	var d = self.data || {};
	var body = [];

	if (d.simsError)
		body.push(E('div', { 'class': 'alert-message warning' }, d.simsError));

	var st = d.status || {};
	var imp = [];
	if (d.importing)
		imp.push(E('div', { 'class': 'alert-message' }, [
			E('span', { 'class': 'spinning' }, ' '), 'モデムから取り込んでいます…'
		]));
	else if (d.importNote)
		imp.push(E('div', { 'class': 'alert-message success' }, d.importNote));

	imp.push(E('button', {
		'class': 'cbi-button cbi-button-action',
		'disabled': d.importing ? '' : null,
		'click': ui.createHandlerFn(self, 'doImport')
	}, 'モデムから取り込む'));
	imp.push(E('span', { 'style': 'margin-left:1em;color:#888' },
		(st.used != null) ? ('モデム内: ' + st.used + ' 通 (未読 ' + (st.unread || 0) + ')') : ''));
	imp.push(E('div', { 'class': 'cbi-value-description' }, [
		'保管庫: ', E('code', {}, '/etc/sbair5/sms.json')
	]));
	body.push(sbair5.section('取り込み', imp));

	var sims = d.sims || [];
	if (!sims.length) {
		body.push(sbair5.section('受信メッセージ', [
			E('div', { 'class': 'cbi-value-description' },
				'まだ保管庫が空です。「モデムから取り込む」を押してください。')
		]));
		return body;
	}

	var sel = E('select', {
		'class': 'cbi-input-select',
		'change': ui.createHandlerFn(self, function(ev) { return self.selectSIM(ev.target.value); })
	});
	sims.forEach(function(s) {
		var t = sbair5.mask(s.iccid) + ' — ' + s.count + ' 通';
		if (s.unread) t += ' (未読 ' + s.unread + ')';
		sel.appendChild(E('option', {
			'value': s.iccid, 'selected': s.iccid == d.iccid ? '' : null
		}, t));
	});

	var list = [ E('div', { 'style': 'margin-bottom:.5em' }, [
		E('label', { 'style': 'margin-right:.5em' }, 'SIM (ICCID):'), sel
	]) ];

	var msgs = d.messages || [];
	if (d.loading)
		list.push(E('div', { 'class': 'alert-message' }, '読み込み中…'));
	else if (!msgs.length)
		list.push(E('div', { 'class': 'cbi-value-description' }, 'この SIM のメッセージはありません。'));
	else
		msgs.forEach(function(m) { list.push(message(self, m)); });

	if (msgs.length)
		list.push(E('div', { 'style': 'margin-top:1em;padding-top:.6em;' +
			'border-top:1px solid rgba(128,128,128,.3)' }, [
			E('button', {
				'class': 'cbi-button cbi-button-negative',
				'click': ui.createHandlerFn(self, 'confirmPurge')
			}, 'この SIM の全件を削除')
		]));

	body.push(sbair5.section('受信メッセージ', list));
	return body;
}

return view.extend({
	load: function() {
		return Promise.all([
			callSims().catch(function(e) { return { error: String(e) }; }),
			callStatus().catch(function() { return {}; })
		]).then(function(r) {
			var sims = (r[0] && r[0].sims) || [];
			var d = { sims: sims, status: r[1], simsError: r[0] && r[0].error,
			          messages: [], iccid: sims.length ? sims[0].iccid : null };
			if (!d.iccid) return d;
			return callMessages(d.iccid, 200).then(function(res) {
				d.messages = (res && res.messages) || [];
				return d;
			}).catch(function() { return d; });
		});
	},

	render: function(data) {
		var self = this;
		self.data = data;

		var container = E('div', {}, render(self));
		self.redraw = function() { dom.content(container, render(self)); };

		poll.add(function() {
			return callStatus().then(function(st) {
				self.data.status = st;
				self.redraw();
			}).catch(function() {});
		}, 30);

		return E('div', { 'class': 'cbi-map' }, [
			sbair5.revealToggle('ICCID と送信者を表示する', self.redraw),
			container
		]);
	},

	selectSIM: function(iccid) {
		var self = this;
		self.data.iccid = iccid;
		self.data.loading = true;
		self.redraw();
		return callMessages(iccid, 200).then(function(res) {
			self.data.messages = (res && res.messages) || [];
			self.data.loading = false;
			self.redraw();
		}).catch(function(e) {
			self.data.loading = false;
			self.redraw();
			ui.addNotification(null, E('p', {}, String(e)), 'warning');
		});
	},

	doImport: function() {
		var self = this;
		self.data.importing = true;
		self.data.importNote = null;
		self.redraw();
		return callImport().then(function(res) {
			self.data.importing = false;
			if (res && res.error) {
				ui.addNotification(null, E('p', {}, res.error), 'warning');
				self.redraw();
				return;
			}
			self.data.importNote = 'モデムから ' + (res.read || 0) + ' 通を読み、' +
				(res.added || 0) + ' 通を保管庫に追加しました。';
			return callSims().then(function(r) {
				self.data.sims = (r && r.sims) || [];
				self.data.iccid = res.iccid || self.data.iccid;
				return callMessages(self.data.iccid, 200);
			}).then(function(m) {
				self.data.messages = (m && m.messages) || [];
				self.redraw();
			});
		}).catch(function(e) {
			self.data.importing = false;
			self.redraw();
			ui.addNotification(null, E('p', {}, String(e)), 'warning');
		});
	},

	confirmDelete: function(m) {
		var self = this;
		return ui.showModal('メッセージの削除', [
			E('p', {}, '次のメッセージを保管庫とモデムの両方から削除します。'),
			E('div', { 'style': 'margin:.5em 0;padding:.5em;background:rgba(128,128,128,.1);white-space:pre-wrap;max-height:8em;overflow:auto' }, m.text || ''),
			E('div', { 'class': 'right' }, [
				E('button', { 'class': 'cbi-button', 'click': ui.hideModal }, 'やめる'),
				' ',
				E('button', {
					'class': 'cbi-button cbi-button-negative',
					'click': ui.createHandlerFn(self, function() {
						return callDelete(m.hash).then(function(res) {
							ui.hideModal();
							return self.afterDelete(res);
						});
					})
				}, '削除する')
			])
		]);
	},

	confirmPurge: function() {
		var self = this;
		return ui.showModal('この SIM の全件を削除', [
			E('p', {}, 'すべてのメッセージを保管庫およびモデムから削除します。取り消せません。'),
			E('div', { 'class': 'right' }, [
				E('button', { 'class': 'cbi-button', 'click': ui.hideModal }, 'やめる'),
				' ',
				E('button', {
					'class': 'cbi-button cbi-button-negative',
					'click': ui.createHandlerFn(self, function() {
						return callPurge(self.data.iccid).then(function(res) {
							ui.hideModal();
							return self.afterDelete(res);
						});
					})
				}, 'すべて削除する')
			])
		]);
	},

	afterDelete: function(res) {
		var self = this;
		if (res && res.error) {
			ui.addNotification(null, E('p', {}, res.error), 'warning');
			return;
		}
		return Promise.all([ callSims(), callMessages(self.data.iccid, 200) ])
			.then(function(r) {
				self.data.sims = (r[0] && r[0].sims) || [];
				self.data.messages = (r[1] && r[1].messages) || [];
				if (!self.data.sims.filter(function(s) { return s.iccid == self.data.iccid; }).length)
					self.data.iccid = self.data.sims.length ? self.data.sims[0].iccid : null;
				self.redraw();
			});
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
