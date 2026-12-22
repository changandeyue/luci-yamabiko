# luci-yamabiko · luci-app-tsubasa 0.5.1

[下载最新 LuCI 管理包](https://github.com/hurried9326/luci-yamabiko/releases/latest) · [所有 yamabiko IPK 和历史版本](https://github.com/hurried9326/luci-yamabiko/releases) · [Actions](https://github.com/hurried9326/luci-yamabiko/actions/workflows/release.yml)

保留原软件包名 `luci-app-tsubasa`、`tsubasa` 服务和 UCI 路径，可在旧版基础上升级。**310.29 与 301.01、300.x 及旧 rc 服务端不互通**，请按服务端代际选择客户端。自动更新管理面板不会切换 yamabiko。

### 构建和发布

- 分支 push 自动测试并构建 LuCI IPK（Actions artifact）。main 另按 `luci-v0.5.1-N` 发布带递增 opkg 修订号的管理包，设置为 Latest。正式安装请用 Release，不要用本地测试修订号的 artifact。
- 只构建不发版：在本次推送的最后一条提交消息中加入 `[skip release]`。仅跳过本次 push 的发布任务，不影响定时检查或手动运行。
- 每 6 小时检查 [AFK-in-RL/yamabiko 最新稳定版](https://github.com/AFK-in-RL/yamabiko/releases/latest)，也可手动运行工作流。只接受规范版本号的 Linux amd64 归档，校验 GitHub API 的 SHA256 后打包，不执行上游二进制。首次发布补齐旧版；新版本独立发布到 `yamabiko-v<版本>`，不替换已有同名 Release。新管理包内置所有已发布核心 IPK 的校验值。定时检查无变化不发版。
- 只需仓库自带的 `GITHUB_TOKEN`（发布任务 `contents: write`），无需 SSH 私钥、路由器凭据或第三方 token。上游遵循 PolyForm Noncommercial 1.0.0，IPK 随附 LICENSE、NOTICE 和第三方声明。构建成功不等于新协议或参数已实机兼容。

### 更新 LuCI 管理包

「内核 → 检查 LuCI 更新」只读指定仓库的 GitHub 最新正式版。管理包核对版本、架构、文件名、固定下载路径和 GitHub API 提供的 SHA256；信任边界为此仓库的发布权限及 GitHub HTTPS，不是独立发布签名。安装前还会在内存中读取 IPK 内部 control，核对包名、版本和架构。管理包自动更新跳过相同和更低版本；检查到新版本但客户端未完全停止时，不下载、不安装，等待下次任务。下载后及 opkg 预检后还会复核停机状态。安装会重载 rpcd，可能需刷新或重新登录。若状态不明请先检查 `opkg list-installed luci-app-tsubasa` 与诊断事件。

「内核」页显示本次开机以来最近一次自动更新或手动安装任务的时间、版本和状态。重新检查可刷新读数；超过三分钟未完成的任务显示结果未确认，不代表失败，也不会自动重试。状态保存在 `/var/run/tsubasa.update.json`，不包含下载地址或凭据。

可在 OpenWrt「系统 → 计划任务」中添加以下一行，每天设备时间 04:23 检查并自动更新 LuCI，删除该行即可关闭。软件包本身不覆盖用户的 crontab。请仅在信任该仓库持续发布权限时启用。

```cron
23 4 * * * [ -x /usr/libexec/rpcd/tsubasa ] && /usr/libexec/rpcd/tsubasa auto-update
```


面向 iStoreOS / OpenWrt 24.10、x86_64、opkg 的防回环测试版。LuCI 管理一个 yamabiko 客户端，SOCKS5 只绑定 `127.0.0.1`。独立模式不需要 OpenClash 或 Ruby。此前版本的软路由隔离结果不代表新防火墙逻辑已经实机验收。请先在隔离设备测试；从已联动的旧版升级前，先切回其他节点、解除旧联动、重启 OpenClash 并停止客户端。

## 节点选择、混合订阅与在线内核升级

[节点库 · 桌面](docs/library-041.png) · [节点库 · 手机长名称](docs/library-mobile-041.png) · [内核 · 手机深色](docs/core-mobile-041.png)（本地 Edge、模拟 LuCI 与示例数据，不是实机状态）

### 管理核心

- 「内核」页可单独更新 LuCI 管理包和 **yamabiko 客户端**，不更新 Linux、Mihomo 或 VPS。核心切换只支持项目构建且 SHA256 与管理器内置值一致的版本。上游 [yamabiko GitHub Releases](https://github.com/AFK-in-RL/yamabiko/releases) 的 Linux tar.gz 不是 IPK，不能直接安装。
- 打开「内核」或点击「重新检查」只核对本地状态，不联网。只预选同一系列（首段版本号相同）的更高版本，跨系列和回退必须手选。系列相同也不保证协议兼容。运行中可以「预下载配套包」。预下载后或在当前页面切回概览再返回，保留目标版本。确认双端兼容、预留 tmpfs 和 overlay 空间，切回其他代理，在概览停止客户端。回到「内核」选择「一键升级」或「回退内核」，确认后自动下载缺少的 IPK、校验、预演安装并切换版本。不需要浏览器上传文件。缺少软件源、任一包不可用或校验失败都不安装。
- 只接受 HTTPS 443；固定 GitHub API、项目 Release 及其附件 CDN 允许通过 OpenClash Fake-IP 访问，验证系统 CA 和原域名，订阅及其他镜像仍要求公网 IPv4，每个包最多 8 MiB、下载限时 14 秒；除 GitHub Releases 到 `release-assets.githubusercontent.com` 的一次跳转外不跟随重定向。校验成功才发布到 `/var/run/tsubasa-cores/`，重启后缓存清除。保留对 `/tmp` 已有同名包的兼容，安装前在私有目录重新复制并校验两包。
- 安装要求 procd 完全注销，先 `opkg --noaction`，安装后验证版本，失败尝试恢复。不要断电。若超时或状态不明，请检查 `opkg list-installed yamabiko` 和 `yamabiko -version`，不要盲目重试。升级后需手动启动并检测出口。

#### IPK 发布源（发布者或设备管理员）

按顺序使用以下来源。前两项是可选的固定 HTTPS **目录**，不含文件名、凭据、查询或片段。配置了指定目录就不再查找其他源。RPC 不接受自定义下载 URL、校验值或 opkg 参数。

1. 设备端 `/etc/tsubasa/core-source` 单行目录地址（管理员维护，不由浏览器写入）。
2. 发布者已将所需核心包发布到同一目录时，可用 `python build.py app --core-url https://downloads.example.org/tsubasa` 将该目录内置到管理包，示例域名须替换为实际发布地址。
3. 未指定目录时，从现有 `/etc/opkg.conf`、`/etc/opkg/*.conf` 的 HTTPS 源及本机 `/var/opkg-lists/` 索引中按原文件名匹配。必要时由管理员更新软件列表，插件不自动执行 `opkg update`。
4. 本机未匹配的包从 `https://github.com/hurried9326/luci-yamabiko/releases/download/yamabiko-v<版本>/yamabiko_<版本>-1_x86_64.ipk` 获取。

### 节点库

- 当前配置仍独立保存。使用「节点库 → 收藏当前」复制保存值，或「节点」填写服务器、密码和名称并设置传输项，选择「加入节点库」。最多 32 个手动节点，另支持 48 个订阅节点。所有节点共用当前本地端口，未配置时为 `10808`。按手动 / 订阅来源、名称、端点或端口筛选，仅在浏览器内执行；刷新列表保留筛选。顶部区分已保存、已应用、待重启与未启动。
- 一次只运行一个节点。点击节点行或「选择节点」先对照当前与目标端点、传输及生效范围，取消不写入。独立模式可仅改保存值，或明确切换并启动。立即应用时，后端会在写入前核对已确认的进程实例或完全停止状态；客户端已重启或状态不明时需刷新重选。收藏与订阅记录完全相同时仅标记一个「当前保存」，其余标记为「与保存值相同」。选中不同节点时，未入库的原配置会先收藏（需留出一个手动名额）。移除收藏或订阅不会删除当前独立保存值。切换会丢弃未保存的表单草稿。
- OpenClash 仍只使用一个回环入口，不将订阅节点逐个注入用户策略组。**先手动将父组切回其他选项并停止 Tsubasa**，确认原联动有效后再切换。仅接受符合防回环条件的公网 IPv4，预检新路由与 nft 规则并保留本地端口。确认后手动启动，启动前会重新安装并核对新端点保护。若联动状态、当前选择或路由无法核实则拒绝，不能用订阅绕过限制。若更新联动记录失败，请保持停机，重新核对联动并预览。

### HTTPS 订阅

- 「节点库 → HTTPS 订阅」支持一个可手动更新的来源，格式为每行一条 `tsubasa://密码@主机:端口?transport=tcp&obfs=tls&sni=域名#名称`，或整份文本的标准 / URL-safe Base64。特殊字符需百分号编码。按行跳过其他协议的 `scheme://…` 链接，即使第一行是其他协议也能识别。只将有效 Tsubasa 节点计入 48 个上限，更新后显示导入和跳过数量。没有可用节点、Tsubasa 链接格式错误、超限或非链接文本不会覆盖旧列表。仅支持分享链接解析器的 UDP、TCP 和现有混淆参数，不支持 Clash YAML、链式 `via` 或 `look` 等扩展。
- 仅在确认添加、更换或更新时访问。`https` 公网 IPv4 或域名、443 端口、系统证书校验、无重定向、8 秒、最多 256 KiB。固定通过校验的解析结果拨号；私网、本地、保留地址、Fake-IP 会被拒绝。请求使用路由器自身网络，仍受现有路由和透明代理策略影响。请只使用可信订阅并在选择前核对端点。获取或校验失败时保留旧列表。成功只替换订阅部分，不切换、不重启、不改手动节点。
- 节点凭据和订阅 URL 存在 `/etc/tsubasa/profiles.json`（目录 `0700`，文件 `0600`，非加密）。请保护设备及备份。浏览器不回读原始凭据、URL 或响应，不写入诊断报告。清除节点和凭据会同时清除节点库与订阅。节点修改和清除均检查版本，避免旧窗口覆盖新修改。

## 0.3.1-1 手动出口检测与父组选择

- **概览 / 诊断 → 检测公网出口 → 开始检测**：要求写权限、客户端已运行、保存版本已应用、本地 SOCKS5 握手成功。由路由器并行访问 `https://1.1.1.1/cdn-cgi/trace` 和 `https://api.ipify.org/`，各限时 8 秒。两个服务会看到代理出口 IP。使用系统 CA 校验证书，需安装有效的 CA 证书（如 `ca-bundle`）并校准时间。仅通过当前 yamabiko 的回环 SOCKS5 连接，不接受自定义 URL，不跟随重定向，不使用环境代理或直连回退。普通刷新、后台轮询和下载报告均不触发外部请求。
- **解读结果**：仅对有效的公网 IPv4 做本机比对。服务器为域名或 IPv6 时不解析为 IPv4 猜测；出口不同可能是 NAT 或多出口所致。某一项失败不等于代理故障，耗时包含整个 HTTPS 请求。客户端只收到结果码和耗时，不回传检测到的地址和响应原文。检测结果只保留在当前页面，发现配置、进程实例变更或本地代理失效时清除，不写管理事件和脱敏报告。
- **OpenClash → 刷新联动状态**：打开联动页或刷新联动信息时，已启用联动才查询回环控制器 `GET /proxies`。先核实连接由 OpenClash 核心接收，再发送本机配置的认证头。分别展示联动设置、生成配置与父组是否直接选中 `Tsubasa`；若父子组或 SOCKS5 节点结构不符，或控制器无法核实，会单独提示，不假定「未选中」。不返回控制器密钥、完整响应或其他当前选项，不写入选择。
- 上述两种读数相互独立。手动出口检测绕过 OpenClash 策略选择，只验证这次经 yamabiko 的 HTTPS 请求；选中组也不意味着所有 LAN 流量均经过它。

## 0.3.0-1 OpenClash 联动试验版

新增 `include-all` 隔离预览、自动组名单确认与生成后核对。联动仍需手动接入和单独的变更窗口。**不要把演练通过当作已经启用防回环或出口可用。**

### 第一步：不安装、不重启的只读演练

```powershell
python tools/link_check.py wrt --parent "节点选择"
```

将 `wrt` 替换为已配置的 SSH 主机名。脚本使用本工作区的 Ruby 适配器，在路由器内存中处理当前生成文件，不需要先升级插件。适用于尚未注入的配置。只返回计数和检查结果，不下载配置、不访问控制器、不执行钩子、不改防火墙。`PASS` 仅指生成副本、结构验证、模拟 YAML 再序列化、父组顺序、反向还原和磁盘原文核对通过。钩子、进程及路由情况需分别看输出。不会对现场配置执行 `Mihomo -t`，以免引发缓存或资源下载。

### 自动组兼容范围

- 只对含静态节点、没有动态 `proxy-providers` 的自动收录配置开放。最多 128 个自动组，仅支持 `select` / `url-test`，不接受有 `use` 成员或 `exclude-type` 的自动组。`include-all` / `include-all-proxies` 必须为布尔值，原 `exclude-filter` 必须是非空单行字符串或不存在。
- 不关闭自动收录。在生成副本中为列出的组加 `exclude-filter: '^TS · 自建 VPS$'`；已有排除条件时在其前面加入 `^TS · 自建 VPS$|`，保留原表达式和正向筛选。这也适用于配置里显式定义的自动 `GLOBAL`，不会把 `GLOBAL` 当父组。此措施只约束 YAML 中的自动组，不隐藏核心的内置代理总表，也不改变通过原父组间接引用的行为。
- 非自动、无过滤条件、有显式成员的手选组才可作父组。预览列出自动组完整名单。确认范围与节点、父组、配置内容一起参与预览校验；生成时若自动组增减或改名，跳过本轮注入，需重新确认。旧版意图不视为已同意隔离自动组。
- 本地 `TestOfflineGroupMembership` 使用合成 YAML 和仅绑定回环的临时 Mihomo，连续生成三次，比较同一核心在注入前后返回的手选、测速、正向过滤、排除过滤、空匹配、GLOBAL 组成员和顺序，并检查父组原默认项。它不接入实机，也不验证设备上的 Smart 分支或用户实际选择。

### 现场测试关卡

1. 先记录当前父组选中项、各自动组成员和顺序，保留旧 IPK、配置及用户覆写脚本备份，确认本地有独立管理通道。未约定变更窗口前停在只读演练。
2. 获准后安装管理包，仅预览并核对名单、脚本接入状态、路由及 nft 预检。安装会重新加载 rpcd。未接入脚本也可先预览副本；确认前不要改动现有选择。
3. 另行确认允许重载后，再按下方联动步骤操作。重载后先核对父组末尾仅增加 `Tsubasa`，原选中项和自动组成员顺序不变。如异常，勿切换；按照「恢复、升级、清理」撤销。
4. 客户端启动并确认本地握手、输出链与出口保护正常后，才手动选择新组。用受控请求验证实际出口，同时观察命中和拦截计数；测试后先切回原项。不要靠面板延迟判断远端认证成功。

## 0.2.1-1 面板更新

[桌面概览](docs/overview.png) · [手机深色表单](docs/mobile-node.png)（本地 Edge + Argon 静态样式，示例数据，不是实机运行截图）

- **概览**：显示采集时间、客户端常驻内存与线程数（从 `/proc` 读取，不可读时省略）、最近事件。可暂停自动刷新或手动刷新。页面在后台时不发起定时查询；这不会暂停服务或防回环监控。停止、重启客户端均需确认。
- **编辑**：节点和传输共用一份内存草稿。预览前检查端口、密码、SNI 和路径数，预览显示「保存值 → 本次值」。另一窗口保存后不会自动覆盖本页草稿，点「重新载入」并确认才会丢弃。刷新整个浏览器页面仍会丢失草稿。
- **保存与回退**：参数未改且密码留空时，重复保存不写新版本、不挤掉回退记录；「预览并应用」仍会启动或重启客户端。恢复前通过限写权限的 `rollbackPreview` 按需读取上一版公开参数，不返回密码；确认后再次核对版本并执行保存校验。
- **诊断**：「下载脱敏报告」在浏览器本地生成 JSON 快照，仅包含采样时间、状态标记、版本匹配结果及资源计数，不包含地址、端口、配置、凭据、组名、路由或事件原文。不是远端连通性测试。
- **OpenClash**：候选父组超过 5 个时可本地搜索，过滤不会自动选择其他组。保持原有联动限制，不自动修改覆写脚本或重启服务。

## 安装与首次使用

将 `dist` 中当前管理包、配套核心 IPK 和 `SHA256SUMS` 放入测试设备的 `/tmp`，首次只安装其中一个核心。执行以下命令会安装软件、创建 `tsubasa` 服务账户并重新加载 rpcd，可能需要重新登录 LuCI；不会重启路由器或 OpenClash。

```sh
cd /tmp
sha256sum -c SHA256SUMS && \
opkg install ./yamabiko_1.0.0-rc.2.5-1_x86_64.ipk && \
opkg install ./luci-app-tsubasa_0.5.1-1_x86_64.ipk
yamabiko -version
ubus -v list tsubasa
ubus call tsubasa status
```

1. 打开「服务 → Tsubasa」。首次安装不自动启动，也不接管 DNS、透明代理、路由或防火墙。
2. 在「节点」中填服务器、端口和密码，或在浏览器中解析一条 `tsubasa://` 链接。默认本地端口 `10808`。导入只填表，不立即写入。链接未携带的传输参数会重置为核心默认，请核对 FEC、混淆和流模式。
3. 「预览并保存」只更新持久设置；「预览并应用」确认后重启客户端。错误输入、版本不匹配或端口被占用时不替换已保存配置。此检查不验证远端密码。要在开机时运行，在概览中单独开启自启。
4. 概览分别显示进程、本地 SOCKS5 握手和上次手动公网出口检测结果。诊断的路由检查仅查询本机状态，并不代表已验证出口。管理事件不记录密码、链接或原始核心日志。

## 可选 OpenClash 联动

针对 0.47.156 生成流程。原生 YAML 模块不能独立完成按父组名称匹配、冲突检测和提交前验证，因此提供可移除的自定义脚本入口。插件不自动改写用户脚本。

1. 先确认独立模式可用，然后**停止客户端**，避免将已有的未受保护连接带入联动。可以保留 OpenClash 本机代理。要求 Ruby/Psych、`/etc/openclash/clash`、fw4、`/usr/sbin/nft`、支持 `uid`/`ipproto`/`dport` 的 `ip-full` 和独占的 `tsubasa` UID。仅支持真实公网 IPv4 端点、逻辑接口 `wan` 在线且 TCP 和 UDP 均经同一普通网关出口设备；不支持域名、Fake-IP、IPv6 端点或无法确认的多 WAN 路由。自动收录组另须符合上面的隔离条件。
2. 需要启用时，备份已有 `/etc/openclash/custom/openclash_custom_overwrite.sh`。保留其内容，在最后的 `exit 0` 之前、其他同步覆写之后，独立加入一行：

   ```sh
   [ ! -x /usr/libexec/tsubasa-hook ] || /usr/libexec/tsubasa-hook "$1"
   ```

3. 在 LuCI 的「OpenClash」页刷新，选择有明确成员的 `select` 父组，预览并确认。不将 `GLOBAL`、测速组、纯 provider 组当作父组；同名冲突、循环、缺失引用、无法隔离的自动组、非安全 YAML 别名或仍有异步覆写时跳过。允许在 DNS 子树内部复用已定义的纯标量列表，禁止跨到策略组或其他配置。仅对标准 `/etc/openclash/config/<名称>.yaml` 或 `.yml` 生效，配置上限 16 MiB。
4. 确认和解绑会清除 OpenClash 的快速启动时间戳缓存 `/tmp/openclash.change`，不会重启服务。手动重启 OpenClash 后，新生成的临时副本通过 `Mihomo -t` 才写回 `/tmp/<名称>.yaml`。不会写订阅原件。若订阅更新或配置切换触发完整生成，将重新检查，不自动切换当前选择。快速启动本身可能复用上一次生成结果。
5. 核对原父组成员和顺序。在概览启动 Tsubasa，刷新联动状态，检查出口保护、输出链和计数器，再在 OpenClash 中手选 `Tsubasa → TS · 自建 VPS`。新增节点不声明 SOCKS UDP 能力，外层传输仍可能使用 UDP。客户端停用时不移除用户已选组，不主动回落到直连。

### 防回环的范围与限制

- 预览和配置生成只做检查。已联动的客户端启动前，按当前系统 UID、VPS 地址、服务器端口及协议，在实际存在的 `inet fw4 openclash_output`（TCP）和 `openclash_mangle_output`（TCP/UDP）链首加入 `counter return`。不写 OpenClash UCI、不添加 `DIRECT`、不加地址白名单、不修改 LAN 转发。其他账户即使访问同一 IP、同一端口也仍按原策略处理。不要用 `tsubasa` 账户运行其他服务。
- 同一 nft 事务建立独立 `inet tsubasa_guard` 表。OUTPUT 优先级 301，在标准 OpenClash 打标、重定向之后，针对该 UID 只允许本地回环应答，以及符合目标地址与端口、未打标且走预期 WAN 设备的 TCP/UDP；其余丢弃。表和链首规则回读一致才启动。自定义打标、非标准链、其他优先级更晚的处理均未验收，可能导致不可用。检查计数不等于远端收到数据或认证成功。
- procd 独立 `guard` 实例约每 5 秒核对进程、路由和规则。普通 OpenClash 重建链时独立表仍在，监控会补回缺失或移位的精确规则。若独立表丢失、UID/路由异常或修复失败，监控请求停止客户端并写入诊断事件。排查后手动启动。若外部程序清空整个 ruleset、停掉监控或改动内核路径，轮询存在检测窗口，不能保证零回环。开机时若 WAN 尚未就绪，请联网后手动重试。
- 停止客户端不解除联动；规则保留到解绑或系统重启。解绑只清理具有本插件标记且结构符合预期的规则和专用表，遇到冲突会拒绝覆盖。服务账户不得复用于其他进程。

## 恢复、升级、清理

- 解除联动：先手动选回原节点，停止 Tsubasa，在 LuCI 解除联动，再手动重启 OpenClash 并核对节点和引用已移除。旧节点仍在生成配置时会阻止独立启动。之后可删掉自己加入的那一行。无需恢复旧订阅。修改服务器、端口或恢复上一版节点前也应先解除联动。
- 节点回退：「诊断 → 恢复上一版」，核对后重启服务。保留的是**上一版保存值**，不代表它已通过远端验证。普通设置在 `/etc/config/tsubasa`，密码与回退记录在 `/etc/tsubasa`，均需妥善保护。运行配置放在 `/var/run/tsubasa`，停止时清理。
- 更新：保留旧 IPK，单独安装对应新包；手动回退可使用 `opkg install --force-downgrade ./旧版本包名.ipk`。仅启用内置目录支持、与服务端匹配的版本。LuCI 内核切换只支持停机操作；手工执行核心包升级时，旧 postinst 可能对运行中且无待应用修改的兼容客户端尝试重启。不会自动更新服务器。
- 完全清理：先解除联动、停止服务，在「诊断」明确清除节点与凭据，再执行 `opkg remove luci-app-tsubasa`。核心可单独 `opkg remove yamabiko`。普通卸载保留节点、密码、回退数据和服务账户；钩子行有可执行文件检查，管理包不存在时不会调用。

## 本地构建与复测

Python 3.10+、Go 1.22+、curl。首次安装示例使用本地版本 `0.5.1-1`，Release 请替换为实际文件名。无需 SDK、WSL、npm 或第三方 Python 包。`build.py app` 只构建管理包，`build.py core` 只打包已缓存核心，`--download` 明确允许下载缺失的固定版本。构建会更新当前版本的 `dist/SHA256SUMS`，并核对 [yamabiko 上游归档](https://github.com/AFK-in-RL/yamabiko/releases/tag/v1.0.0-rc.2.5) 的 SHA256，核心包内含 PolyForm Noncommercial 1.0.0、NOTICE 和第三方许可。

```powershell
python build.py --download
python tests/packages.py -v
python tests/release_test.py -v
node --test tests/view.test.cjs
go test -count=1 -v ./backend
```

完整离线测试还需 Ruby + Psych + Minitest，以及 Mihomo。此工作区已缓存 [Ruby 4.0.10](https://github.com/oneclick/rubyinstaller2/releases/tag/RubyInstaller-4.0.10-1) 和 [Mihomo v1.19.35](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35)，它们不随 IPK 分发：

```powershell
$env:RUBY_TEST_BIN=(Resolve-Path .cache/rubyinstaller-4.0.10-1-x64/bin/ruby.exe).Path
$env:MIHOMO_TEST_BIN=(Resolve-Path .cache/mihomo-windows-amd64-compatible.exe).Path
& $env:RUBY_TEST_BIN tests/adapter_test.rb
go test -count=1 -v ./backend
```

未设置上述两个变量时，Go 会跳过 `TestOfflineMihomo` 和 `TestOfflineGroupMembership`。可选 `python tools/preflight.py root@router.lan` 使用已有 SSH 密钥和已知主机记录，只读检查系统环境，不部署软件。

### Linux 防火墙内核复测（另行运行）

在有 Go、`ip`、`/usr/sbin/nft` 和命名空间权限的 Linux 测试机上以 root 执行 `TSUBASA_TEST_NFT=1 go test -count=1 -v -run '^TestNftNamespace$' ./backend`。测试只在新建的 PID 和网络命名空间中配置模拟 fw4、回环出口和本地 UDP 收发；不能隔离即失败。验证不同 UID 访问同一目标时仅服务 UID 豁免、链重建后被打标的包遭到拦截、恢复与解绑。此测试不运行真实 OpenClash，不能替代设备上实际的 TCP 重定向、TUN、WAN 及订阅重载测试。

## 软路由隔离复测

在本机完成构建后执行 `python tools/router_test.py root@router.lan`。这不是安装命令，也不是只读检查。它通过 SSH 在设备 `/tmp` 创建临时目录，校验管理包与两个核心 IPK，再在独立的 PID、网络和挂载命名空间及 chroot 内运行 opkg、ubusd、rpcd、procd。测试使用合成账户和配置，不接入宿主 ubus，不操作现网服务。退出时清理临时目录。要求可信的构建产物、管理员权限、足够的 tmpfs 空间及相应内核支持；不支持命名空间时不会退回宿主环境执行。

- 测试环境按 iStoreOS 24.10.6 x86/64 的工具路径构建，只从隔离副本的 opkg 数据库剔除宿主的这两个软件包记录，不复制宿主节点配置。存在本机缓存 `.cache/previous/luci-app-tsubasa_0.1.0-1_x86_64.ipk` 且校验匹配时，先安装旧版，再验证运行中升级。
- 如需测试隧道，将 [tsubasa 同版本上游归档](https://github.com/AFK-in-RL/tsubasa/releases/tag/v1.0.0-rc.2.5) `tsubasa-1.0.0-rc.2.5-linux-amd64.tar.gz` 放到 `.cache/`，脚本会核对固定 SHA256。设备需有 `/dev/net/tun`。服务端只在隔离网络内创建 TUN，不启用网关；客户端仍是 SOCKS5 模式。缺少归档会跳过回显和崩溃恢复测试。服务端不随 IPK 分发。
- 检测到 Ruby 和 OpenClash 核心时，使用它们的副本与合成 YAML 测试预览和拒绝路径，不启动真实 OpenClash。

## 0.4.1-1 本地复测（2026-12-22）

- 模拟 LuCI/RPC、Go（含离线 Mihomo）、Ruby、IPK 结构与清单测试。通过本地 HTTPS 测试服务下载两份真实构建的 IPK，验证缓存、错误散列、超限及重定向拒绝，未连接生产软件源。Windows 主机不支持创建符号链接时，对应子用例跳过。
- 未在设备安装此版本，尚未执行新版本的路由器隔离测试、公网 IPK 下载与实机升级、真实订阅和联动切换。下列记录仅对应旧版。

## 0.4.0-1 验收范围（2026-12-22）

- `tools/router_test.py wrt` 在隔离命名空间内验证旧管理包升级、核心运行中拒绝切换、完整尺寸 RPC 上传分片、错误散列拒绝、停机升级到 301.01、停机回退到 rc.2.5、节点库保存及切换、过期请求拒绝、卸载重装和清除。两个客户端版本均对隔离的 rc.2.5 测试服务端完成 SOCKS5 TCP 和 UDP 回显；不能推断生产环境的公网 UDP 或所有流配置兼容。
- 本地模拟 LuCI、私有节点库存储、HTTPS 测试服务和订阅解析测试不使用现网秘密。未在宿主安装该版本，未用真实订阅源、实际联动端点切换或生产核心升级验收。

## 0.3.1-1 临时后端验收（2026-12-22）

仅适用于已安装、已联动、保护生效且客户端运行中的 x86_64 设备。使用本地可信构建产物，核对清单和临时 ELF 校验值，在设备私有 `/tmp` 目录执行管理器，结束后清理。不安装 IPK、不改服务或策略。第二条命令会向上文的两家外部服务各请求一次，按需单独运行：

```sh
python tools/diagnostics_check.py wrt
python tools/diagnostics_check.py wrt --probe
```

- `wrt` 实测：过期实例请求被拒绝；两家返回的公网 IPv4 都与配置的 VPS 一致，Cloudflare 1813 ms，ipify 6228 ms。保护通过计数 1897 → 1951，拦截仍为 0。父组存在对应子组，前后均未直接选中。进程 PID、UCI、联动设置、订阅原件、生成配置、覆写脚本、已安装管理器与 nft 规则结构均未改变。
- 上述出口结果来自安装前的临时后端，未切换 LAN 流量。前端经过模拟 RPC 回归，不能代替部署后的浏览器验收。

### 正式升级（2026-12-22）

`wrt` 核对新旧管理包与已安装文件、通过 `opkg --noaction` 后，从 0.3.0-2 原位升级至 0.3.1-1。安装文件校验通过，rpcd 已注册 `exitCheck`；`status` 和 `clashInfo` 确认运行、握手、联动和防护正常，父组未直接选中 Tsubasa。Mihomo、yamabiko 与 guard PID 未变，UCI、凭据、订阅和生成配置、钩子、核心及 nft 规则结构未变。未重新发起公网检测或改动开机自启。

## 0.3.0-2 实机联动验收（2026-12-22，预检之后的维护窗口）

- 试点 iStoreOS 24.10.6 / OpenClash 0.47.156：升级管理包、保留原脚本并接入生成钩子，确认联动后完整重启 OpenClash 一次。比对前后控制器：26 个原手选组保持原选择；13 个自动组成员和顺序不变；「节点选择」9 → 10，末尾新增一个 `Tsubasa`，其下仅一个 `TS · 自建 VPS`。订阅原件与生成配置中的规则列表不变。
- 启动客户端和监控后，两个 IPv4 输出链及独立保护表通过回读。经本地 SOCKS5 请求两个独立 HTTPS 服务（IP 与域名），返回的 IPv4 都与配置的服务器一致；Mihomo 对新组和节点的定向 HTTPS 测试均成功，UDP 外层豁免计数增加，观察期内保护表拦截计数为零。未将现网父组切换到新组，未改客户端自启设置。
- 本次未覆盖 LAN 终端选中新组后的透明代理、线上订阅更新、整机重启、丢包恢复、SOCKS UDP 实际出站与 TCP 外层传输。不能将一次测试结果视为长期可用性保证。

## 0.3.0-2 实机预检与隔离测试（2026-12-22）

- 已安装的 0.3.0-1 在 `clashInfo` 和 `routeCheck` 中通过 `nft -c` 和 TCP/UDP 路由预检，但 `clashPreview` 失败。设备 Smart 分支在缺少 OpenClash 的 `SAFE_PATHS` 时连原配置也拒绝。匹配环境后，运行中核心占用缓存时 `-t` 会提示缓存锁等待，实测约 8.7 秒，超过旧版 6 秒限制。
- 0.3.0-2 仅在启动脚本含已知 `procd_set_param env SAFE_PATHS=/usr/share/openclash:/etc/ssl` 声明时为校验子进程补齐该固定值，不执行脚本、不关闭路径检查。校验超时调整为 15 秒，超时仍拒绝写回。设备 `/tmp` 中的临时后端校验「节点选择」和 13 个隔离组约 9 秒通过。未接入钩子，`ready=false`，无确认令牌。没有升级已安装版本、提交联动或重启 OpenClash。
- 复测命令：`python tools/link_sandbox.py wrt`。这不是只读命令：需要管理员 SSH、足够的 `/tmp` 空间、Go 及命名空间支持。上传本地编译的测试程序，复制设备已安装的适配器、Ruby、Smart 核心、nft 和依赖到临时目录，在独立的网络、PID、挂载命名空间及 chroot 中使用合成配置。不能隔离则退出，不复制现网订阅和控制器配置，结束后清理临时目录。
- `alpha-smart-g2e80ed7` 下合成配置连续生成三次的运行时组成员对比、隔离网络内的 nft 规则安装、UID 区分、链重建后拦截、修复与清理通过。现网生成文件、订阅、两个输出链及 Mihomo PID 核对未变。未验证真实覆写执行、订阅重载、实际 WAN 流量防回环、远端认证或公网出口。

## 0.3.0-1 测试记录（2026-12-22）

- Windows 本地：Go 14 项（含离线 Mihomo 配置检查与运行时成员比较）、`go vet`、Ruby 11 项、模拟 LuCI/RPC 22 项、IPK 3 项通过。
- 试点设备仅只读演练：20 个可选父组、13 个自动组，「节点选择」9 个显式成员。内存生成、反向核对及再次序列化通过。两条 IPv4 输出链存在，TCP/UDP 路由查询均经 WAN 网关。未确认钩子接入，客户端未注册。
- 尚未升级设备、安装或提交规则、重载现网 OpenClash，也未测试当前 Smart 核心的实际成员、订阅刷新、处理真实流量或出口认证。

## 0.2.1-1 本地复测记录（2026-12-21）

- Windows：Go 12 项（含离线 Mihomo）、`go vet`、Ruby 9 项、Node 模拟 LuCI/RPC 21 项、IPK 3 项通过。使用本地 Edge、LuCI DOM 和 Argon 样式对模拟数据做了渲染检查。
- 实机仅进行只读环境核对，未安装此包，未运行路由器隔离测试。新增的隔离测试用例尚未实机运行。未验证真实 LuCI 写入、内核防回环、联动重载及远端出口。

## 旧版 0.1.0-2 验收记录（2026-12-21，不含新增的防回环实现）

| 项目 | 结果 |
|---|---|
| 本地 | Go 单元及 Mihomo 离线集成、模拟 LuCI/RPC、Ruby 结构校验、IPK 与校验清单通过 |
| iStoreOS 24.10.6 隔离环境 | opkg 安装、rpcd 注册、运行中升级管理包、procd 启停/重启和崩溃恢复、自启开关、端口冲突及端点变更保护、配置回退、卸载重装和凭据清除通过 |
| 双端 rc.2.5 | 通过 SOCKS5 CONNECT 和 UDP ASSOCIATE 向服务端隧道地址的 20000 端口收发回显，核对来源为客户端隧道地址；不是公网出口测试 |
| OpenClash 0.47.156 | 现网只读解析出 22 个含明确成员的候选父组，包括「节点选择」。本机代理和自动收录检查阻止联动。隔离样例通过设备 Mihomo `-t`，未写入现网配置 |
| 尚未验收 | 浏览器真实交互、整机重启、真实 VPS 认证与公网出口、断线恢复、实际防回环、在线订阅刷新、配置切换、原选中项保留、核心包升级与降级 |
