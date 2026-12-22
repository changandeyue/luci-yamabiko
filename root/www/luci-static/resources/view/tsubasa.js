'use strict';
'require view';
'require rpc';
'require ui';
'require poll';
'require tsubasa.link as link';
'require tsubasa.insights as insights';

function method(name, params) {
	return rpc.declare({ object: 'tsubasa', method: name, params: params || [], reject: true });
}

const status = method('status');
const routeCheck = method('routeCheck');
const exitCheck = method('exitCheck', ['revision', 'instance']);
const save = method('save', ['config', 'password', 'revision', 'apply']);
const rollbackPreview = method('rollbackPreview', ['revision']);
const rollback = method('rollback', ['revision', 'apply']);
const service = method('service', ['action']);
const purge = method('purge', ['revision', 'generation']);
const library = method('library');
const profile = method('profile', ['action', 'revision', 'generation', 'id', 'name', 'config', 'password', 'source', 'instance', 'apply']);
const coreInfo = method('coreInfo', ['target']);
const appCheck = method('appCheck');
const appInstall = method('appInstall', ['target']);
const coreFetch = method('coreFetch', ['target']);
const coreInstall = method('coreInstall', ['current', 'target']);
const coreCompatible = s => s.compatible ?? s.version === s.supported;
const clashInfo = method('clashInfo');
const clashPreview = method('clashPreview', ['parent']);
const clashApply = method('clashApply', ['parent', 'token']);
const clashDisable = method('clashDisable');
const text = (v) => document.createTextNode(String(v));
const note = (v) => E('p', { 'class': 'ts-note' }, text(v));
const warn = (v) => E('p', { 'class': 'ts-warning' }, text(v));
const heading = (v) => E('h3', { 'class': 'ts-heading' }, text(v));
const section = (...nodes) => E('div', { 'class': 'ts-block' }, nodes);
const clock = () => new Date().toTimeString().slice(0, 8);
const NODE_KEYS = new Set(['link', 'host', 'port', 'password', 'listen']);
const TRANSPORT_KEYS = new Set(['transport', 'sni', 'obfs', 'paths', 'fec', 'tcp', 'udp']);
const setClass = (el, cls) => el.setAttribute('class', cls);

function button(label, fn, style) {
	return E('button', { 'type': 'button', 'class': 'btn cbi-button ' + (style || ''), 'click': fn }, text(label));
}

function actions(...buttons) {
	return E('div', { 'class': 'ts-actions' }, buttons);
}

function rows(pairs) {
	return E('dl', { 'class': 'ts-rows' }, pairs.flatMap(([k, v]) => [E('dt', {}, text(k)), E('dd', {}, text(v))]));
}

function comparison(base, next, password, restoring = false) {
	const before = base.revision ? link.preview(base.config, false) : [];
	const after = link.preview(next, password);
	if (restoring) after[2][1] = '恢复上一版凭据';
	const pairs = after.map(([label, value], i) => {
		const old = before[i] && before[i][1];
		if (old && old !== value && i !== 2) return [label, old + ' → ' + value];
		return [label, value];
	});
	return rows(pairs);
}

function groupPicker(list, groups, current) {
	const parent = E('select', { id: 'ts-parent' });
	const count = E('label', { 'for': 'ts-parent' });
	const lowered = groups.map(name => [name, name.toLowerCase()]);
	function filter(query, selected) {
		const term = query.trim().toLowerCase();
		const matches = term ? lowered.filter(([, l]) => l.includes(term)).map(([n]) => n) : groups;
		count.textContent = '父组 · ' + matches.length + ' / ' + groups.length;
		parent.replaceChildren(E('option', { value: '' }, text(matches.length ? '请选择手选组' : '没有匹配的手选组')),
			...matches.map(name => E('option', { value: name }, text(name))));
		// Never silently select the first result, even for an exact match.
		parent.value = matches.includes(selected) ? selected : '';
	}
	filter('', current);
	if (groups.length > 5) list.push(E('div', { 'class': 'ts-field' }, [
		E('label', { 'for': 'ts-search' }, text('筛选父组')),
		E('input', { id: 'ts-search', type: 'search', autocomplete: 'off', placeholder: '输入组名关键词',
			input: e => filter(e.target.value, parent.value) })
	]));
	list.push(E('div', { 'class': 'ts-field' }, [count, parent]));
	return parent;
}

function confirmAction(title, content, label, run) {
	ui.showModal(title, [content, actions(button('取消', () => ui.hideModal()),
		button(label, () => { ui.hideModal(); return run(); }, 'cbi-button-apply'))]);
}

return view.extend({
	handleSave: null,
	handleSaveApply: null,
	handleReset: null,
	load: function() { return status(); },

	render: function(initial) {
		const writable = L.hasViewPermission();
		const fields = {}, hints = {}, fieldRows = {};
		const draft = E('div', { 'class': 'ts-draft' });
		const sync = E('small', { 'class': 'ts-sync' });
		const counters = E('span', { 'class': 'ts-counters' });
		const stale = E('div', { 'role': 'status' });
		let baseline = initial, latest = initial, captured, paused = false, failed = false, validating = false;
		let updateSelection, draftDirty = false, activeTab = 0;
		let metricsKey, overviewKey, diagKey, dirtyOverview = true, dirtyDiag = true, lastCounters = '', lastStale = false, lastLinkStopped = false;
		let resetPasswordPeek;
		const metricSlots = Array.from({ length: 4 }, () => {
			const label = E('small');
			const value = E('strong');
			const card = E('div', { 'class': 'ts-card' }, [label, value]);
			return { card, label, value };
		});
		const metrics = E('div', { 'class': 'ts-metrics' }, metricSlots.map(s => s.card));
		const overview = E('div', { 'class': 'ts-page' });
		const diagnostics = E('div', { 'class': 'ts-page' });
		const routeResult = E('p', { 'role': 'status' });
		let checkedRevision, lastExit, probing = false;
		const clash = E('div', { 'class': 'ts-page' });
		const linkWarning = E('div');
		const clashFeedback = E('p', { 'role': 'status', 'aria-live': 'polite' });
		const feedback = E('p', { 'role': 'status', 'aria-live': 'polite' });
		const panel = E('fieldset', { 'class': 'cbi-section' });
		let revision = initial.revision, busy = false, sequence = 0, clashSequence = 0;
		const lastFieldInvalid = {}, lastFieldHint = {};
		let lastDraftText = '', lastDraftDirty = null, lastNodeTabCls = '', lastTransportTabCls = '';
		const tabButtons = [];

		function updateSyncClass() {
			setClass(sync, 'ts-sync' + (failed ? ' ts-stale' : paused ? ' ts-paused' : ''));
		}

		function fill(s) {
			revision = s.revision;
			baseline = s;
			validating = false;
			for (const key of Object.keys(fields))
				fields[key].value = ['link', 'password'].includes(key) ? '' : s.config[key] || (key === 'listen' ? '10808' : '');
			if (resetPasswordPeek) resetPasswordPeek();
			fields.password.placeholder = s.credential ? '留空沿用原密码；更换服务器或端口时请重新填写' : '请输入服务器设置的密码';
			updateDraft();
		}

		async function operate(fn, output = feedback) {
			if (busy) return;
			busy = panel.disabled = true;
			sequence++;
			output.textContent = '正在处理…';
			try {
				await fn();
			} catch (e) {
				output.textContent = '未能确认操作结果，请刷新后检查 rpcd 服务和权限。';
			} finally {
				busy = panel.disabled = false;
				if (output === feedback && output.textContent) output.scrollIntoView?.({ block: 'nearest' });
			}
		}

		function run(fn, message, reset) {
			return operate(async () => {
				const reply = await fn();
				const committed = reply.saved || (!reply.error && reset);
				if (committed) fields.password.value = fields.link.value = '';
				feedback.textContent = reply.error || (reply.unchanged ? '配置无变化，保留原回退记录。' : '') + message;
				try {
					const s = await status();
					if (committed) fill(s);
					display(s);
				} catch (e) {
					markStale();
				}
			});
		}

		function control(label, action) {
			const submit = () => run(() => service(action), '服务请求已提交，请查看进程和握手状态。');
			if (!['restart', 'stop'].includes(action)) return button(label, submit);
			return button(label, () => confirmAction(label + ' Tsubasa？', E('div', {}, [
				warn('现有代理连接会中断。不会重启 OpenClash，也不会自动切换节点。'),
				note(action === 'restart' ? '将使用已保存的配置，未保存的修改不会生效。' : '如果已选择 Tsubasa，请先手动切回其他节点。')
			]), '确认' + label, submit), action === 'stop' ? 'cbi-button-negative' : '');
		}

		function canProbe(s) {
			return writable && s.revision && s.instance && s.running && s.socks && !s.pending && !s.configError;
		}

		function probeButton(s) {
			return button('检测公网出口', () => confirmAction('通过 Tsubasa 检测公网出口？', E('div', {}, [
				note('使用当前运行的客户端，不读取表单草稿。通过本地 SOCKS5 各访问一次 Cloudflare 和 ipify 的 HTTPS 服务，两个服务会看到代理出口地址。'),
				note('地址仅在路由器上比对。不会切换 OpenClash 节点，不检测 LAN 透明代理，也不会定时重测。')
			]), '开始检测', () => operate(async () => {
				if (failed || !canProbe(latest) || latest.revision !== s.revision || latest.instance !== s.instance) {
					feedback.textContent = '客户端状态已变化，请刷新后再检测。';
					return;
				}
				feedback.textContent = '正在通过本地 SOCKS5 检测两个 HTTPS 出口服务…';
				lastExit = null;
				probing = true;
				renderMetrics(latest);
				showOverview(latest);
				showDiagnostics(latest);
				try {
					const reply = await exitCheck(s.revision, s.instance);
					if (reply.state === 'complete') {
						lastExit = { ...insights.exitReading(reply), at: new Date().toLocaleString(), revision: s.revision, instance: s.instance };
						feedback.textContent = '';
					} else feedback.textContent = reply.state === 'unavailable' ? '检测忙或客户端未就绪，请稍后重试。' : '未能确认当前运行版本与端口，请刷新后再检测。';
				} finally {
					probing = false;
					metricsKey = overviewKey = diagKey = undefined;
					try { display(await status()); }
					catch (e) { lastExit = null; markStale(); renderMetrics(latest); showOverview(latest); showDiagnostics(latest); }
				}
			})), 'cbi-button-apply');
		}

		function renderMetrics(s) {
			const cards = [
				['核心进程', !s.procd ? '未知' : s.running ? '运行中' : s.registered ? '等待重试或已退出' : '已停止', s.running, !s.procd || s.registered && !s.running, !!s.running],
				['本地 SOCKS5', s.socks ? '127.0.0.1:' + s.port : s.port ? '握手失败' : '未监听', s.socks, s.running && !s.socks, false],
				lastExit ? ['上次出口检测', lastExit.label, lastExit.ok, !lastExit.ok, false] : ['公网出口', probing ? '正在检测…' : '未检测', false, false, false],
				['OpenClash', s.linked ? '生成配置已注入' : s.openclash ? '未注入' : '未检测到', s.linked, false, false]
			];
			const nextKey = JSON.stringify(cards);
			if (nextKey === metricsKey) return;
			metricsKey = nextKey;
			for (let i = 0; i < 4; i++) {
				const [name, value, ok, problem, live] = cards[i];
				const slot = metricSlots[i];
				setClass(slot.card, 'ts-card' + (problem ? ' ts-alert' : ok ? ' ts-ok' : '') + (live ? ' ts-live' : ''));
				slot.label.textContent = name;
				slot.value.textContent = value;
			}
		}

		function showOverview(s) {
			dirtyOverview = false;
			const config = s.config;
			const details = section(heading('客户端'), rows([
				['yamabiko', s.version || '未安装或不可执行'],
				['已保存的服务器', s.revision ? config.host + ' · ' + config.port : '未配置'],
				['传输方式', (config.transport || '').toUpperCase() || '核心默认'],
				['节点库', (s.nodeCount || 0) + ' 个备用或已收藏节点'],
				['开机自启', s.boot ? '已启用' : '已关闭']
			]), counters);
			if (writable && (s.revision || s.registered)) {
				const controls = [];
				if (s.revision && s.procd) controls.push(s.running ? control('重启', 'restart') : control('启动', 'start'));
				if (s.registered || s.running) controls.push(control('停止', 'stop'));
				if (s.revision) controls.push(s.boot ? control('关闭自启', 'disable') : control('开启自启', 'enable'));
				details.append(actions(...controls));
			}
			const summary = [heading('状态提示')];
			if (!s.procd) summary.push(warn('无法确认 procd 状态，请检查服务管理器。'));
			if (!coreCompatible(s)) summary.push(warn('核心缺失或版本不受支持，请检查「内核」页。'));
			if (s.libraryError) summary.push(warn('节点库校验失败，未覆盖原文件。'));
			if (s.configError) summary.push(warn(s.configError));
			else if (!s.revision) summary.push(note('在「节点」填写服务器信息或导入分享链接，再核对传输参数。'));
			else if (!s.credential) summary.push(warn('凭据缺失，请在节点页重新填写。'));
			if (s.pending) summary.push(warn('运行中的配置与已保存版本不同，重启客户端后生效。'));
			if (lastExit) summary.push((lastExit.ok ? note : warn)('出口检测 · ' + lastExit.at + ' · ' + lastExit.label + '。详情见「诊断」。'));
			else if (s.socks) summary.push(note('本地握手成功不代表公网可达。出口检测仅在手动确认后进行。'));
			else if (s.running) summary.push(warn('本地代理尚未就绪。若持续失败，请查看诊断事件。'));
			else if (s.procd && s.revision) summary.push(note(s.registered ? '进程不在运行，请查看诊断事件。' : '客户端已停止，启动后可检查本地握手。'));
			if (s.linkMessage) summary.push(note('OpenClash：' + s.linkMessage));
			const stopped = s.linked && s.procd && !s.running;
			const warning = '客户端已停止。Tsubasa 节点仍在，选中后不可用。';
			if (stopped) summary.push(warn(warning));
			if (s.events) {
				const firstLine = s.events.split('\n', 1)[0];
				if (firstLine) summary.push(E('div', { 'class': 'ts-event-latest' }, [E('small', {}, text('最近事件')), E('span', {}, text(firstLine))]));
			}
			summary.push(actions(...(canProbe(s) ? [probeButton(s)] : []), button(s.revision ? '查看节点' : '配置节点', () => select(1)), button('选择节点', () => select(5)), button('查看诊断', () => select(4))));
			overview.replaceChildren(E('div', { 'class': 'ts-split' }, [details, section(...summary)]));
		}

		function showRollback() {
			if (revision !== latest.revision) { feedback.textContent = '配置已改变，请先重新载入。'; return; }
			const rev = revision;
			return operate(async () => {
				const result = await rollbackPreview(rev);
				feedback.textContent = result.error || '';
				if (result.error) return;
				confirmAction('恢复上一版配置？', E('div', {}, [
					note('当前 → 上一版。仅替换保存值和凭据，不重启服务。'),
					comparison(baseline, result.config, false, true), warn('确认后将丢弃表单中尚未保存的修改。')
				]), '确认恢复', () => run(() => rollback(rev, false), '已恢复，下次启动客户端时生效。', true));
			});
		}

		function downloadReport() {
			const data = insights.report(latest, captured, failed);
			const blob = new Blob([JSON.stringify(data, null, 2) + '\n'], {type: 'application/json'});
			const url = URL.createObjectURL(blob);
			const anchor = E('a', { href: url, download: 'tsubasa-diagnostics.json' });
			anchor.click();
			setTimeout(() => URL.revokeObjectURL(url), 1000);
		}

		function showDiagnostics(s) {
			dirtyDiag = false;
			const probe = [heading('公网出口 · 手动检测')];
			if (probing) probe.push(note('正在等待 Cloudflare 和 ipify 的 HTTPS 响应…'));
			else if (lastExit) {
				probe.push((lastExit.ok ? note : warn)(lastExit.at + ' · ' + lastExit.label), rows(lastExit.details),
					note('耗时包含 SOCKS5、TLS 和响应读取，不是节点延迟。出口不同可能与 NAT 或多出口有关。'));
			} else probe.push(note('尚未检测。仅验证本次 HTTPS 请求，不代表持续在线或 OpenClash 分流结果。'));
			if (canProbe(s)) probe.push(actions(probeButton(s)));
			else probe.push(note(writable ? '请先启动客户端，确保已应用保存的配置并通过本地握手。' : '只读模式不能发起公网检测。'));
			const diag = [section(...probe), section(heading('本机检查'), rows([
				['核心版本', coreCompatible(s) ? '匹配 ' + s.version : '不匹配或缺失'],
				['配置', s.configError || (!s.revision ? '未配置' : s.credential ? '已保存，凭据存在' : '缺少凭据')]
			]), actions(button('检查服务器路由', () => operate(async () => {
				const result = await routeCheck();
				checkedRevision = result.revision;
				routeResult.textContent = clock() + ' · ' + (result.message || '未能确认服务器路由。');
			}, routeResult)), button('下载脱敏报告', downloadReport)), routeResult,
			note('报告仅包含本机状态快照和资源计数，不含手动检测结果、地址、端口、凭据、组名、路由或事件原文。')),
			section(heading('最近的管理事件'), E('pre', { 'class': 'ts-log' }, text(s.events || '暂无记录')))];
			if (writable) {
				const controls = [];
				if (s.previous) controls.push(button('恢复上一版', showRollback));
				controls.push(button('清除节点和凭据', () => {
					if (revision !== s.revision) { feedback.textContent = '配置已改变，请先重新载入。'; return; }
					confirmAction('清除所有本地配置', warn('须先停止服务。此操作会关闭自启，删除当前和上一版节点、全部收藏、订阅链接、凭据与事件记录。'),
						'确认清除', () => run(() => purge(s.revision, s.libraryGeneration || ''), '已清除。', true));
				}, 'cbi-button-negative'));
				diag.push(section(heading('恢复与清理'), actions(...controls)));
			}
			diagnostics.replaceChildren(...diag);
		}

		function markStale() {
			failed = true;
			sync.textContent = '状态更新失败，当前为上次读数。';
			updateSyncClass();
			if (updateSelection) updateSelection();
		}

		function display(s) {
			latest = s;
			const recovered = failed;
			failed = false;
			captured = new Date().toISOString();
			sync.textContent = '更新于 ' + clock();
			updateSyncClass();
			const { process, ...rest } = s;
			const stats = [];
			if (process && Number.isFinite(process.rssKiB)) stats.push('常驻内存 ' + (process.rssKiB / 1024).toFixed(1) + ' MiB');
			if (process && Number.isInteger(process.threads)) stats.push(process.threads + ' 个线程');
			const counterText = stats.join('  ·  ');
			if (counterText !== lastCounters) {
				lastCounters = counterText;
				counters.textContent = counterText;
			}
			if (s.revision !== checkedRevision) routeResult.textContent = '';
			const isStale = s.revision !== revision;
			if (isStale !== lastStale) {
				lastStale = isStale;
				if (isStale) stale.replaceChildren(warn('配置已在其他窗口修改，当前表单仍保留原值。'), actions(button('重新载入', reloadForm)));
				else stale.replaceChildren();
			}
			const isLinkStopped = !!(s.linked && s.procd && !s.running);
			if (isLinkStopped !== lastLinkStopped) {
				lastLinkStopped = isLinkStopped;
				linkWarning.replaceChildren(...(isLinkStopped ? [warn('客户端已停止。Tsubasa 节点仍在，选中后不可用。')] : []));
			}
			// Keep control focus, event text selection and the draft intact on routine polls.
			if (lastExit && (!canProbe(s) || lastExit.revision !== s.revision || lastExit.instance !== s.instance)) lastExit = null;
			renderMetrics(s);
			const nextOverviewKey = JSON.stringify([rest.config, rest.revision, rest.credential, rest.version, rest.supported,
				rest.compatible, rest.libraryError, rest.nodeCount, rest.running, rest.registered, rest.procd, rest.instance,
				rest.port, rest.socks, rest.pending, rest.configError, rest.openclash, rest.boot, rest.linked, rest.linkMessage,
				rest.events ? rest.events.split('\n', 1)[0] : '', lastExit, probing]);
			const nextDiagKey = JSON.stringify([rest.revision, rest.previous, rest.credential, rest.version, rest.supported,
				rest.compatible, rest.running, rest.registered, rest.procd, rest.instance, rest.socks, rest.pending,
				rest.configError, rest.events, rest.libraryGeneration, lastExit, probing]);
			if (updateSelection && (recovered || nextOverviewKey !== overviewKey || nextDiagKey !== diagKey)) updateSelection();
			if (nextOverviewKey !== overviewKey) {
				overviewKey = nextOverviewKey;
				if (activeTab === 0) showOverview(s);
				else dirtyOverview = true;
			}
			if (nextDiagKey !== diagKey) {
				diagKey = nextDiagKey;
				if (activeTab === 4) showDiagnostics(s);
				else dirtyDiag = true;
			}
		}

		function changeClash(fn) {
			return operate(async () => {
				const reply = await fn();
				await Promise.all([refreshClash(), status().then(display, () => {
					markStale();
				})]);
				if (reply.error || !reply.ok) clashFeedback.textContent = reply.error || reply.message || '联动操作失败，请刷新后重试。';
				else clashFeedback.textContent = reply.message || '已更新联动设置。请手动重启 OpenClash 以重新生成配置，再核对选择。';
			}, clashFeedback);
		}

		function previewClash(parent) {
			if (!parent) { clashFeedback.textContent = '请选择一个手选组作为父组。'; return; }
			return operate(async () => {
				const result = await clashPreview(parent);
				if (result.error) { clashFeedback.textContent = result.error; return; }
				clashFeedback.textContent = '';
				const content = E('div', {}, [rows([['父组', parent]]), E('pre', { 'class': 'ts-preview' }, text(result.summary || ''))]);
				if (result.message) content.append(note(result.message));
				if (!result.ready || !result.token || !result.summary) {
					ui.showModal('暂不能应用联动', [content, actions(button('关闭', () => ui.hideModal()))]);
					return;
				}
				content.append(note('防回环只作用于 tsubasa 服务账户，不改变其他应用访问同一 VPS 的策略。应用后请手动重启 OpenClash，再启动客户端、刷新检查防护，最后选择 Tsubasa。'));
				const label = result.isolationCount ? '确认隔离 ' + result.isolationCount + ' 个自动组并联动' : '确认应用联动';
				confirmAction('联动变更预览', content, label, () => changeClash(() => clashApply(parent, result.token)));
			}, clashFeedback);
		}

		function displayClash(info) {
			const list = [heading('OpenClash 联动')];
			const controls = [button('刷新联动状态', refreshClash)];
			if (!info.installed) {
				list.push(note('未检测到 OpenClash。独立模式仍可使用本地 SOCKS5。'));
			} else {
				const groups = info.groups || [];
				const selection = new Map([['selected', '已直接选中 Tsubasa'], ['other', '已有 Tsubasa，当前未直接选中'],
					['mismatch', '运行中的父组、子组或节点与联动结构不符']]);
				list.push(rows([
					['联动设置', info.enabled ? '已启用 · ' + info.parent : '未启用'],
					['生成脚本入口', info.hook ? '已检测到接入行，未验证实际执行' : '未接入 · 可先预览副本'],
					['生成配置', (info.active ? '已注入' : '未注入') + (info.source ? ' · ' + info.source : '')],
					['父组当前选择', info.enabled ? (selection.get(info.selection) || '未知 · 无法核实控制器状态') + ' · ' + clock() : '未启用联动'],
					['本地 SOCKS5', info.port ? '127.0.0.1:' + info.port : '未配置'],
					['路由器本机代理', info.selfProxy === '1' ? '已开启' : info.selfProxy === '0' ? '已关闭' : '未知'],
					['端点路由', info.route || '未验证'], ['防回环（刷新时）', info.guard || '未验证'],
					['公网出口', '计数器仅代表本机规则命中，出口检测结果见「诊断」。'], ['兼容性检查', info.ready ? '通过' : '未通过']
				]), linkWarning);
				if (info.enabled) list.push(note('父组选择只在打开此页或刷新联动状态时读取。直接选中不代表所有流量都经过 Tsubasa。'));
				if (info.isolationCount) list.push(warn('检测到 ' + info.isolationCount + ' 个自动收录组（include-all）。预览将列出精确排除新节点的组，保留原过滤条件；自动组不可用作父组。'));
				if (info.message) list.push(note(info.message));
				for (const reason of info.blockers || []) list.push(warn(reason));
				if (!info.hook) list.push(note('尚未接入。请先核对以上检查结果。仅在满足联动条件后，保留现有自定义覆写脚本，在最终生成阶段的 exit 0 前单独加入以下一行，然后刷新。插件不会修改脚本。'),
					E('pre', {}, text('[ ! -x /usr/libexec/tsubasa-hook ] || /usr/libexec/tsubasa-hook "$1"')));
				list.push(note('仅豁免 tsubasa 账户到 VPS 指定端口的 TCP/UDP，不添加 DIRECT，不修改订阅、不重载服务、不切换选项。首次联动前先停止客户端；变更后请手动重启 OpenClash，再启动客户端。运行检查失败会停止客户端。'));
				if (info.enabled && !groups.includes(info.parent)) list.push(note('联动暂停：原父组不可用，请重选父组。'));
				if (!groups.length) list.push(note('未找到可用的手选组。请检查生成配置后刷新。'));
				else if (writable) {
					const parent = groupPicker(list, groups, info.parent);
					controls.unshift(button(info.enabled ? '预览并重新应用' : '预览联动', () => previewClash(parent.value), 'cbi-button-apply'));
				}
			}
			if (!writable) list.push(note('只读模式'));
			else if (info.enabled || info.active) controls.push(button('解除联动', () => confirmAction('解除 OpenClash 联动？',
				note('请先在 OpenClash 切回其他节点，并停止 Tsubasa。解绑将移除本插件的防回环规则，请手动重启 OpenClash 后再独立启动。'),
				'确认解绑', () => changeClash(clashDisable)), 'cbi-button-negative'));
			clash.replaceChildren(section(...list), actions(...controls));
		}

		async function refreshClash() {
			const token = ++clashSequence;
			clashFeedback.textContent = '';
			clash.replaceChildren(note('正在检查 OpenClash…'));
			try {
				const info = await clashInfo();
				if (token === clashSequence) displayClash(info);
			} catch (e) {
				if (token === clashSequence) clash.replaceChildren(note('无法读取 OpenClash 状态，请检查 rpcd 服务和权限。'),
					actions(button('重试', refreshClash)));
			}
			if (token === clashSequence) clash.append(clashFeedback);
		}

		function field(key, label, options, hint, extra) {
			const id = 'ts-' + key;
			const attrs = { 'id': id, 'disabled': writable ? null : 'disabled', 'autocomplete': 'off', 'spellcheck': 'false',
				'aria-describedby': id + '-hint', 'input': updateDraft };
			if (['listen', 'port', 'paths'].includes(key)) attrs.inputmode = 'numeric';
			if (extra && extra.keydown) attrs.keydown = extra.keydown;
			const elem = fields[key] = options ? E('select', attrs, options.map(([k, v]) => E('option', { value: k }, text(v)))) :
				E('input', Object.assign(attrs, { 'type': ['password', 'link'].includes(key) ? 'password' : 'text', 'placeholder': hint || '' }));
			hints[key] = E('small', { 'id': id + '-hint', 'class': 'ts-error' });
			let controlNode = elem;
			if (key === 'password' && writable) {
				const peek = E('button', { 'type': 'button', 'class': 'ts-peek', 'aria-label': '显示或隐藏密码', 'click': () => {
					const show = elem.type === 'password';
					elem.type = show ? 'text' : 'password';
					peek.textContent = show ? '隐藏' : '显示';
				} }, text('显示'));
				resetPasswordPeek = () => { elem.type = 'password'; peek.textContent = '显示'; };
				controlNode = E('div', { 'class': 'ts-control' }, [elem, peek]);
			}
			const row = fieldRows[key] = E('div', { 'class': 'ts-field' }, [E('label', { 'for': id }, text(label)), E('div', {}, [controlNode, hints[key]])]);
			return row;
		}

		function settings() {
			const c = {};
			for (const key of Object.keys(fields)) {
				if (key !== 'password' && key !== 'link') c[key] = fields[key].value.trim();
			}
			return c;
		}

		function updateDraft() {
			const c = settings();
			const changes = Object.keys(c).filter(k => c[k] !== (baseline.config[k] || (k === 'listen' ? '10808' : '')));
			if (fields.password.value) changes.push('password');
			draftDirty = !!(fields.link.value || changes.length);
			const draftText = fields.link.value ? '有待解析的分享链接' : changes.length ? changes.length + ' 项修改未保存' : '暂无修改';
			if (draftText !== lastDraftText) {
				lastDraftText = draftText;
				draft.textContent = draftText;
			}
			if (draftDirty !== lastDraftDirty) {
				lastDraftDirty = draftDirty;
				setClass(draft, 'ts-draft' + (draftDirty ? ' ts-dirty' : ''));
			}
			const errors = validating ? insights.issues(c, fields.password.value, baseline.config, baseline.credential) : {};
			let nodeDraft = !!fields.link.value, transportDraft = false, nodeErr = false, transportErr = false;
			for (const key of changes) {
				if (NODE_KEYS.has(key)) nodeDraft = true;
				if (TRANSPORT_KEYS.has(key)) transportDraft = true;
			}
			for (const key of Object.keys(fields)) {
				const invalid = !!errors[key];
				const msg = errors[key] || '';
				if (invalid) {
					if (NODE_KEYS.has(key)) nodeErr = true;
					if (TRANSPORT_KEYS.has(key)) transportErr = true;
				}
				if (lastFieldInvalid[key] !== invalid) {
					lastFieldInvalid[key] = invalid;
					fields[key].setAttribute('aria-invalid', String(invalid));
				}
				if (lastFieldHint[key] !== msg) {
					lastFieldHint[key] = msg;
					hints[key].textContent = msg;
				}
			}
			if (fieldRows.sni) setClass(fieldRows.sni, 'ts-field' + (c.transport === 'udp' ? ' ts-dim' : ''));
			if (fieldRows.paths) setClass(fieldRows.paths, 'ts-field' + (['tcp', 'auto'].includes(c.transport) ? ' ts-dim' : ''));
			if (tabButtons[1]) {
				const cls = 'btn cbi-button ' + (nodeErr ? 'ts-has-error' : nodeDraft ? 'ts-has-draft' : '');
				if (cls !== lastNodeTabCls) { lastNodeTabCls = cls; setClass(tabButtons[1], cls); }
			}
			if (tabButtons[2]) {
				const cls = 'btn cbi-button ' + (transportErr ? 'ts-has-error' : transportDraft ? 'ts-has-draft' : '');
				if (cls !== lastTransportTabCls) { lastTransportTabCls = cls; setClass(tabButtons[2], cls); }
			}
			return errors;
		}

		function reloadForm() {
			confirmAction('重新载入已保存的配置？', note('丢弃表单修改，清空输入的密码和分享链接。不会更改路由器。'), '确认载入', () => operate(async () => {
				const s = await status();
				fill(s);
				display(s);
				feedback.textContent = '已载入最新保存值。';
			}));
		}

		function importLink() {
			try {
				const data = link.parse(fields.link.value);
				for (const key of Object.keys(data)) fields[key].value = data[key];
				fields.link.value = '';
				updateDraft();
				feedback.textContent = '已导入，尚未保存。请在「传输」中核对纠错和流模式。';
			} catch (e) { feedback.textContent = e.message; }
		}

		function preview(apply) {
			if (fields.link.value) { feedback.textContent = '请先解析或清空分享链接。'; return; }
			if (revision !== latest.revision) { feedback.textContent = '配置已改变，请先重新载入。'; return; }
			validating = true;
			const errors = updateDraft();
			const first = Object.keys(errors)[0];
			if (first) {
				select(['paths', 'sni'].includes(first) ? 2 : 1);
				feedback.textContent = '请先修正标出的 ' + Object.keys(errors).length + ' 项设置。';
				fields[first].focus?.();
				return;
			}
			const c = settings(), password = fields.password.value, rev = revision;
			feedback.textContent = '';
			confirmAction(rev ? '替换当前保存值？' : '确认新节点', E('div', {}, [
				note(rev ? '已保存 → 本次设置。无箭头的参数保持不变。' : '请确认服务器和传输参数。'),
				comparison(baseline, c, !!password),
				apply ? warn('将启动或重启客户端，现有连接会中断。') : note('仅保存，下次启动时生效。')]),
				apply ? '保存并应用' : '确认保存', () => run(() => save(c, password, rev, apply),
					apply ? '已保存并请求启动，请查看概览。' : '已保存，未重启服务。', true));
		}

		const libraryPage = E('div', { 'class': 'ts-page' }), corePage = E('div', { 'class': 'ts-page' });
		const alias = E('input', { id: 'ts-alias', type: 'text', maxlength: 48, autocomplete: 'off', placeholder: '例如：东京 · 主线' });
		const subscription = E('input', { id: 'ts-subscription', type: 'password', maxlength: 4096, spellcheck: 'false', autocomplete: 'new-password', placeholder: 'https://…' });
		let librarySequence = 0, coreSequence = 0, libraryQuery = '', librarySource = 0;

		function editLibrary(book, action, options = {}) {
			return operate(async () => {
				const changing = action === 'select';
				if (changing && (libraryChanged(book) || (options.apply &&
					(!latest.procd || options.running !== latest.running || options.instance !== latest.instance || (!latest.running && latest.registered))))) {
					feedback.textContent = '配置或进程已改变，请刷新后重新选择。';
					return;
				}
				if (action === 'subscribe') feedback.textContent = '正在通过 HTTPS 获取并校验订阅…';
				const result = await profile(action, book.revision, book.generation || '', options.id || '', options.name || '',
					options.config || {}, options.password || '', options.source || '', options.apply ? (options.running ? options.instance : 'stopped') : '', !!options.apply);
				if (!result.saved && !result.ok) { feedback.textContent = result.error || '节点库操作失败，请刷新后重试。'; return; }
				if (action === 'subscribe' || action === 'clear') subscription.value = '';
				if (action === 'add' || result.saved) fields.password.value = fields.link.value = '';
				if (['add', 'clear', 'subscribe'].includes(action)) { libraryQuery = ''; librarySource = 0; }
				if (action === 'add') { alias.value = ''; updateDraft(); }
				feedback.textContent = result.error || (changing ? (options.apply ? '已切换，启动请求已提交，请检查握手和出口。' : '已切换保存值，下次启动客户端时生效。') :
					action === 'subscribe' ? '订阅更新完成，导入 ' + result.count + ' 个节点，跳过 ' + (result.skipped || 0) + ' 个其他协议节点。当前配置未改变。' : '节点库已更新，当前配置未改变。');
				try {
					const s = await status();
					if (result.saved) fill(s);
					display(s);
				} catch (e) { markStale(); }
				if (action === 'add') await select(5);
				else await refreshLibrary();
			});
		}

		function collectDraft() {
			const name = alias.value.trim(), password = fields.password.value;
			if (fields.link.value || !name || !password) {
				feedback.textContent = '请先解析分享链接，填写名称和独立密码。保存现有配置请用「节点库 → 收藏当前」。';
				return;
			}
			const config = settings(), { revision, libraryGeneration: generation } = latest;
			config.listen = latest.config.listen || '10808';
			const errors = insights.issues(config, password, {}, false);
			if (Object.keys(errors).length) { feedback.textContent = Object.values(errors)[0]; return; }
			confirmAction('加入手动节点？', E('div', {}, [rows([['名称', name], ...link.preview(config, true)]),
				note('仅保存到节点库，不替换当前配置。所有节点共用当前本地端口。')]), '确认加入',
				() => editLibrary({ revision, generation }, 'add', { name, config, password }));
		}

		function libraryChanged(book) {
			return failed || revision !== book.revision || latest.revision !== book.revision ||
				(latest.libraryGeneration != null && latest.libraryGeneration !== book.generation);
		}

		function chooseProfile(book, item) {
			if (libraryChanged(book)) { feedback.textContent = '节点库或保存值已改变，请刷新节点库并重新载入配置。'; feedback.scrollIntoView?.({ block: 'nearest' }); return; }
			const controls = [button('取消', () => ui.hideModal())];
			const { running, instance } = latest;
			const choose = apply => { ui.hideModal(); return editLibrary(book, 'select', { id: item.id, apply, running, instance }); };
			const linked = book.linked || latest.linked;
			const blocked = linked && (!latest.procd || latest.running || latest.registered);
			const preview = link.preview(item.config, true);
			const content = [rows([['当前保存', book.revision ? link.preview(latest.config, false)[0][1] : '未配置'],
				['切换到', item.name + ' · ' + (item.remote ? '订阅' : '手动')], preview[0], preview[3], preview[5], preview[1]]),
				E('details', {}, [E('summary', {}, text('更多传输参数')), rows([preview[4], ...preview.slice(6)])]),
				note('使用此节点的独立凭据，请核对目标地址。未入库的原配置会自动收藏。')];
			if (draftDirty) content.push(warn('切换会丢弃未保存的表单修改。'));
			if (linked) content.push((blocked ? warn : note)('已联动：先在 OpenClash 切回其他选项并完全停止客户端，再切换保存值。切换后需手动启动以更新防护。'));
			else content.push(note('仅切换保存值不会中断连接。' + (latest.running ? '立即应用会重启客户端，现有连接将中断。' : '切换并启动会使用新节点立即启动客户端。')));
			if (!blocked) controls.push(button('仅切换保存值', () => choose(false), linked ? 'cbi-button-apply' : ''));
			if (!linked) {
				if (latest.procd && (running ? instance : !latest.registered))
					controls.push(button(running ? '切换并重启' : '切换并启动', () => choose(true), 'cbi-button-apply'));
				else content.push(warn('暂时无法确认进程状态，只能保存。请刷新后再启动或重启。'));
			}
			ui.showModal('选择节点', [...content, actions(...controls)]);
		}

		function displayLibrary(book) {
			const nodes = book.nodes || [];
			const remote = nodes.filter(n => n.remote).length;
			// A bookmarked subscription and its source may describe the same
			// saved endpoint, settings and secret. Keep only one primary marker.
			const saved = nodes.find(n => n.current && !n.remote) || nodes.find(n => n.current);
			const count = E('small', { 'class': 'ts-badge', 'aria-live': 'polite' });
			const summary = E('div', { 'class': 'ts-selection' });
			updateSelection = () => {
				const changed = libraryChanged(book);
				const state = changed ? '列表已过期，请刷新' : !latest.revision ? '请选择节点' : !latest.procd ? '进程状态未知' :
					latest.pending ? '待重启 · 仍运行旧配置' : latest.running ? '已应用 · 运行中' : latest.registered ? '等待启动' : '已保存 · 未启动';
				const endpoint = latest.revision ? link.preview(latest.config, false)[0][1] : '未配置';
				summary.replaceChildren(E('div', {}, [E('small', {}, text('已保存的服务器')), E('strong', { 'class': 'ts-endpoint' }, text(endpoint))]),
					E('span', { 'class': 'ts-badge' + (changed || latest.pending ? ' ts-attention' : '') }, text(state)));
			};
			updateSelection();
			const shortcuts = [button('刷新节点库', refreshLibrary)];
			if (writable && nodes.length > 5) shortcuts.push(button('管理订阅', () => subscription.scrollIntoView?.({ block: 'center' })));
			if (writable) {
				if (book.revision && (!saved || saved.remote)) shortcuts.push(button('收藏当前', () => {
					const name = E('input', { id: 'ts-current-name', type: 'text', maxlength: 48, placeholder: '节点名称', autocomplete: 'off' });
					confirmAction('收藏当前保存的配置', E('div', {}, [note('复制保存值与凭据，不读取未保存的草稿。'), name]),
						'确认收藏', () => editLibrary(book, 'current', { name: name.value.trim() }));
				}));
				shortcuts.push(button('添加节点', () => select(1), 'cbi-button-apply'));
			}
			const search = E('input', { id: 'ts-library-filter', type: 'search', autocomplete: 'off', 'aria-label': '筛选节点',
				placeholder: '搜索名称、地址或端口', input: e => { libraryQuery = e.target.value; draw(); } });
			search.value = libraryQuery;
			const filters = ['全部', '手动', '订阅'].map((label, i) => button(label, () => { librarySource = i; draw(); }));
			function resetFilter() { librarySource = 0; search.value = libraryQuery = ''; draw(); }

			// Build card DOM and searchable haystack once; filter by toggling hidden.
			const entries = nodes.map(n => {
				const preview = link.preview(n.config, false);
				const endpoint = preview[0][1];
				const buttons = [];
				if (n === saved) buttons.push(E('strong', { 'class': 'ts-selected' }, text('✓ 当前保存')));
				else if (n.current) buttons.push(E('small', { 'class': 'ts-badge' }, text('与保存值相同')));
				else if (writable) {
					const pick = button('选择节点', () => chooseProfile(book, n), 'ts-pick');
					pick.setAttribute('aria-label', '选择节点 ' + n.name + ' · ' + endpoint);
					buttons.push(pick);
				}
				if (writable && !n.remote) buttons.push(button('移除', () => confirmAction('移除手动节点？',
					note('只从节点库移除「' + n.name + '」及其凭据副本，不改变当前配置。'), '确认移除', () => editLibrary(book, 'delete', { id: n.id })), 'ts-remove'));
				const card = E('div', { 'class': 'ts-profile' + (n === saved ? ' ts-current' : '') }, [
					E('div', { 'class': 'ts-identity' }, [E('strong', {}, text(n.name)),
						E('small', { 'class': 'ts-badge ' + (n.remote ? 'ts-badge-remote' : 'ts-badge-manual') }, text(n.remote ? '订阅' : '手动')),
						E('span', { 'class': 'ts-endpoint' }, text(endpoint))]),
					E('small', { 'class': 'ts-protocol' }, text(preview[3][1] + ' · 混淆 ' + preview[5][1])),
					...(buttons.length ? [actions(...buttons)] : [])]);
				return { node: card, remote: !!n.remote, haystack: (n.name + ' ' + endpoint).toLowerCase() };
			});
			const emptyState = E('div', { 'class': 'ts-empty' }, nodes.length ?
				[note('没有匹配的节点。'), button('清除筛选', resetFilter)] :
				[note('还没有节点。添加手动节点、收藏当前配置，或从下方导入订阅。')]);
			const grid = E('div', { 'class': 'ts-library' }, [...entries.map(e => e.node), emptyState]);
			function draw() {
				filters.forEach((b, i) => b.setAttribute('aria-pressed', String(librarySource === i)));
				const query = libraryQuery.trim().toLowerCase();
				let matched = 0;
				for (let i = 0; i < entries.length; i++) {
					const entry = entries[i];
					const ok = (!librarySource || librarySource === (entry.remote ? 2 : 1)) && (!query || entry.haystack.includes(query));
					entry.node.hidden = !ok;
					if (ok) matched++;
				}
				count.textContent = matched + ' / ' + nodes.length;
				emptyState.hidden = matched > 0;
			}
			draw();
			const top = [E('div', { 'class': 'ts-toolbar' }, [heading('节点库'), actions(...shortcuts)]), summary];
			if (book.linked || latest.linked) top.push(note('已联动 OpenClash。请先切回其他策略并停止 Tsubasa，再选择新端点。'));
			if (nodes.length) top.push(E('div', { 'class': 'ts-filter' }, [E('div', { 'class': 'ts-sources' }, filters), search, count]));
			top.push(grid, E('small', { 'class': 'ts-capacity' }, text('手动 ' + (nodes.length - remote) + ' / 32　·　订阅 ' + remote + ' / 48')));
			const sub = [heading('HTTPS 订阅'), note(book.subscribed ? '上次更新：' + new Date(book.updated).toLocaleString() : '未添加订阅。支持每行一个 tsubasa:// 链接，或整份列表的 Base64 编码。')];
			if (writable) {
				function syncSub(refresh) {
					const source = refresh ? '' : subscription.value.trim();
					if (!refresh && !/^https:\/\//i.test(source)) { feedback.textContent = '请填写 HTTPS 订阅链接。'; feedback.scrollIntoView?.({ block: 'nearest' }); return; }
					confirmAction(refresh ? '刷新已保存的订阅？' : '获取并保存订阅？', E('div', {}, [
						note('路由器将访问该 HTTPS 服务，链接和凭据保存在私有文件中。只使用可信来源。'),
						warn('成功后替换原有订阅节点，不改手动节点和当前配置。不会定时请求、切换节点或重启服务。')]),
						'确认获取', () => editLibrary(book, 'subscribe', { source }));
				}
				const buttons = [button(book.subscribed ? '更换订阅' : '添加订阅', () => syncSub(false))];
				if (book.subscribed) buttons.push(button('更新订阅', () => syncSub(true), 'cbi-button-apply'),
					button('移除订阅', () => confirmAction('移除订阅？', warn('删除订阅链接和订阅节点，保留手动节点与当前保存值。'), '确认移除订阅', () => editLibrary(book, 'clear'))));
				sub.push(E('div', { 'class': 'ts-field' }, [E('label', { 'for': 'ts-subscription' }, text('订阅链接')), subscription]),
					note('只接受公网 HTTPS（443），不跟随跳转。跳过其他协议的节点。无可用节点或 Tsubasa 链接格式错误时保留原列表。'), actions(...buttons));
				subscription.onkeydown = e => { if (e.key === 'Enter' && subscription.value.trim()) { e.preventDefault?.(); syncSub(false); } };
			}
			libraryPage.replaceChildren(section(...top), section(...sub));
		}

		async function refreshLibrary() {
			const seq = ++librarySequence;
			updateSelection = null;
			libraryPage.replaceChildren(note('正在读取节点库…'));
			try {
				const book = await library();
				if (seq !== librarySequence) return;
				if (!book.error && libraryChanged(book)) await refresh();
				if (seq !== librarySequence) return;
				if (book.error) libraryPage.replaceChildren(warn(book.error), actions(button('刷新节点库', refreshLibrary)));
				else displayLibrary(book);
			} catch (e) {
				if (seq === librarySequence) libraryPage.replaceChildren(warn('无法读取节点库。'), actions(button('刷新节点库', refreshLibrary)));
			}
		}

		let chosenCore = '';
		function switchCore(info, cacheOnly) {
			const verb = cacheOnly ? '下载并校验' : info.downgrade ? '回退' : '升级';
			const missing = info.missing || [];
			confirmAction('确认' + verb + ' yamabiko 内核？', E('div', {}, [
				rows([['当前版本', info.current], ['目标版本', info.target], ['需下载 IPK', missing.join('、') || '无']]),
				...(info.target?.startsWith('310.') || info.current?.startsWith('310.') ? [warn('310 系列只能连接同代服务端，不能与旧版混用。')] : []),
				cacheOnly ? note('仅从 HTTPS 软件源获取并缓存配套包，不安装、不重启。') :
					warn('将校验目标包和回退包，预检通过后修改系统软件包。请保持供电，确认服务端兼容。失败时尝试恢复原版本，不自动启动客户端。')
			]), '确认' + verb, () => operate(async () => {
				try {
					for (const [i, version] of missing.entries()) {
						feedback.textContent = '正在下载并校验 ' + version + '（' + (i + 1) + '/' + missing.length + '）…';
						const file = await coreFetch(version);
						if (!file.ok) { feedback.textContent = (file.error || '下载失败') + '，未执行安装。'; return; }
					}
					if (cacheOnly) { feedback.textContent = '已校验并缓存配套包，未执行安装。'; return; }
					feedback.textContent = '正在复核版本、预检并安装 IPK，请保持供电…';
					const result = await coreInstall(info.current, info.target);
					if (result.ok) chosenCore = '';
					feedback.textContent = result.ok ? '内核已' + verb + '，请手动启动客户端并检查出口。' : result.error || '未能确认安装结果，请检查安装状态。';
				} finally {
					await Promise.all([refreshCore(), status().then(display, markStale)]);
				}
			}));
		}

		function appUpdates(info) {
			const result = E('div', { 'role': 'status' });
			const check = () => operate(async () => {
				const release = await appCheck();
				if (release.error) { result.textContent = release.error; return; }
				result.textContent = release.available ? '可更新至 ' + release.latest : '已是最新管理包。';
				if (!release.available) return;
				if (info.stopped !== true) { result.append(note('请先停止客户端，再检查更新。')); return; }
				result.append(actions(button('更新 LuCI', () => confirmAction('更新 LuCI 管理包？', E('div', {}, [
					rows([['当前版本', release.current], ['目标版本', release.latest]]),
					warn('从本项目 GitHub Release 下载并校验管理包。安装会重新加载 rpcd，可能需要重新登录。不会更新 yamabiko。')
				]), '确认更新管理包', () => operate(async () => {
					const reply = await appInstall(release.latest);
					result.textContent = reply.ok ? '更新任务已提交，请稍后刷新页面核对版本，失败原因见诊断事件。' : reply.error || '未能提交更新任务。';
				}, result)), 'cbi-button-apply')));
			}, result);
			const history = [];
			const last = info.lastUpdate;
			if (last) {
				const labels = new Map([['checking', '检查中'], ['current', '无需更新'], ['deferred', '客户端未完全停止，已推迟'],
					['downloading', '下载并校验中'], ['installing', '正在安装'], ['installed', '已完成安装'], ['failed', '更新失败，请查看诊断事件']]);
				const time = new Date(last.at);
				const staleRun = ['checking', 'downloading', 'installing'].includes(last.state) && Date.now() - time.getTime() > 180000;
				const state = staleRun ? '结果未确认，请核对已安装版本' : labels.get(last.state);
				if (state) history.push((staleRun || ['failed', 'deferred'].includes(last.state) ? warn : note)(
					(last.automatic ? '自动更新' : '手动更新') + ' · ' + time.toLocaleString() + (last.target ? ' · ' + last.target : '') + ' · ' + state));
			}
			return section(heading('LuCI 管理包 · ' + (info.appVersion || '未知版本')),
				note('来源：hurried9326/luci-yamabiko · GitHub Releases。' + (info.auto ? '每日 04:23 自动检查，客户端停止时安装新管理包。' : '未设置每日自动更新。')),
				...history, ...(writable ? [actions(button('检查 LuCI 更新', check)), result] : []));
		}

		async function refreshCore(target = chosenCore) {
			const seq = ++coreSequence;
			corePage.replaceChildren(note('正在检查核心与安装条件…'));
			try {
				const info = await coreInfo(target);
				if (seq !== coreSequence) return;
				if (info.error) { chosenCore = ''; corePage.replaceChildren(warn(info.error), actions(button('重新检查', () => refreshCore()))); return; }
				chosenCore = info.target || '';
				const controls = [button('重新检查', () => refreshCore(info.target)), button('返回概览', () => select(0))];
				if (writable && info.ready) controls.unshift(button(info.downgrade ? '回退内核' : '一键升级', () => switchCore(info, false), 'cbi-button-apply'));
				else if (writable && info.available && info.missing?.length) controls.unshift(button('预下载配套包', () => switchCore(info, true)));
				const details = [['当前版本', info.current || '未安装'], ['平台', 'OpenWrt · x86_64']];
				if (info.target) details.push([info.downgrade ? '可回退至' : '目标版本', info.target], ['缺少的 IPK', info.missing?.join('、') || '无']);
				const choices = (info.versions || []).filter(v => v !== info.current).reverse();
				const picker = E('select', { id: 'ts-core-version', change: e => refreshCore(e.target.value) },
					[E('option', { value: '' }, text('请选择目标版本')), ...choices.map(v => E('option', { value: v }, text(v)))]);
				picker.value = info.target || '';
				corePage.replaceChildren(appUpdates(info), E('div', { 'class': 'ts-split' }, [
					section(heading('yamabiko 内核'), rows(details),
						...(choices.length ? [E('div', { 'class': 'ts-field' }, [E('label', { 'for': 'ts-core-version' }, text('切换版本')), picker])] : []),
						(info.ready || (!info.target && choices.length) ? note : warn)(info.message), actions(...controls)),
					section(heading('在线升级与回退'), note('仅接受配套的 x86_64 IPK。优先复用已校验的缓存，缺包时从发布源、opkg HTTPS 源或本项目 GitHub Release 下载。'),
						warn('310 系列与 301.01、300 和旧版服务端不互通。切换前务必确认 VPS 版本。'),
						note('升级前请切回其他策略，在概览停止客户端，再重新检查。仅更新客户端，不修改服务端或 OpenClash。'),
						note('缓存随路由器重启清除。若没有配套 IPK，不会安装其他格式的文件。'))
				]));
			} catch (e) {
				if (seq === coreSequence) corePage.replaceChildren(warn('未能读取内核状态。'), actions(button('重新检查', () => refreshCore())));
			}
		}

		const defaults = [['', '核心默认']];
		const toggle = defaults.concat([['true', '开启'], ['false', '关闭']]);
		const node = E('div', { 'class': 'ts-page' }, [section(heading('导入分享链接'),
			field('link', '分享链接 · 仅浏览器解析', null, 'tsubasa://…', writable ? {
				keydown: e => { if (e.key === 'Enter') { e.preventDefault?.(); importLink(); } }
			} : null),
			writable ? actions(button('解析到表单', importLink)) : note('只读模式')),
			section(heading('服务器与本地入口'), field('host', '服务器', null, '域名、IPv4 或 IPv6'), field('port', '服务器端口'),
			field('password', '密码'), field('listen', '本地端口 · 127.0.0.1')),
			...(writable ? [section(heading('另存为手动节点'), E('div', { 'class': 'ts-field' }, [E('label', { 'for': 'ts-alias' }, text('节点名称')), alias]),
				note('使用当前节点和传输表单，需要独立密码。只收藏，不替换当前配置。'), actions(button('加入节点库', collectDraft, 'cbi-button-apply')))] : [])
		]);
		const transport = E('div', { 'class': 'ts-page' }, [section(heading('传输参数'),
			note('可用版本见「内核」。请与 VPS 核对混淆、纠错及双端流模式。'),
			field('transport', '传输方式', defaults.concat([['udp', 'UDP'], ['tcp', 'TCP'], ['auto', '自动 · UDP → TCP']])),
			field('sni', 'TLS SNI', null, '仅 TCP 或自动模式'),
			field('obfs', '混淆', defaults.concat([['none', '关闭'], ['enabled', '开启，无前缀'], ['tls', '开启，TLS 前缀']])),
			field('paths', 'UDP 路径数', null, '1–16，留空沿用默认'), field('fec', 'FEC 纠错', toggle),
			field('tcp', 'TCP 流', toggle), field('udp', 'UDP 流', toggle)
		)]);
		const footer = E('div', { 'class': 'ts-actions ts-footer-bar' }, [draft, button('放弃修改', reloadForm), button('预览并保存', () => preview(false)), button('预览并应用', () => preview(true), 'cbi-button-apply')]);
		const tabs = E('nav', { 'class': 'ts-tabs', 'aria-label': 'Tsubasa 设置' });
		const pages = [overview, node, transport, clash, diagnostics, libraryPage, corePage];
		function select(i) {
			activeTab = i;
			if (!busy) feedback.textContent = '';
			pages.forEach((page, n) => {
				page.hidden = n !== i;
				tabButtons[n].setAttribute('aria-pressed', String(i === n));
				tabButtons[n].setAttribute('aria-current', i === n ? 'page' : 'false');
			});
			footer.hidden = !writable || (i !== 1 && i !== 2);
			if (i === 0 && dirtyOverview) showOverview(latest);
			if (i === 4 && dirtyDiag) showDiagnostics(latest);
			if (pages[i] === clash) return refreshClash();
			if (pages[i] === libraryPage) return refreshLibrary();
			if (pages[i] === corePage) return refreshCore();
		}
		['概览', '节点', '传输', 'OpenClash', '诊断', '节点库', '内核'].forEach((label, i) => tabButtons.push(button(label, () => select(i))));
		[0, 5, 1, 2, 3, 6, 4].forEach(i => tabs.append(tabButtons[i]));
		panel.append(tabs, stale, feedback, ...pages, footer);
		select(0);
		fill(initial);
		display(initial);

		async function refresh() {
			if (busy) return;
			const token = ++sequence;
			try {
				const s = await status();
				if (sequence === token) display(s);
			} catch (e) {
				if (sequence === token) markStale();
			}
		}
		const togglePoll = button('暂停自动刷新', () => {
			paused = !paused;
			togglePoll.textContent = paused ? '恢复自动刷新' : '暂停自动刷新';
			updateSyncClass();
			if (!paused) return refresh();
		});
		poll.add(() => {
			if (!paused && !document.hidden) return refresh();
		}, 10);
		return E('div', { 'id': 'tsubasa' }, [
			E('link', { 'rel': 'stylesheet', 'href': L.resource('tsubasa/style.css') }),
			E('div', { 'class': 'ts-header' }, [
				E('div', { 'class': 'ts-brand' }, [E('div', { 'class': 'ts-logo', 'aria-hidden': 'true' }), E('h2', {}, 'Tsubasa'), E('small', {}, text(writable ? 'YAMABIKO  /  SOCKS5   ·   0.5' : '只读模式'))]),
				actions(sync, togglePoll, button('立即刷新', refresh))
			]), metrics, panel
		]);
	}
});
