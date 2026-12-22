'use strict';
'require baseclass';

return baseclass.extend({
	parse: function(raw) {
		const bad = new Error('分享链接无效，请检查凭据、服务器、端口及编码。');
		const text = raw.trim();
		if (text.length > 4096 || /[\s\\]/.test(text) || /%(?![0-9a-f]{2})/i.test(text))
			throw bad;
		const match = /^tsubasa:\/\/([^@/?#]+)@(\[[0-9a-fA-F:]+\]|[a-zA-Z0-9.-]+):(\d{1,5})(?:\?([^#]*))?(?:#.*)?$/.exec(text);
		if (!match || +match[3] < 1 || +match[3] > 65535)
			throw bad;

		let password;
		try {
			password = decodeURIComponent(match[1]);
			decodeURIComponent(match[4] || '');
		} catch (e) { throw bad; }
		if (!password.trim() || /[\x00-\x1f\x7f]/.test(password))
			throw bad;
		const query = new URLSearchParams(match[4] || '');
		for (const key of query.keys()) {
			if (!['transport', 'obfs', 'sni'].includes(key) || query.getAll(key).length !== 1)
				throw new Error('链接包含未知或重复参数，请核对后手动填写。');
		}
		const transport = (query.get('transport') || '').toLowerCase();
		const obfs = (query.get('obfs') || '').toLowerCase();
		const sni = query.get('sni') || '';
		if (!['', 'udp', 'tcp'].includes(transport) || !['', 'none', 'tls'].includes(obfs) ||
		    (sni && (transport !== 'tcp' || !/^[\w.-]+$/.test(sni))))
			throw new Error('当前独立模式只导入 UDP / TCP 链接，SNI 只适用于 TCP，obfs 可为 none 或 tls。');
		return {
			host: match[2].replace(/^\[|\]$/g, ''), port: String(+match[3]), password,
			transport, obfs, sni, paths: '', fec: '', tcp: '', udp: ''
		};
	},

	preview: function(c, replacing) {
		const addr = c.host.includes(':') ? '[' + c.host + ']' : c.host;
		const value = (v) => ({ 'true': '开', 'false': '关', 'udp': 'UDP', 'tcp': 'TCP', 'auto': '自动',
			'none': '关闭', 'enabled': '开启，无前缀', 'tls': '开启，TLS 前缀', '': '核心默认' })[v || ''] || v;
		return [
			['服务器', addr + ':' + c.port], ['本地 SOCKS5', '127.0.0.1:' + c.listen],
			['凭据', replacing ? '将写入新凭据' : '保留现有凭据'],
			['传输', value(c.transport)], ['SNI', c.sni || '未设置'], ['混淆', value(c.obfs)],
			['路径数', value(c.paths)], ['FEC', value(c.fec)],
			['TCP 流', value(c.tcp)], ['UDP 流', value(c.udp)]
		];
	}
});
