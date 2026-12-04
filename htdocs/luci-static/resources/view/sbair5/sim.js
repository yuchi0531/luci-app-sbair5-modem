// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912
//
// SIM・SIM ロック・APN・eUICC (eIOTClub / 物理 eUICC) 管理画面。

'use strict';
'require view';
'require poll';
'require rpc';
'require ui';
'require dom';
'require tools.sbair5 as sbair5';

var callStatus    = rpc.declare({ object: 'sbair5', method: 'esim_status' });
var callDownload  = rpc.declare({ object: 'sbair5', method: 'esim_download',
                                  params: [ 'activation_code', 'confirmation_code' ] });
var callDlStatus  = rpc.declare({ object: 'sbair5', method: 'esim_download_status' });
var callLockGet   = rpc.declare({ object: 'sbair5', method: 'simlock_get' });
var callLockUnlock = rpc.declare({ object: 'sbair5', method: 'simlock_unlock',
                                   params: [ 'code', 'feature', 'slot' ] });
var callApnStatus = rpc.declare({ object: 'sbair5', method: 'apn_status' });
var callApnSet    = rpc.declare({ object: 'sbair5', method: 'apn_set',
                                  params: [ 'iccid', 'apn', 'auth', 'username',
                                            'password', 'iptype', 'label' ] });
var callApnApply  = rpc.declare({ object: 'sbair5', method: 'apn_apply' });
var callApnDelete = rpc.declare({ object: 'sbair5', method: 'apn_delete', params: [ 'iccid' ] });
var callNickname  = rpc.declare({ object: 'sbair5', method: 'esim_nickname',
                                  params: [ 'iccid', 'nickname' ] });

var AUTH = { '0': 'なし', '1': 'PAP', '2': 'CHAP', '3': 'PAP/CHAP' };
var IPTYPES = { 'ipv4v6': 'IPv4/IPv6', 'ipv4': 'IPv4', 'ipv6': 'IPv6' };

var CARD = {
	none:    '無し',
	sim:     '通常の SIM (eUICC ではない)',
	unknown: '判別不可 (APDU セキュリティ制限)',
	euicc:   'eUICC'
};

var callProfileOp = function(method, iccid) {
	return rpc.declare({ object: 'sbair5', method: method, params: [ 'iccid' ] })(iccid);
};

function stateBadge(state) {
	var on = (state === 'enabled');
	return E('span', {
		'class': 'ifacebadge',
		'style': on ? 'background-color:#5b5' : ''
	}, on ? '有効' : '無効');
}

return view.extend({
	load: function() {
		return Promise.all([
			callStatus().catch(function(err) { return { error: String(err) }; }),
			callDlStatus().catch(function() { return { state: 'idle' }; }),
			callLockGet().catch(function() { return {}; }),
			callApnStatus().catch(function() { return {}; })
		]).then(function(r) {
			return { status: r[0], dl: r[1], lock: r[2], apn: r[3] };
		});
	},

	render: function(data) {
		var self = this;
		self.data = data;

		var container = E('div', {});
		var redraw = function() { dom.content(container, self.body()); };
		self.redraw = redraw;

		self.watchDl = function() {
			return callDlStatus().then(function(dl) {
				var was = self.data.dl && self.data.dl.state;
				self.data.dl = dl;
				if (dl.state !== 'running' && was === 'running') {
					poll.remove(self.watchDl);
					return callStatus().then(function(st) {
						self.data.status = st;
						redraw();
					});
				}
				redraw();
			}).catch(function() {});
		};

		if (data.dl && data.dl.state === 'running')
			poll.add(self.watchDl, 3);

		redraw();

		return E('div', { 'class': 'cbi-map' }, [
			sbair5.revealToggle('識別子 (EID / ICCID) を表示する', redraw),
			container
		]);
	},

	body: function() {
		var st = this.data.status || {};
		var dl = this.data.dl || {};
		var busy = (dl.state === 'running');
		var body = [];

		body.push(sbair5.section('SIM カード', [ sbair5.table([
			sbair5.row('スロット', st.slot || 1),
			sbair5.row('カード種別', CARD[st.card] || st.card),
			sbair5.row('SIM の状態', st.sim_status),
			sbair5.row('ICCID', sbair5.mask(st.iccid))
		]) ]));

		body.push(this.lockSection());
		body.push(this.apnSection());

		if (st.error) {
			body.push(E('div', { 'class': 'alert-message warning' }, st.error));
			return body;
		}

		if (!st.available) {
			var unavail = [];
			if (st.apdu_restricted) {
				unavail.push(E('div', { 'class': 'alert-message warning' }, [
					E('strong', {}, 'SDX55 モデムファームウェアの APDU セキュリティ制限 (QMI_ERR_ACCESS_DENIED 0x0052)'),
					E('p', { 'style': 'margin:.4em 0 0' }, st.reason ||
						'モデム側ファームウェアの制限により ISD-R へアクセスできません。カード自体は eUICC の可能性があります。')
				]));
			} else {
				unavail.push(E('p', {}, st.reason || 'eUICC はありません。'));
			}
			if (st.probe_errors && st.probe_errors.length)
				unavail.push(E('details', { 'style': 'margin-top:.5em' }, [
					E('summary', {}, 'ISD-R プローブ詳細'),
					E('pre', { 'style': 'white-space:pre-wrap;margin-top:.4em' }, st.probe_errors.join('\n'))
				]));
			body.push(sbair5.section('eSIM (eUICC)', unavail));
			return body;
		}

		body.push(sbair5.section('eUICC', [ sbair5.table([
			sbair5.row('EID', sbair5.mask(st.eid)),
			sbair5.row('SGP.22', st.svn),
			sbair5.row('ISD-R AID', sbair5.mask(st.isdr_aid))
		]) ]));

		body.push(sbair5.section('profile', [
			st.profiles_error
				? E('div', { 'class': 'alert-message warning' }, st.profiles_error)
				: this.profileTable(st.profiles, busy)
		]));

		body.push(this.installer(busy));
		return body;
	},

	// UIM_GET_CARD_STATUS による状態確認と UIM_DEPERSONALIZATION による正規解除コード入力のみ。
	lockSection: function() {
		var self = this;
		var lk = this.data.lock || {};
		var locked = !!lk.locked;
		var children = [];

		var rows = [
			sbair5.row('状態', locked ? 'ロック中 (SIM ロック解除コードが必要)' : '解除済み / ロックなし'),
			sbair5.row('アプリケーション', lk.app_type),
			sbair5.row('App State', lk.app_state),
			sbair5.row('Perso State', lk.perso_state),
			sbair5.row('Perso Feature', lk.perso_feature)
		];
		if (lk.perso_retries !== undefined)
			rows.push(sbair5.row('残り試行回数', lk.perso_retries === 255 ? '不明 (255)' : lk.perso_retries));
		children.push(sbair5.table(rows));

		if (locked) {
			var codeInput = E('input', {
				'type': 'password',
				'class': 'cbi-input-text',
				'style': 'width:100%;max-width:20em',
				'placeholder': '正規の SIM ロック解除コード (NCK)'
			});
			var featSelect = E('select', { 'class': 'cbi-input-select' }, [
				E('option', { 'value': '0', 'selected': (lk.perso_feature_code === 0) ? '' : null }, '0: GW_NETWORK'),
				E('option', { 'value': '1', 'selected': (lk.perso_feature_code === 1) ? '' : null }, '1: GW_NETWORK_SUBSET'),
				E('option', { 'value': '2', 'selected': (lk.perso_feature_code === 2) ? '' : null }, '2: GW_SERVICE_PROVIDER'),
				E('option', { 'value': '3', 'selected': (lk.perso_feature_code === 3) ? '' : null }, '3: GW_CORPORATE')
			]);
			children.push(E('div', { 'class': 'cbi-value', 'style': 'margin-top:1em' }, [
				E('label', { 'class': 'cbi-value-title' }, '対象ロック種別'),
				E('div', { 'class': 'cbi-value-field' }, [ featSelect ])
			]));
			children.push(E('div', { 'class': 'cbi-value' }, [
				E('label', { 'class': 'cbi-value-title' }, '解除コード'),
				E('div', { 'class': 'cbi-value-field' }, [ codeInput ])
			]));
			children.push(E('div', { 'style': 'margin-top:.6em' }, [
				E('button', {
					'class': 'cbi-button cbi-button-action',
					'click': ui.createHandlerFn(self, function() {
						var c = (codeInput.value || '').trim();
						if (!c) {
							ui.addNotification(null, E('p', {}, '解除コードを入力してください。'), 'warning');
							return;
						}
						return callLockUnlock(c, parseInt(featSelect.value, 10) || 0, 1).then(function(res) {
							if (res && res.error) {
								ui.addNotification(null, E('p', {}, res.error), 'warning');
							} else {
								ui.addNotification(null, E('p', {}, (res && res.note) || '解除コードを送信しました。'), 'info');
							}
							return Promise.all([ callLockGet(), callStatus() ]).then(function(r) {
								self.data.lock = r[0];
								self.data.status = r[1];
								self.redraw();
							});
						});
					})
				}, '正規解除コードを送信')
			]));
			children.push(E('div', { 'class': 'cbi-value-description' },
				'UIM_DEPERSONALIZATION (0x0029) で正規の SIM ロック解除コードを送信します。誤ったコードを繰り返すと回数制限により永久ロックされます。'));
		}

		return sbair5.section('SIM ロック (Personalization)', children);
	},

	apnSection: function() {
		var self = this;
		var a = this.data.apn || {};
		var e = a.entry || {};
		var children = [];

		if (!a.iccid) {
			return sbair5.section('APN', [ E('p', {}, 'SIM が読めないため設定できません。') ]);
		}

		var f = {};
		var field = function(key, label, value, ph, type) {
			f[key] = E('input', {
				'type': type || 'text',
				'class': 'cbi-input-text',
				'style': 'width:100%;max-width:24em',
				'value': value || '',
				'placeholder': ph || ''
			});
			return E('div', { 'class': 'cbi-value' }, [
				E('label', { 'class': 'cbi-value-title' }, label),
				E('div', { 'class': 'cbi-value-field' }, [ f[key] ])
			]);
		};

		children.push(sbair5.table([
			sbair5.row('対象の SIM', sbair5.mask(a.iccid)),
			sbair5.row('現在の WAN', (a.wan && a.wan.apn) ? a.wan.apn : null,
				a.applied ? '適用済み' : (e.apn ? '未適用' : null))
		]));

		children.push(field('label', '名前 (任意)', e.label, '例: Rakuten / SoftBank'));
		children.push(field('apn', 'APN', e.apn, '例: rakuten.jp'));

		f.auth = E('select', { 'class': 'cbi-input-select' },
			Object.keys(AUTH).map(function(k) {
				return E('option', { 'value': k,
					'selected': (String(e.auth || '0') === k) ? '' : null }, AUTH[k]);
			}));
		children.push(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '認証方式'),
			E('div', { 'class': 'cbi-value-field' }, [ f.auth ])
		]));

		f.iptype = E('select', { 'class': 'cbi-input-select' },
			Object.keys(IPTYPES).map(function(k) {
				return E('option', { 'value': k,
					'selected': (String(e.iptype || 'ipv4v6') === k) ? '' : null }, IPTYPES[k]);
			}));
		children.push(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, 'IP 種別'),
			E('div', { 'class': 'cbi-value-field' }, [ f.iptype ])
		]));

		children.push(field('username', 'ユーザ名', e.username));
		children.push(field('password', 'パスワード', e.password, '', 'password'));

		var save = function(apply) {
			return callApnSet(a.iccid, (f.apn.value || '').trim(),
				f.auth.value, (f.username.value || '').trim(),
				f.password.value || '', f.iptype.value, (f.label.value || '').trim()
			).then(function(res) {
				if (res && res.error) {
					ui.addNotification(null, E('p', {}, res.error), 'warning');
					return;
				}
				if (!apply)
					return self.reloadApn('保存しました。');
				return callApnApply().then(function(r) {
					if (r && r.error) {
						ui.addNotification(null, E('p', {}, r.error), 'warning');
						return;
					}
					return self.reloadApn(r.note || '適用しました。');
				});
			});
		};

		children.push(E('div', { 'style': 'margin-top:1em' }, [
			E('button', {
				'class': 'cbi-button cbi-button-action',
				'style': 'margin-right:.4em',
				'click': ui.createHandlerFn(self, function() { return save(true); })
			}, '保存して適用'),
			E('button', {
				'class': 'cbi-button cbi-button-neutral',
				'style': 'margin-right:.4em',
				'click': ui.createHandlerFn(self, function() { return save(false); })
			}, '保存のみ'),
			e.apn ? E('button', {
				'class': 'cbi-button cbi-button-negative',
				'click': ui.createHandlerFn(self, function() {
					return callApnDelete(a.iccid).then(function() {
						return self.reloadApn('削除しました。');
					});
				})
			}, '削除') : ''
		]));
		children.push(E('div', { 'class': 'cbi-value-description' },
			'保存先は /etc/sbair5/apns.json で、ICCID ごとに残ります。'));

		if (a.modem_profiles && a.modem_profiles.length) {
			var pRows = [ E('tr', { 'class': 'tr table-titles' }, [
				E('th', { 'class': 'th' }, 'Index'),
				E('th', { 'class': 'th' }, 'プロファイル名')
			]) ];
			a.modem_profiles.forEach(function(p) {
				pRows.push(E('tr', { 'class': 'tr' }, [
					E('td', { 'class': 'td left' }, String(p.index)),
					E('td', { 'class': 'td left' }, p.name || '-')
				]));
			});
			children.push(E('h4', { 'style': 'margin-top:1.5em' }, 'モデム内 WDS プロファイル'));
			children.push(sbair5.table(pRows));
		}

		var others = (a.entries || []).filter(function(x) { return x.iccid !== a.iccid; });
		if (others.length) {
			var rows = [ E('tr', { 'class': 'tr table-titles' }, [
				E('th', { 'class': 'th' }, 'ICCID'),
				E('th', { 'class': 'th' }, '名前'),
				E('th', { 'class': 'th' }, 'APN')
			]) ];
			others.forEach(function(x) {
				rows.push(E('tr', { 'class': 'tr' }, [
					E('td', { 'class': 'td left' }, sbair5.mask(x.iccid)),
					E('td', { 'class': 'td left' }, x.label || '-'),
					E('td', { 'class': 'td left' }, x.apn)
				]));
			});
			children.push(E('h4', { 'style': 'margin-top:1.5em' }, '他の SIM に保存済み'));
			children.push(sbair5.table(rows));
		}

		return sbair5.section('APN', children);
	},

	reloadApn: function(msg) {
		var self = this;
		return callApnStatus().then(function(a) {
			self.data.apn = a;
			self.redraw();
			if (msg)
				ui.addNotification(null, E('p', {}, msg), 'info');
		});
	},

	installer: function(disabled) {
		var self = this;
		var dl = this.data.dl || {};
		var busy = (dl.state === 'running');

		if (busy) {
			return sbair5.section('eSIM を追加', [
				E('div', { 'class': 'alert-message' }, [
					E('p', {}, [ E('strong', {}, 'インストール中: '), dl.step || '' ]),
					E('p', {}, 'SM-DP+ との通信が終わるまで 20〜30 秒かかります。')
				])
			]);
		}

		var code = E('input', {
			'type': 'text',
			'class': 'cbi-input-text',
			'style': 'width:100%;max-width:40em',
			'placeholder': 'LPA:1$rsp.example.com$MATCHING-ID'
		});
		var cc = E('input', {
			'type': 'text',
			'class': 'cbi-input-text',
			'style': 'width:100%;max-width:20em',
			'placeholder': '(要求される profile のみ)'
		});

		var children = [];
		if (dl.state === 'error')
			children.push(E('div', { 'class': 'alert-message warning' },
				'前回のインストールに失敗しました (' + (dl.step || '') + '): ' + (dl.message || '')));
		else if (dl.state === 'done')
			children.push(E('div', { 'class': 'alert-message' }, dl.message || 'インストールが完了しました。'));

		children.push(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, 'アクティベーションコード'),
			E('div', { 'class': 'cbi-value-field' }, [ code ])
		]));
		children.push(E('div', { 'class': 'cbi-value' }, [
			E('label', { 'class': 'cbi-value-title' }, '確認コード'),
			E('div', { 'class': 'cbi-value-field' }, [ cc ])
		]));
		children.push(E('div', {}, [
			E('button', {
				'class': 'cbi-button cbi-button-action',
				'disabled': disabled ? '' : null,
				'click': ui.createHandlerFn(self, function() {
					var v = (code.value || '').trim();
					if (!v) {
						ui.addNotification(null,
							E('p', {}, 'アクティベーションコードを入れてください。'), 'warning');
						return;
					}
					return callDownload(v, (cc.value || '').trim()).then(function(res) {
						if (res && res.error) {
							ui.addNotification(null, E('p', {}, res.error), 'warning');
							return;
						}
						self.data.dl = { state: 'running', step: '起動' };
						poll.add(self.watchDl, 3);
						self.redraw();
					});
				})
			}, 'インストール')
		]));

		return sbair5.section('eSIM を追加', children);
	},

	profileTable: function(list, disabled) {
		var self = this;
		if (!list || !list.length)
			return E('p', {}, 'profile がありません。');

		var rows = [ E('tr', { 'class': 'tr table-titles' }, [
			E('th', { 'class': 'th' }, 'ICCID'),
			E('th', { 'class': 'th' }, '状態'),
			E('th', { 'class': 'th' }, '事業者'),
			E('th', { 'class': 'th' }, '名前'),
			E('th', { 'class': 'th' }, '')
		]) ];

		list.forEach(function(p) {
			var on = (p.state === 'enabled');
			var btn = function(label, method, style) {
				return E('button', {
					'class': 'cbi-button ' + style,
					'style': 'margin-right:.4em',
					'disabled': disabled ? '' : null,
					'click': ui.createHandlerFn(self, function() {
						return self.confirmProfile(method, p);
					})
				}, label);
			};
			var label = p.nickname
				? E('strong', {}, p.nickname)
				: E('span', { 'style': 'opacity:.7' }, p.name || '-');

			rows.push(E('tr', { 'class': 'tr' }, [
				E('td', { 'class': 'td left' }, sbair5.mask(p.iccid)),
				E('td', { 'class': 'td left' }, stateBadge(p.state)),
				E('td', { 'class': 'td left' }, p.provider || '-'),
				E('td', { 'class': 'td left' }, [
					label, ' ',
					E('button', {
						'class': 'cbi-button cbi-button-neutral',
						'style': 'padding:0 .4em;margin-left:.3em',
						'title': '名前を付ける',
						'disabled': disabled ? '' : null,
						'click': ui.createHandlerFn(self, function() {
							return self.editNickname(p);
						})
					}, '✎')
				]),
				E('td', { 'class': 'td left' }, [
					on ? btn('無効化', 'esim_disable', 'cbi-button-neutral')
					   : btn('有効化', 'esim_enable', 'cbi-button-action'),
					btn('削除', 'esim_delete', 'cbi-button-negative')
				])
			]));
		});
		return sbair5.table(rows);
	},

	editNickname: function(p) {
		var self = this;
		var input = E('input', {
			'type': 'text',
			'class': 'cbi-input-text',
			'style': 'width:100%;max-width:24em',
			'value': p.nickname || '',
			'placeholder': p.name || '',
			'maxlength': '64'
		});
		return ui.showModal('profile の名前', [
			E('div', { 'class': 'cbi-value' }, [
				E('label', { 'class': 'cbi-value-title' }, '名前'),
				E('div', { 'class': 'cbi-value-field' }, [ input ])
			]),
			E('div', { 'class': 'right' }, [
				E('button', { 'class': 'cbi-button', 'click': ui.hideModal }, 'やめる'),
				' ',
				E('button', {
					'class': 'cbi-button cbi-button-action',
					'click': ui.createHandlerFn(self, function() {
						return callNickname(p.iccid, input.value || '').then(function(res) {
							ui.hideModal();
							if (res && res.error) {
								ui.addNotification(null, E('p', {}, res.error), 'warning');
								return;
							}
							return callStatus().then(function(st) {
								self.data.status = st;
								self.redraw();
							});
						});
					})
				}, '保存')
			])
		]);
	},

	confirmProfile: function(method, p) {
		var self = this;
		var label = { esim_enable: '有効化', esim_disable: '無効化', esim_delete: '削除' }[method];
		var body = [
			E('p', {}, [ E('strong', {}, p.nickname || p.name || p.iccid),
			             ' を' + label + 'します。' ])
		];
		if (method === 'esim_delete')
			body.push(E('div', { 'class': 'alert-message warning' }, '削除は取り消せません。'));

		return ui.showModal('profile の' + label, body.concat([
			E('div', { 'class': 'right' }, [
				E('button', { 'class': 'cbi-button', 'click': ui.hideModal }, 'やめる'),
				' ',
				E('button', {
					'class': 'cbi-button ' +
						(method === 'esim_delete' ? 'cbi-button-negative' : 'cbi-button-action'),
					'click': ui.createHandlerFn(self, function() {
						return callProfileOp(method, p.iccid).then(function(res) {
							ui.hideModal();
							if (res && res.error) {
								ui.addNotification(null, E('p', {}, res.error), 'warning');
								return;
							}
							return new Promise(function(resolve) {
								window.setTimeout(resolve, res && res.refresh_pending ? 4000 : 1000);
							}).then(function() {
								return callStatus().then(function(st) {
									self.data.status = st;
									self.redraw();
								});
							});
						});
					})
				}, label)
			])
		]));
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
