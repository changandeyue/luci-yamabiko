const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function load(name, context) {
    const filename = path.join(__dirname, '../root/www/luci-static/resources', name + '.js');
    const src = fs.readFileSync(filename, 'utf8');
    return vm.runInNewContext(`(function(){${src}\n})()`, { URLSearchParams, ...context }, {filename});
}
const baseclass = {extend: obj => obj};
const link = load('tsubasa/link', {baseclass});
const insights = load('tsubasa/insights', {baseclass, URL, TextEncoder});
const uri = 'tsubasa://a%40b%3A7%23@server.example:443?transport=tcp&obfs=tls&sni=www.example#tokyo';

test('parse once; preview never contains the credential or full link', () => {
    const c = link.parse(uri);
    assert.equal(c.password, 'a@b:7#');
    assert.equal(c.host, 'server.example');
    assert.equal(c.sni, 'www.example');
    assert.equal(c.transport, 'tcp');
    assert.equal(c.obfs, 'tls');
    const result = JSON.stringify(link.preview(c, true));
    assert(!result.includes(c.password) && !result.includes('tsubasa://'));
    assert.equal(link.parse('tsubasa://pw@[2001:db8::1]:15300').host, '2001:db8::1');
});

test('reject malformed links without echoing input', () => {
    for (const suffix of ['host:0', 'host:65536', 'host:1/a', 'host:1?x=1', 'host:1?obfs=tls&obfs=none',
        'host:1?transport=faketcp', 'host:443#%zz', 'host:443\ntsubasa://pw@host:443']) {
        assert.throws(() => link.parse('tsubasa://SECRET@' + suffix), e => !e.message.includes('SECRET'));
    }
});

async function renderView(handlers = {}, writable = true) {
    const fields = {}, calls = [];
    const document = {createTextNode: value => value};
    function E(tag, attrs = {}, children = []) {
        const node = {tag, children: [].concat(children), value: '', attrs,
            get textContent() { return this.children.map(x => x.textContent ?? x).join(''); },
            set textContent(value) { this.children = [value]; },
            append(...nodes) { this.children.push(...nodes); },
            replaceChildren(...nodes) { this.children = nodes; },
            setAttribute(k, v) { this.attrs[k] = v; }};
        if (attrs.id) fields[attrs.id] = node;
        return node;
    }
    let current = {config:{}, revision:'', supported:'test', version:'test'}, modal, poll;
    const rpc = {declare: ({object, method, params}) => async (...args) => {
        assert.equal(object, 'tsubasa');
        assert.equal(params.length, args.length);
        if (method !== 'status') calls.push([method, ...args]);
        if (handlers[method]) return handlers[method](...args);
        if (method === 'status') return current;
        assert.equal(method, 'save');
        current = {...current, revision:'rev1', config:args[0], credential:true};
        return {saved:true};
    }};
    const view = load('view/tsubasa', {document, E, view:baseclass, rpc, link, insights, btoa,
        L:{hasViewPermission:()=>writable, resource:x=>x},
        ui:{showModal(title, content){ modal = E('dialog', {}, [title, ...content]); }, hideModal(){ modal = null; }},
        poll:{add(fn){ poll = fn; }}});
    const root = view.render(await view.load());
    function visible(node) {
        if (typeof node === 'string') return node;
        if (node.hidden) return '';
        return node.children.map(visible).join('');
    }
    function find(label, node = modal || root) {
        if (typeof node === 'string' || node.hidden) return;
        if (node.tag === 'button' && node.textContent === label) return node;
        for (const child of node.children) {
            const found = find(label, child);
            if (found) return found;
        }
    }
    function click(label) {
        const node = find(label);
        assert(node, 'Missing button: ' + label);
        return node.attrs.click();
    }
    return {fields, calls, click, poll, find, document, text: () => visible(modal || root)};
}

test('LuCI: import, confirm, apply, clear sensitive inputs', async () => {
    const {fields, calls, click} = await renderView();
    assert.equal(fields['ts-link'].attrs.disabled, null);
    click('节点');
    fields['ts-link'].value = uri;
    click('解析到表单');
    assert.equal(fields['ts-link'].value, '');
    click('预览并应用');
    assert.equal(calls.length, 0);
    await click('保存并应用');
    const [method, config, password, revision, apply] = calls[0];
    assert.equal(method, 'save');
    assert.equal(config.listen, '10808');
    assert(!('password' in config || 'link' in config));
    assert.equal(password, 'a@b:7#');
    assert.equal(revision, '');
    assert.equal(apply, true);
    assert.equal(fields['ts-password'].value, '');
});

const group = '📡 <地区 & 策略> "A"';
const info = {installed:true, enabled:false, active:false, parent:'', groups:[group, '备选'], hook:true,
    source:'test.yaml', ready:true, route:'端点直连', port:'12345'};
const preview = {ready:true, summary:'新增 Tsubasa\n保留原有成员', token:'preview-token'};

test('Diagnostics: explicit route checks only, clear stale result after a node change', async () => {
    let revision = 'rev1';
    const {calls, click, poll, text} = await renderView({
        status: () => ({revision, config:{host:'vps.example.org', port:'443', listen:'10808'}}),
        routeCheck: () => ({revision, message:'路由指向普通网关'})
    }, false);
    await click('诊断');
    assert.deepEqual(calls, []);
    await click('检查服务器路由');
    await poll();
    assert.match(text(), /路由指向普通网关/);
    revision = 'rev2';
    await poll();
    assert.doesNotMatch(text(), /路由指向普通网关/);
    assert.deepEqual(calls, [['routeCheck']]);
});

test('OpenClash: on-demand reads, explicit selection, token-bound apply and unbind', async () => {
    let enabled = false;
    const {fields, calls, click, poll, text} = await renderView({
        clashInfo: () => ({...info, enabled, parent:enabled ? group : ''}),
        clashPreview: () => preview,
        clashApply: () => { enabled = true; return {ok:true}; },
        clashDisable: () => { enabled = false; return {ok:true}; }
    });
    await poll();
    assert.deepEqual(calls, []);
    await click('OpenClash');
    assert.match(text(), /test.yaml.*127\.0\.0\.1:12345.*端点直连/);
    assert.match(text(), /不修改订阅、不重载服务、不切换选项/);
    click('预览联动');
    assert.match(text(), /请选择一个手选组/);
    fields['ts-parent'].value = group;
    await poll();
    assert.deepEqual(calls, [['clashInfo']]);
    await click('预览联动');
    assert(text().includes(group) && text().includes(preview.summary));
    assert.match(text(), /回环/);
    assert(!text().includes(preview.token));
    click('取消');
    assert.deepEqual(calls.at(-1), ['clashPreview', group]);
    await click('预览联动');
    fields['ts-parent'].value = '备选';
    await click('确认应用联动');
    assert.deepEqual(calls.slice(-2), [['clashApply', group, preview.token], ['clashInfo']]);
    assert.equal(fields['ts-parent'].value, group);
    assert.match(text(), /请手动重启 OpenClash 以重新生成配置/);
    await click('预览并重新应用');
    click('取消');
    click('解除联动');
    assert.match(text(), /切回其他节点/);
    assert(!calls.some(([method]) => method === 'clashDisable'));
    await click('确认解绑');
    assert.deepEqual(calls.slice(-2), [['clashDisable'], ['clashInfo']]);
    assert.equal(fields['ts-parent'].value, '');
    assert(!calls.some(([method]) => method === 'service'));
});

test('OpenClash: missing hook, stale parent and failed compatibility check cannot auto-apply', async () => {
    const {fields, calls, click, find, text} = await renderView({
        clashInfo: () => ({...info, hook:false, ready:false, enabled:true, parent:'已改名'}),
        clashPreview: () => ({...preview, ready:false, message:'无法确认端点直出'})
    });
    await click('OpenClash');
    assert.match(text(), /exit 0 前/);
    assert(text().includes('[ ! -x /usr/libexec/tsubasa-hook ] || /usr/libexec/tsubasa-hook "$1"'));
    assert.match(text(), /请重选父组/);
    assert.equal(fields['ts-parent'].value, '');
    fields['ts-parent'].value = group;
    await click('预览并重新应用');
    assert.match(text(), /无法确认端点直出/);
    assert(!find('确认应用联动'));
    click('关闭');
    assert.deepEqual(calls, [['clashInfo'], ['clashPreview', group]]);
});

test('OpenClash: show routing and group blockers even before adding a hook', async () => {
    const {click, text, fields} = await renderView({clashInfo: () => ({...info, ready:false, hook:false,
        route:'路由器本机流量被再次代理', blockers:['请先保存节点和密码', '策略组包含 include-all']})});
    await click('OpenClash');
    assert.match(text(), /本机流量被再次代理.*未通过.*请先保存节点和密码.*include-all/);
    assert(fields['ts-parent']);
});

test('OpenClash: self-proxy may remain on; distinguish guarded packets from remote verification', async () => {
    const {click, text, fields} = await renderView({
        clashInfo: () => ({...info, selfProxy:'1', guard:'出口保护已加载 · 外层通过 4 包 / 拦截 1 包'}),
        clashPreview: () => preview
    });
    await click('OpenClash');
    assert.match(text(), /路由器本机代理已开启.*外层通过 4 包.*公网出口计数器仅代表本机规则命中.*兼容性检查通过/);
    assert.match(text(), /指定端口的 TCP\/UDP，不添加 DIRECT/);
    fields['ts-parent'].value = group;
    await click('预览联动');
    assert.match(text(), /不改变其他应用访问同一 VPS 的策略/);
});

test('Diagnostics: stale purge passes the displayed revision, never retries', async () => {
    const {click, calls, text} = await renderView({status: () => ({config:{}, revision:'old'}),
        purge: () => ({error:'配置已改变，请刷新后重试'})});
    click('诊断');
    click('清除节点和凭据');
    await click('确认清除');
    assert.deepEqual(calls, [['purge', 'old', '']]);
    assert.match(text(), /配置已改变/);
});

test('OpenClash: retry after RPC failure, standalone mode, refresh and read-only access', async () => {
    let index = 0;
    const {click, find, text} = await renderView({clashInfo: () => {
        if (!index++) throw Error('internal details');
        if (index === 2) return {installed:false};
        return {...info, enabled:true, parent:group};
    }}, false);
    await click('OpenClash');
    assert.match(text(), /无法读取 OpenClash/);
    assert(!text().includes('internal details'));
    await click('重试');
    assert.match(text(), /独立模式/);
    await click('刷新联动状态');
    assert.match(text(), /只读模式/);
    assert(!find('预览并重新应用') && !find('解除联动'));
});

test('OpenClash: overview distinguishes generated config from a stopped client', async () => {
    const {text, click} = await renderView({
        status: () => ({config:{}, procd:true, running:false, openclash:true, linked:true, linkMessage:'等待重新生成'}),
        clashInfo: () => ({...info, enabled:true, active:true, parent:group})
    });
    assert.match(text(), /生成配置已注入.*等待重新生成.*选中后不可用/);
    await click('OpenClash');
    assert.match(text(), /选中后不可用/);
});

test('OpenClash: a stale preview requires fresh confirmation; no automatic retry', async () => {
    let count = 0;
    const {click, calls, fields, text} = await renderView({
        clashInfo: () => info,
        clashPreview: () => ({...preview, token:'token-' + ++count}),
        clashApply: () => count === 1 ? {ok:false, error:'预览已过期'} : {ok:true, message:'已保存父组'}
    });
    await click('OpenClash');
    fields['ts-parent'].value = group;
    await click('预览联动');
    await click('确认应用联动');
    assert.match(text(), /预览已过期/);
    assert.equal(fields['ts-parent'].value, '');
    fields['ts-parent'].value = group;
    await click('预览联动');
    await click('确认应用联动');
    assert.match(text(), /已保存父组/);
    assert.deepEqual(calls.filter(([method]) => method === 'clashApply'),
        [['clashApply', group, 'token-1'], ['clashApply', group, 'token-2']]);
});

test('OpenClash: a delayed response cannot replace newer group choices', async () => {
    let resolve;
    const {click, fields, text} = await renderView({
        clashInfo: () => resolve ? info : new Promise(done => { resolve = done; })
    });
    const initial = click('OpenClash');
    click('概览');
    await click('OpenClash');
    fields['ts-parent'].value = group;
    resolve({installed:false});
    await initial;
    assert.match(text(), /test.yaml/);
    assert.equal(fields['ts-parent'].value, group);
});

const running = {revision: 'rev1', previous: true, config: {host:'vps.example',port:'443',listen:'10808'},
    credential:true, procd:true, registered:true, running:true, socks:true, port:'10808',
    process:{threads:8,rssKiB:15360}, version:'test', supported:'test'};

const ready = {...running, instance:'first'};
const checked = {state:'complete', cloudflare:{code:'match',ms:501}, ipify:{code:'match',ms:902}};

test('Exit: only explicit confirmation probes, preserve the draft, forget readings on respawn', async () => {
    let state = ready, resolve;
    const {click, calls, poll, fields, text} = await renderView({status: () => state,
        exitCheck: () => new Promise(done => { resolve = done; })});
    click('节点');
    fields['ts-password'].value = 'sensitive';
    click('诊断');
    await poll();
    click('检测公网出口');
    assert.match(text(), /Cloudflare 和 ipify.*看到代理出口地址/);
    click('取消');
    assert.deepEqual(calls, []);
    click('检测公网出口');
    const pending = click('开始检测');
    assert.match(text(), /正在检测/);
    await poll();
    resolve({...checked, ip:'private', password:'sensitive'});
    await pending;
    await poll();
    assert.match(text(), /两项均与服务器一致.*Cloudflare.*501 ms.*ipify.*902 ms/);
    assert.doesNotMatch(text(), /private|sensitive/);
    click('概览');
    assert.match(text(), /上次出口检测两项均与服务器一致/);
    assert.equal(fields['ts-password'].value, 'sensitive');
    state = {...ready, instance:'respawned'};
    await poll();
    assert.doesNotMatch(text(), /两项均与服务器一致/);
    assert.deepEqual(calls, [['exitCheck','rev1','first']]);
});

test('Exit: read-only, pending, stopped and stale confirmations cannot initiate a request', async () => {
    for (const [state, writable] of [[ready,false], [{...ready,pending:true},true], [{...ready,running:false},true], [running,true]]) {
        const v = await renderView({status: () => state},writable);
        assert(!v.find('检测公网出口'));
        v.click('诊断');
        assert(!v.find('检测公网出口'));
    }
    let state = ready;
    const v = await renderView({status: () => state});
    v.click('检测公网出口');
    state = {...ready, revision:'rev2'};
    await v.poll();
    await v.click('开始检测');
    assert.deepEqual(v.calls, []);
    assert.match(v.text(), /客户端状态已变化/);
});

test('Exit: distinguish mismatches, partial checks and invalid responses without reflecting RPC data', () => {
    const different = insights.exitReading({...checked, ipify:{code:'different',ms:0}});
    assert.equal(different.ok, false);
    assert.match(different.label, /不同/);
    const partial = insights.exitReading({...checked, ipify:{code:'timeout'}});
    assert.match(partial.label, /仅一项/);
    assert.equal(partial.ok, false);
    const invalid = insights.exitReading({ipify:{code:'secret', ms:'private'}, cloudflare:{code:'certificate'}});
    assert.match(invalid.label, /未能确认/);
    assert.doesNotMatch(JSON.stringify(invalid), /private|secret/);
    assert.match(JSON.stringify(invalid), /证书校验失败/);
});

test('Exit: failed recheck clears success and never retries when status changes mid-flight', async () => {
    let state = ready, n = 0;
    const v = await renderView({status: () => state, exitCheck: () => {
        if (++n === 2) throw Error('private');
        if (n === 3) state = {...ready,pending:true};
        return checked;
    }});
    for (let i=1; i<=3; i++) {
        v.click('检测公网出口');
        await v.click('开始检测');
        assert.equal(v.text().includes('两项均与服务器一致'), i===1);
        assert.doesNotMatch(v.text(), /正在检测|private/);
    }
    assert.equal(v.calls.length, 3);
});

test('OpenClash: explicit runtime snapshot, not inferred from injection or a poll', async () => {
    let selection = 'selected';
    const v = await renderView({clashInfo: () => ({...info, enabled:true, parent:group, active:true,
        selection, now:'private', secret:'sensitive'})},false);
    await v.click('OpenClash');
    assert.match(v.text(), /父组当前选择已直接选中 Tsubasa.*不代表所有流量/);
    selection = 'other';
    await v.poll();
    assert.match(v.text(), /已直接选中/);
    for (const [value, label] of [['other',/当前未直接选中/],['mismatch',/结构不符/],['private',/无法核实控制器状态/]]) {
        selection = value;
        await v.click('刷新联动状态');
        assert.match(v.text(), label);
        assert.doesNotMatch(v.text(), /private|sensitive/);
    }
    assert.deepEqual(v.calls, Array.from({length:4}, () => ['clashInfo']));
});

const book = {revision:'rev1',generation:'g1',nodes:[
    {id:'n1',name:'Home',config:running.config,current:true},
    {id:'n2',name:'Tokyo',config:{...running.config,host:'t.example'},remote:true}]};
const cores = {ready:true, current:'1.0.0-rc.2.5',target:'301.01',available:true,missing:['1.0.0-rc.2.5','301.01'],message:'已校验'};

test('Library: read on demand, local search, selection binds both revisions and requires confirmation', async () => {
    const v = await renderView({status:()=>ready,library:()=>book,profile:()=>({saved:true})});
    await v.poll();
    assert.deepEqual(v.calls, []);
    await v.click('节点库');
    assert.match(v.text(),/Home.*当前保存.*Tokyo/);
    v.fields['ts-library-filter'].attrs.input({target:{value:'tokyo'}});
    assert.doesNotMatch(v.text(),/Home/);
    v.click('选择节点');
    assert.match(v.text(),/Tokyo.*t.example.*现有连接将中断/);
    v.click('取消');
    assert.deepEqual(v.calls,[['library']]);
    v.click('选择节点');
    await v.click('切换并重启');
    assert.deepEqual(v.calls[1].slice(0,5),['profile','select','rev1','g1','n2']);
    assert.equal(v.calls[1].at(-2),ready.instance);
    assert.equal(v.calls[1].at(-1),true);
    assert(!v.calls.some(c=>c[0]==='service'));
});

test('Library: no linked restart, no subscription or package writes for read-only users',async()=>{
    const handlers={status:()=>running,library:()=>({...book,linked:true}),coreInfo:()=>cores};
    const v=await renderView(handlers);
    await v.click('节点库');
    v.click('选择节点');
    assert(!v.find('切换并启动') && !v.find('切换并重启') && !v.find('仅切换保存值'));
    assert.match(v.text(),/手动启动/);
    const ro=await renderView(handlers,false);
    await ro.click('节点库');
    assert(!ro.find('收藏当前')&&!ro.find('选择节点')&&!ro.find('添加订阅'));
    await ro.click('内核');
    assert(!ro.find('一键升级')&&!ro.find('预下载配套包'));
});

test('Library: HTTPS subscription confirmation, no URL reflection, no background refresh or automatic activation',async()=>{
    let subscribed=false;
    const v=await renderView({status:()=>running,library:()=>({...book,subscribed,updated:'2026-01-01T00:00:00Z'}),
        profile:()=>{subscribed=true;return {ok:true,count:1,skipped:2}}});
    await v.click('节点库');
    const input=v.fields['ts-subscription'];
    assert.equal(input.attrs.type,'password');
    input.value='http://sub.example.org/private';
    v.click('添加订阅');
    assert.match(v.text(),/请填写 HTTPS/);
    input.value='https://sub.example.org/private';
    v.click('添加订阅');
    assert.doesNotMatch(v.text(),/private/);
    assert.deepEqual(v.calls,[['library']]);
    await v.click('确认获取');
    assert.equal(input.value,'');
    assert.match(v.text(), /导入 1 个节点，跳过 2 个其他协议节点/);
    assert.equal(v.calls[1][8],'https://sub.example.org/private');
    await v.poll();
    v.click('更新订阅');
    await v.click('确认获取');
    assert.equal(v.calls[3][8],'');
    assert.deepEqual(v.calls.map(c=>c[0]),['library','profile','library','profile','library']);
    assert.doesNotMatch(v.text(),/private/);
});

test('Library: adding a manual draft does not save to the active endpoint or reflect a password',async()=>{
    const v=await renderView({status:()=>({...running,libraryGeneration:'g1'}),library:()=>book,profile:()=>({ok:true})});
    v.click('节点');
    v.fields['ts-alias'].value='Custom';
    v.fields['ts-password'].value='redacted';
    v.click('加入节点库');
    assert.doesNotMatch(v.text(),/redacted/);
    await v.click('确认加入');
    assert.deepEqual(v.calls[0].slice(0,6),['profile','add','rev1','g1','','Custom']);
    assert.equal(v.fields['ts-password'].value,'');
    assert.deepEqual(v.calls.map(c=>c[0]),['profile','library']);
});

test('Library: source filter and search persist; pending and stale state are not shown as applied', async()=>{
    let state={...running,pending:true,libraryGeneration:'g1'};
    const v=await renderView({status:()=>state,library:()=>book});
    await v.click('节点库');
    assert.match(v.text(),/仍运行旧配置/);
    v.click('手动');
    assert(!v.find('选择节点'));
    v.click('订阅');
    v.fields['ts-library-filter'].attrs.input({target:{value:'t.example:443'}});
    await v.click('刷新节点库');
    assert.equal(v.fields['ts-library-filter'].value,'t.example:443');
    assert.doesNotMatch(v.text(),/Home/);
    assert.match(v.text(),/Tokyo/);
    state={...state,pending:false};
    await v.poll();
    assert.match(v.text(),/已应用 · 运行中/);
    v.click('选择节点');
    state={...state,libraryGeneration:'g2'};
    await v.poll();
    await v.click('仅切换保存值');
    assert.match(v.text(),/列表已过期/);
    assert(!v.calls.some(c=>c[0]==='profile'));
});

test('Library: never restart a different instance; recover the status after a failed poll',async()=>{
    let state=ready;
    const v=await renderView({status:()=>{if(!state) throw Error('offline'); return state;},library:()=>book});
    await v.click('节点库');
    state=null;
    await v.poll();
    assert.match(v.text(),/列表已过期/);
    state=ready;
    await v.poll();
    assert.match(v.text(),/已应用 · 运行中/);
    v.click('选择节点');
    state={...ready,instance:'second'};
    await v.poll();
    await v.click('切换并重启');
    assert.match(v.text(),/进程已改变/);
    assert.deepEqual(v.calls,[['library']]);
});

test('Library: a stopped linked client may save but not start a node',async()=>{
    const v=await renderView({status:()=>({...running,registered:false,running:false}),library:()=>({...book,linked:true}),profile:()=>({saved:true})});
    await v.click('节点库');
    v.click('选择节点');
    assert(!v.find('切换并启动') && !v.find('切换并重启'));
    await v.click('仅切换保存值');
    assert.equal(v.calls[1].at(-1),false);
});

test('Core: one confirmation downloads pinned missing packages before install; no file picker or background requests',async()=>{
    let installed=false;
    const v=await renderView({coreInfo:()=>({...cores,ready:!installed}),coreFetch:()=>({ok:true}),
        coreInstall:()=>{installed=true;return {ok:true}}});
    await v.click('内核');
    assert(!v.fields['ts-ipks']);
    v.click('一键升级');
    v.click('取消');
    await v.poll();
    assert.deepEqual(v.calls,[['coreInfo','']]);
    v.click('一键升级');
    await v.click('确认升级');
    assert(installed&&!v.find('一键升级'));
    assert.deepEqual(v.calls.slice(1),[['coreFetch',cores.current],['coreFetch',cores.target],['coreInstall',cores.current,cores.target],['coreInfo','']]);
});

test('Core: no upgrade if either IPK is unavailable, corrupt or not fetched',async()=>{
    const v=await renderView({coreInfo:()=>cores,coreFetch:version=>version===cores.current?{ok:true}:{error:'SHA256 不符'}});
    await v.click('内核');
    v.click('一键升级');
    await v.click('确认升级');
    assert.match(v.text(),/SHA256.*未执行安装/);
    assert(!v.calls.some(c=>c[0]==='coreInstall'));
    const none=await renderView({coreInfo:()=>({...cores,ready:false,available:false,message:'没有匹配的 IPK'})});
    await none.click('内核');
    assert(!none.find('一键升级')&&!none.find('预下载配套包'));
    assert.match(none.text(),/没有匹配的 IPK/);
});

test('Core: prefetch only while running and distinguish a cached downgrade from an upgrade',async()=>{
    let stopped=false;
    const v=await renderView({coreInfo:()=>({...cores,ready:stopped,downgrade:true,current:cores.target,target:cores.current,missing:stopped?[]:[cores.current]}),
        coreFetch:()=>({ok:true}),coreInstall:()=>({ok:true})});
    await v.click('内核');
    v.click('预下载配套包');
    await v.click('确认下载并校验');
    assert.deepEqual(v.calls,[['coreInfo',''],['coreFetch',cores.current],['coreInfo',cores.current]]);
    stopped=true;
    await v.click('重新检查');
    assert(!v.find('一键升级'));
    v.click('回退内核');
    await v.click('确认回退');
    assert.deepEqual(v.calls.slice(-2),[['coreInstall',cores.target,cores.current],['coreInfo','']]);
});

test('Library: duplicate subscription and manual entries expose one primary label and no redundant switch',async()=>{
    const duplicate={...book.nodes[0],id:'duplicate',name:'Subscription clone',remote:true};
    const v=await renderView({status:()=>ready,library:()=>({...book,nodes:[duplicate,book.nodes[0]]})});
    await v.click('节点库');
    assert.match(v.text(),/Subscription clone.*与保存值相同.*Home.*✓ 当前保存/);
    assert.equal(v.text().split('✓ 当前保存').length,2);
    assert(!v.find('选择节点') && !v.find('收藏当前'));
});

test('Library: only confirmed stopped state permits a start; unknown or respawning client only permits save',async()=>{
    for (const [state,mayStart] of [[{...running,running:false,registered:false},true],
        [{...running,running:false,registered:true},false],[{...running,procd:false},false],[running,false]]) {
        const v=await renderView({status:()=>state,library:()=>book,profile:()=>({saved:true})});
        await v.click('节点库');
        v.click('选择节点');
        assert(v.find('仅切换保存值'));
        assert.equal(!!v.find('切换并启动'),mayStart);
        assert(!v.find('切换并重启'));
        if (mayStart) {
            await v.click('切换并启动');
            assert.equal(v.calls[1].at(-2),'stopped');
        }
    }
});

test('Updates: cross-line changes require an explicit choice; preserve it after prefetch and stop',async()=>{
    let stopped=false;
    const v=await renderView({coreInfo:target=>({...cores,target,versions:[cores.current,cores.target,'310.29'],
        stopped,ready:stopped && !!target,available:!!target,missing:stopped||!target?[]:[target],
        lastUpdate:{at:'2026-12-22T04:23:00Z',automatic:true,target:'0.5.1-2',state:'deferred'}}),coreFetch:()=>({ok:true})});
    await v.click('内核');
    assert.match(v.text(),/自动更新.*0.5.1-2.*已推迟/);
    assert.equal(v.fields['ts-core-version'].value,'');
    assert(!v.find('一键升级')&&!v.find('回退内核')&&!v.find('预下载配套包'));
    await v.fields['ts-core-version'].attrs.change({target:{value:'301.01'}});
    v.click('预下载配套包');
    await v.click('确认下载并校验');
    assert.equal(v.fields['ts-core-version'].value,'301.01');
    v.click('概览');
    stopped=true;
    await v.click('内核');
    assert.deepEqual(v.calls.at(-1),['coreInfo','301.01']);
    v.click('一键升级');
    assert.match(v.text(),/目标版本301.01/);
    assert.doesNotMatch(v.text(),/310.29/);
});

test('Updates: select catalog target and confirm only the checked LuCI version',async()=>{
    const v=await renderView({coreInfo:target=>({...cores,target:target||'310.29',versions:[cores.current,'301.01','310.29'],appVersion:'0.5.0-1',stopped:true}),
        appCheck:()=>({current:'0.5.0-1',latest:'0.5.0-3',available:true}),appInstall:()=>({ok:true})});
    await v.click('内核');
    assert.match(v.text(),/310 系列与 301.01/);
    await v.fields['ts-core-version'].attrs.change({target:{value:'301.01'}});
    assert.deepEqual(v.calls.at(-1),['coreInfo','301.01']);
    await v.click('检查 LuCI 更新');
    v.click('更新 LuCI');
    v.click('取消');
    assert.deepEqual(v.calls.at(-1),['appCheck']);
    v.click('更新 LuCI');
    await v.click('确认更新管理包');
    assert.deepEqual(v.calls.at(-1),['appInstall','0.5.0-3']);
});

test('Draft: highlight cross-tab errors, compare settings without secrets, discard on confirmation only', async () => {
    const {fields, click, text, calls, poll} = await renderView({status: () => running});
    click('节点');
    fields['ts-port'].value = '8443';
    fields['ts-listen'].value = '80';
    fields['ts-port'].attrs.input();
    assert.match(text(), /2 项修改未保存/);
    click('预览并保存');
    assert.match(text(), /须填写密码.*本地端口须为/);
    assert.equal(fields['ts-password'].attrs['aria-invalid'], 'true');
    fields['ts-password'].value = 'private credential';
    fields['ts-listen'].value = '10999';
    fields['ts-transport'].value = 'tcp';
    fields['ts-paths'].value = '4';
    click('预览并保存');
    assert.match(text(), /路径数须为/);
    fields['ts-paths'].value = '';
    await poll();
    click('预览并保存');
    assert.match(text(), /vps.example:443 → vps.example:8443.*10808 → 127.0.0.1:10999.*核心默认 → TCP/);
    assert(!text().includes('private credential'));
    click('取消');
    click('放弃修改');
    click('取消');
    assert.equal(fields['ts-password'].value, 'private credential');
    click('放弃修改');
    await click('确认载入');
    assert.equal(fields['ts-port'].value, '443');
    assert.equal(fields['ts-password'].value, '');
    assert.match(text(), /暂无修改/);
    assert.deepEqual(calls, []);
});

test('Validation: canonical ports, IPv6, SNI, password bytes and controls', () => {
    const check = (options, password='') => Object.keys(insights.issues({...running.config,...options}, password, running.config, true));
    assert.deepEqual(check({host:'2001:db8::1'}, 'secret'), []);
    assert.deepEqual(check({host:'2001:::1'}, 'secret'), ['host']);
    assert.deepEqual(check({host:'999.8.8.8'}, 'secret'), ['host']);
    assert.deepEqual(check({sni:'www.example',transport:'auto'}), []);
    assert.deepEqual(check({sni:'www.example',transport:'udp'}), ['sni']);
    assert.deepEqual(check({port:'0443',listen:'65536'}, 'secret'), ['port','listen']);
    for (const pw of ['中'.repeat(342), 'x\u0080', '  ']) assert.deepEqual(check({}, pw), ['password']);
});

test('Draft: another window cannot silently replace edits or change the confirmed revision', async () => {
    let state = running;
    const {fields, click, text, calls, poll} = await renderView({status: () => state});
    click('节点');
    fields['ts-host'].value = 'draft.example';
    fields['ts-password'].value = 'secret';
    state = {...running, revision:'rev2', config:{...running.config, host:'other.example'}};
    await poll();
    assert.equal(fields['ts-host'].value, 'draft.example');
    click('预览并应用');
    assert.match(text(), /请先重新载入/);
    click('重新载入');
    await click('确认载入');
    assert.equal(fields['ts-host'].value, 'other.example');
    assert.equal(fields['ts-password'].value, '');
    assert.deepEqual(calls, []);
});

test('Rollback: preview differences on demand and confirm the original revision only', async () => {
    let state = running;
    const {click, text, calls, poll} = await renderView({status: () => state,
        rollbackPreview: () => ({config:{...running.config,listen:'11000',password:'forbidden'}}),
        rollback: () => ({error:'配置已改变'})});
    click('诊断');
    await click('恢复上一版');
    assert.match(text(), /10808 → 127.0.0.1:11000.*恢复上一版凭据/);
    assert(!text().includes('forbidden'));
    click('取消');
    assert.deepEqual(calls, [['rollbackPreview','rev1']]);
    await click('恢复上一版');
    state = {...running,revision:'rev2'};
    await poll();
    await click('确认恢复');
    assert.deepEqual(calls.at(-1), ['rollback','rev1',false]);
    assert.match(text(), /配置已改变/);
});

test('Service: confirm interruption and never submit when cancelled or read-only', async () => {
    const handlers = {status: () => running, service: () => ({ok:true})};
    const {click, text, calls} = await renderView(handlers);
    assert.match(text(), /15.0 MiB.*8 个线程/);
    click('重启');
    assert.match(text(), /连接会中断/);
    click('取消');
    click('停止');
    assert.deepEqual(calls, []);
    await click('确认停止');
    assert.deepEqual(calls, [['service','stop']]);
    const ro = await renderView(handlers, false);
    assert(!ro.find('重启') && !ro.find('停止'));
    ro.click('诊断');
    assert(!ro.find('恢复上一版') && !ro.find('清除节点和凭据'));
});

test('Polling: skip paused and hidden views; manual refresh recovers stale display without replacing controls', async () => {
    let reads = 0;
    const {click, text, poll, find, document} = await renderView({status: () => {
        if (++reads === 2) throw Error('private');
        return {...running, process:{threads:reads}};
    }});
    const original = find('重启');
    click('暂停自动刷新');
    await poll();
    assert.equal(reads, 1);
    await click('立即刷新');
    assert.match(text(), /状态更新失败/);
    await click('恢复自动刷新');
    document.hidden = true;
    await poll();
    assert.equal(reads, 3);
    assert.equal(original, find('重启'));
    assert.doesNotMatch(text(), /状态更新失败|private/);
    assert.match(text(), /3 个线程/);
});

test('Report: explicit allowlist, exclude raw RPC text, config, addresses, secrets and invalid counters', () => {
    const report = insights.report({...running, credential:'secret', configError:'private', events:'secret',
        linkMessage:'private', process:{rssKiB:100,threads:'private',name:'secret'}, supported:'private',version:'private'}, 'now', true);
    assert.doesNotMatch(JSON.stringify(report), /secret|private|vps|10808|rev1|443/);
    assert.equal(report.credential, null);
    assert.equal(report.remote, 'unknown');
    assert.equal(report.stale, true);
    assert.equal(report.rssKiB, 100);
    assert(!('threads' in report));
});

test('OpenClash: automatic groups require an explicit scoped confirmation, never automatic application', async () => {
    const {fields, click, text, calls, find} = await renderView({
        clashInfo: () => ({...info, isolationCount: 2}),
        clashPreview: () => ({...preview, isolationCount: 2, summary:'精确排除\n• GLOBAL\n• 测速'})
    });
    await click('OpenClash');
    assert.match(text(), /2 个自动收录组/);
    fields['ts-parent'].value = group;
    await click('预览联动');
    assert.match(text(), /GLOBAL\n• 测速/);
    assert(!find('确认应用联动'));
    assert(find('确认隔离 2 个自动组并联动'));
    click('取消');
    assert.deepEqual(calls, [['clashInfo'], ['clashPreview', group]]);
});

test('OpenClash: local search never selects a different parent or sends a query', async () => {
    const {fields, click, calls, text} = await renderView({clashInfo: () => ({...info,
        groups:[group,'Asia','Europe','test','Group','Other'], parent:group})});
    await click('OpenClash');
    const search = value => fields['ts-search'].attrs.input({target:{value}});
    search('地区');
    assert.equal(fields['ts-parent'].value, group);
    search('ASIA');
    assert.match(text(), /1 \/ 6/);
    assert.equal(fields['ts-parent'].value, '');
    search('missing');
    assert.match(text(), /没有匹配/);
    search('');
    assert.equal(fields['ts-parent'].value, '');
    assert.deepEqual(calls, [['clashInfo']]);
});
