'use strict';
'require baseclass';

function inRange(value, min, max) {
	return /^\d+$/.test(value) && String(+value) === value && +value >= min && +value <= max;
}

function hostname(value) {
	return value.length <= 253 && /[^0-9.]/.test(value) && value.split('.').every(part =>
		/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(part));
}

function host(value) {
	if (hostname(value)) return true;
	if (value.includes(':')) {
		if (!/^[0-9a-f:.]+$/i.test(value)) return false;
		try { return !!new URL('http://[' + value + ']/').hostname; }
		catch (e) { return false; }
	}
	const parts = value.split('.');
	return parts.length === 4 && parts.every(v => inRange(v, 0, 255));
}

return baseclass.extend({
	// Local form hints only. The backend still checks endpoint scope, core
	// compatibility, port ownership and revision under the operation lock.
	issues: function(c, password, saved, credential) {
		const errors = {};
		if (!host(c.host)) errors.host = '请输入域名、IPv4 或不带方括号的 IPv6 地址。';
		if (!inRange(c.port, 1, 65535)) errors.port = '服务器端口须为 1–65535，不能有前导零。';
		if (!inRange(c.listen, 1024, 65535)) errors.listen = '本地端口须为 1024–65535，不能有前导零。';
		if (!password && (!credential || c.host !== saved.host || c.port !== saved.port))
			errors.password = '新节点、端点变更或凭据缺失时须填写密码。';
		if (password && (!password.trim() || /[\x00-\x1f\x7f-\x9f]/.test(password) || new TextEncoder().encode(password).length > 1024))
			errors.password = '密码不能全为空白、含控制字符或超过 1024 字节。';
		if (c.sni && (!hostname(c.sni) || !['tcp', 'auto'].includes(c.transport)))
			errors.sni = 'SNI 须为域名，且只适用于 TCP 或自动模式。';
		if (c.paths && (!inRange(c.paths, 1, 16) || !['', 'udp'].includes(c.transport)))
			errors.paths = '路径数须为 1–16，仅适用于 UDP 或核心默认模式。';
		return errors;
	},

	exitReading: function(reply) {
		const labels = new Map([
			['match', '公网可达 · 与服务器 IPv4 一致'], ['different', '公网可达 · 与服务器 IPv4 不同'],
			['public', '公网可达 · 服务器不是公网 IPv4，未比对'], ['certificate', '证书校验失败，请检查系统时间和 CA'],
			['http', 'HTTPS 已响应，状态码非 200'], ['timeout', '请求超时'], ['invalid', '未取得有效公网 IPv4'], ['failed', '代理或 HTTPS 连接失败']
		]);
		const codes = [];
		const details = [['Cloudflare', reply.cloudflare], ['ipify', reply.ipify]].map(([name, reading]) => {
			const { code, ms } = reading || {};
			codes.push(code);
			const time = Number.isSafeInteger(ms) && ms >= 0 ? ' · ' + ms + ' ms' : '';
			return [name, (labels.get(code) || '结果未知') + time];
		});
		const count = codes.filter(c => ['match', 'different', 'public'].includes(c)).length;
		const different = codes.includes('different');
		const label = different ? '出口与服务器不同' : count === 0 ? '未能确认出口' : count === 1 ? '仅一项验证通过' :
			codes.every(c => c === 'match') ? '两项均与服务器一致' : '公网可达 · 未比对';
		return { label, details, ok: count === 2 && !different };
	},

	// Build the download from explicit booleans and numbers. No free-form RPC
	// text, event lines, config objects, route strings or form values allowed.
	report: function(s, captured, stale) {
		const report = { format: 'tsubasa-diagnostics-v1', captured, stale,
			core: !s.version ? 'missing' : (s.compatible ?? s.version === s.supported) ? 'compatible' : 'mismatch',
			configured: !!s.revision, configError: !!s.configError, remote: 'unknown' };
		for (const k of ['credential', 'boot', 'procd', 'registered', 'running', 'socks', 'pending', 'previous', 'openclash', 'linked'])
			report[k] = typeof s[k] === 'boolean' ? s[k] : null;
		for (const k of ['rssKiB', 'threads']) {
			const n = s.process && s.process[k];
			if (Number.isSafeInteger(n) && n >= 0) report[k] = n;
		}
		return report;
	}
});
