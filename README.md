# router-monitor v1.6.24（免 Python 静态版）

路由器状态监控面板，直接读取 Linux `/proc`、`/sys`、`iw`、DHCP/ARP 和 conntrack。提供五页签：**概览、网络、设备、网络唤醒、运维更新**。

这一版使用 **Go 静态二进制**，不需要 Python、`python3`、opkg、pip、LuCI、CDN 或前端构建工具，适合小米路由器 RC06（IPQ9574 / aarch64 / OpenWrt 18.06）这类系统。

GitHub 更新仓库：<https://github.com/Polarisazz/router-monitor>

![界面预览](preview.png)

> 预览图使用 `--demo` 演示数据渲染，只用于展示布局；正式启动不会生成演示数据。

## v1.5.0 ～ v1.6.0 新增内容

- 新增 **WAN 质量探测**：TCP 延迟、抖动、丢包、DNS 解析耗时；探测目标和间隔可配置。
- 新增 **网络页**：WAN 状态、断开原因、协商速率、IPv4、conntrack、全部网卡 RX/TX、包数、错误/丢包、MTU、MAC、桥接关系和链路状态。
- 新增 **Wi-Fi 客户端**：合并 `ubus hostapd`、`ubus iwinfo`、`iw station dump`、hostapd 控制套接字、`iwinfo` 和桥表读取信号、噪声、SNR、速率、收发字节、连接时长和重传次数；没有噪声数据时显示 `—`，不伪造 SNR。
- 新增 **局域网设备页**：合并 DHCP 租约、ARP 表和 conntrack，显示连接数、端口数、近似流量、最近活跃时间和疑似扫描提示。
- 新增 **历史与告警页**：1 小时 / 6 小时 / 24 小时趋势图、CSV 导出、温度/conntrack/磁盘/WAN 告警记录。
- 新增 **告警通知**：状态变化时可推送到 Telegram、ntfy 或任意 JSON Webhook；恢复时也会发送恢复事件。
- 新增 **运维页**：更新历史、持久化备份列表、页面内发起回滚、日志查看、诊断包下载、配置导入/导出。
- 更新器新增 **持久化备份和手动回滚**。更新前自动保存二进制、网页、启动器、更新器和版本文件；启动或健康检查失败会自动回滚。
- v1.5.1 修复 jsDelivr `@latest` 缓存旧版本导致“检查不到更新”的问题：更新器会先读取 jsDelivr 版本目录，并用 GitHub raw 的 `main/VERSION` 兜底，再切换到不可变的 `@<版本号>` 下载。
- v1.5.2 在版本发现阶段增加 GitHub `tags.atom` / `releases.atom` 兜底；即使 jsDelivr 版本目录和 GitHub raw 都还在缓存旧版本，也能立即发现刚发布的标签并从不可变地址下载。
- v1.5.3 在运维页加入 **检查更新 / 立即更新** 按钮，更新完成后网页自动刷新，不再需要每次 SSH 手动执行命令。
- 修复趋势图画布在每次定时刷新后把已放大的像素高度再次乘 DPR、导致内存卡片和图表区域随时间不断变长的问题。
- v1.5.4 把设备页拆成 **直连局域网设备** 和 **跨网段 / VPN 记录**：只有 ARP/DHCP 能确认的设备才归入直连，只有 conntrack 的私网地址单独展示，不再看起来像未知局域网设备。
- 设备来源增加 `ARP` / `DHCP` / `conntrack` 标签，并修正 conntrack 只读取最后一个方向导致上传、下载和远端端口不准确的问题。
- v1.5.5 修复 `/data` 空间较小时更新器在“创建持久化回滚备份”阶段中止的问题：会先删除旧备份腾出空间；仍然不足时改用 `/tmp` 临时备份完成本次升级和自动回滚。
- 运维页现在直接显示更新器日志；关闭网页不会终止后台更新，但需要重新打开页面确认结果。
- **SWAP 未配置**时显示“未配置（仅用物理内存）”，不再显示空白进度条。
- 存储列表固定 **`/tmp` 在 `/mnt` 上方，并将 `/mnt` 置底**。
- 大屏布局铺满可用宽度；首行 CPU、内存、系统信息等宽等高，移动端表格只在自身容器内横向滚动。
- v1.5.6 将顶部五个页签改为 **等宽五列**，自动均分整行；流量列表行距与存储列一致，上下行速率按固定列对齐。
- v1.5.7 概览页流量卡片直接展示全部网络接口，不再只显示前 6 个或提示跳转“网络”页。
- v1.5.8 重排运维页：持久化备份移到更新状态右侧，更新器日志与服务日志并列，更新历史与配置诊断并列。
- v1.5.9 将更新器日志与服务日志的双栏区域移到运维页最底部。
- v1.5.10 修复 jsDelivr `@latest`、版本目录和 GitHub 元数据同时缓存旧版本时的误判：更新器会读取全部版本候选和 GitHub 标签，并从本机版本之后继续探测不可变标签，避免把 `1.5.8` 误报成远端仅 `1.5.7`。
- v1.5.11 修复部分小米 / OpenWrt 固件上 `iw station dump` 返回空导致 Wi-Fi 页面显示 0 个客户端的问题：优先读取 `ubus call hostapd.<接口> get_clients`，再合并 `iw`、hostapd 控制套接字、`iwinfo assoclist` 和桥转发表；自动合并 `wl*` 与 `wifi*` 镜像接口，并在诊断包的 `wifi_probe` 中保留各来源的原始结果。
- v1.5.12 针对小米 `qcawifi` 的 `iwinfo assoclist` 表格补充速率、收发字节和空闲时间解析，并增加 `ubus call iwinfo assoclist` 结构化来源；连接时长未知时显示 `—`，不再显示误导性的 0 秒。
- v1.5.13 让 WiFi 客户端继承无线接口的信道，并用可用性标记区分真实的 `0` 与数据源未提供的重试/失败计数；未知值显示 `—`，不再伪装成真实统计。
- v1.6.0 集成 **WOL 网络唤醒** 独立页签：图形化添加、编辑、删除设备，单台 / 全部唤醒，在线设备一键预填，唤醒历史与结果；设备表持久化到 `/data/router-monitor/wol.json`。
- v1.6.0 支持 **巴法云 / 小爱同学**：TCP 长连接、每 30 秒心跳、断线重连，收到 `on` 后发送魔术包并在 3 秒后自动复位开关；无需 Python、`nc` 或 `ether-wake`。
- v1.6.0 安装器和更新器都会幂等注册 `firewall.router_monitor`（`type=script`、`reload=1`），升级后仍保持开机自启；WOL 页直接显示自启动状态。
- v1.6.1 修复发布校验值按 Windows CRLF 生成、导致更新器下载 LF 文件后 SHA-256 不一致的问题；新增 `.gitattributes` 统一文本文件使用 LF，避免同类问题再次出现。
- v1.6.2 修复版本发现逻辑：GitHub 标签现在始终参与比较。此前当 GitHub raw 的 `main/VERSION` 被 CDN 缓存为某个中间版本（例如 `1.6.0`）时，更新器会误以为已发现更新而跳过更高的 `v1.6.1` 标签。
- v1.6.3 调整顶部页签：**网络唤醒** 移到 **记录/告警** 左侧；页签名称改为“记录/告警”和“更新/运维”。
- v1.6.4 将“记录/告警”和“更新/运维”合并为 **运维更新** 页：历史曲线与告警在上，更新、备份、日志与诊断在下；顶部页签调整为五列。
- v1.6.5 优化更新器下载顺序：优先使用 gcore 节点，并把单节点下载超时从 180 秒降到 60 秒。避免 jsDelivr 的 fastly 节点把 `web/index.html` 301 跳转到 GitHub raw 后长时间卡住。
- v1.6.6 在概览顶部 DNS 右侧新增 **在线终端**：只统计 ARP 表中当前在线、且地址属于 `192.168.31.0/24` 的局域网设备。
- v1.6.7 细分设备页：按 Wi-Fi 5GHz、Wi-Fi 2.4GHz、有线、访客网络、米家 / IoT 和离线设备分组，支持“全部 / 在线 / 离线”筛选；同一 MAC 的多个 IP 会合并显示，并补充接入方式徽标、信号强度格和 `dBm` 数值。
- v1.6.8 精简网络唤醒页“运行状态”：保留“开机自启：已启用”状态徽标，移除下方重复的防火墙注册说明和启动脚本路径。
- v1.6.9 移除网络唤醒页“运行状态”下方冗长的 IPv4 接口列表，仅保留“局域网接口”输入框的自动补全候选。
- v1.6.10 修复设备页 Wi-Fi 客户端偶发显示“频段未知”：桥表记录会用所属无线接口的频段和信道补齐；局域网设备新增“上线时间/下线时间”，按约 10 秒采集周期记录，并持久化到 `/data/router-monitor/device-sessions.json`。
- v1.6.11 合并设备页的 Wi-Fi 5GHz 与 Wi-Fi 2.4GHz 分组，统一显示为一个 Wi-Fi 分组；每台设备仍保留 5G / 2.4G 接入徽标，并在分组标题旁显示两种频段的数量。
- v1.6.12 修正设备页“疑似扫描”误报：扫描判定改为只统计 TCP，并按同一远端目标聚合同一设备的不同目标端口；抖音直播等 UDP P2P 流量以及大量不同目的地共用 443 端口的正常连接不再触发告警。
- v1.6.13 调整设备页 Wi-Fi 排序：合并组内 5GHz 设备优先，未知频段居中，2.4GHz 设备固定排在最后，同时保留组内按流量和连接数排序。
- v1.6.14 精简网络页 Wi-Fi 区块，仅保留接口摘要和采集来源，移除客户端明细表；客户端的频段 / 信道与协商速率并入设备页的 Wi-Fi 设备行。
- v1.6.15 在概览“流量”卡片的上行 / 下行速率下方增加 WAN 累计下行与累计上行；无 WAN 接口时回退显示总累计流量。
- v1.6.16 新增**持久化流量账本**：网络页提供今日 / 本周 / 本月 / 今年流量统计、自选起止日期查询和按天明细；累计数据写入 `/data/router-monitor/traffic.json`，服务和路由器重启后仍会保留。概览的累计上下行也改为读取该账本，不再随路由器重启归零。
- v1.6.17 修正流量按天统计的时区：默认按 UTC+8 划分自然日，避免路由器系统时钟为 UTC 时“今日”与浏览器日期错开；可在 `config.json` 用 `timezone` 指定 IANA 时区（如 `Asia/Shanghai`）或 `UTC+8` 这类固定偏移。升级时会自动把旧的 UTC 日桶迁移到本地日期。
- v1.6.18 修正 1.6.16 升级数据的“累计起始日”：旧账本只有单日记录时，会随日桶迁移同步把起始日改成本地日期，不再显示前一天。
- v1.6.19 设备页的有线设备现在显示路由器对应网口的协商速率（通过 bridge FDB / `brctl` 将设备 MAC 映射到网口，再读取 `/sys/class/net/<port>/speed`）；直连 2.5G 端口会显示 `2.5G（端口）`，经过交换机时显示交换机上行端口速率。
- v1.6.20 有线设备的协商速率改为与 Wi-Fi 行一致的 `Mbps` 格式，并追加真实端口名，例如 `2500 Mbps · eth0`；经过交换机时该端口是路由器连接交换机的上行端口。
- v1.6.21 Wi-Fi 设备的协商速率也追加真实无线接口名，例如 `1560 Mbps · wl0`，与有线设备行保持一致。
- v1.6.22 修正设备页“协商速率”列的对齐：表头与数值单元格统一居中，Wi-Fi 与有线设备行均生效。
- v1.6.23 统一数字列表头与数值单元格的对齐：连接数、下载、上传等表头改为右对齐，设备页及其它表格不再出现表头与数据错位。
- v1.6.24 修复设备页出现官方管理页不存在的“幽灵有线设备”：读取 `ip neigh` 状态，隐藏仅有陈旧 ARP 的记录，并忽略非本机 LAN 网段的 ARP-only 地址。
- v1.6.31 设备页新增 **型号** 列：局域网查询小米设备的 mDNS `_miio._udp.local` 服务并提取 miIO 型号，结合内置型号名称和 DHCP 主机名作兜底；页面明确区分“mDNS 上报”与“主机名推测”，普通主机名不会被当作型号。
- v1.6.32 流量卡片的下行 KB/s 后增加默认隐藏的接口说明，悬停或键盘聚焦时以浮层显示；接口列表底部新增与进程表一致的横向拖动滚动条。
- v1.6.33 移除流量接口列表底部的横向拖动滚动条，保留下行 KB/s 后的隐藏接口说明。
- v1.6.34 修复 PPPoE/NAT 环境下设备页下载流量始终为 0：conntrack 回包元组不再要求目标地址仍是内网 IP，而是按连接方向成对归属上传和下载字节；单设备流量账本同步修正。
- v1.6.35 移除设备页“型号”列；识别到的型号直接替换主机名显示，未识别时继续显示 DHCP 主机名。
- v1.6.36 设备页主机名支持手动修改并持久化到 `/data/router-monitor/device-names.json`；手动名称优先于型号和 DHCP 主机名，留空保存可恢复自动名称。
- v1.6.37 修复过期 ARP 与 DHCP 租约同时存在时设备被误判为有线在线的问题：过期 ARP 不再作为在线证据，设备会归入“离线设备”，与官方管理页的在线状态更一致。

## 文件说明

```text
router-monitor-go/
├── router-monitor              Linux ARM64 静态二进制
├── src/                        Go 后端源码与单元测试
├── VERSION                     当前版本号
├── SHA256SUMS                  更新文件校验值
├── web/index.html              单文件前端（无外部 CDN）
├── config.example.json         完整配置模板
├── router-monitor-start.sh     /data 持久化启动器
├── update.sh                   GitHub 手动更新、备份和回滚器
├── update.conf                 GitHub 更新源（jsDelivr 只读镜像）
├── update.conf.example         更新源配置示例
├── install.sh                  安装脚本（不需要 Python）
├── enable-ui.sh                挂到现有 nginx 的 /router-monitor/
├── disable-ui.sh               取消 nginx 挂载，恢复独立端口
├── uninstall.sh                停止、移除自启
├── install-router-monitor.cmd  Windows 一键部署入口
├── install-router-monitor.ps1  Windows 部署脚本
├── preview.png
├── LICENSE
└── README.md
```

## 源码与本地构建

完整 Go 源码位于 [`src/`](src/README.md)，前端源码为 `web/index.html`，没有第三方 Go 依赖。

```sh
cd src
go test ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -buildvcs=false -trimpath -ldflags="-s -w" -o ../router-monitor .
```

安装后主要路径：

```text
/data/router-monitor/              二进制、网页、配置、日志、历史、备份
/data/router-monitor/wol.json      WOL 设备、广播地址、巴法主题和设置
/data/router-monitor-start.sh      持久化启动器
/etc/config/firewall               include: firewall.router_monitor
```

## 安装

### 方法一：Windows 双击

1. 完整解压发布文件夹，保持所有文件在同一目录。
2. 双击 `install-router-monitor.cmd`。
3. 按提示输入路由器 root 密码（上传、安装各一次）。
4. 安装完成后浏览器会打开 `http://192.168.31.1:8091/`。

脚本只使用 Windows 自带的 `ssh` / `scp`，不会调用 Python。

### 方法二：手动上传

在电脑 PowerShell 中：

```powershell
scp -O -o HostKeyAlgorithms=+ssh-rsa -r .\router-monitor-go root@192.168.31.1:/tmp/
ssh -o HostKeyAlgorithms=+ssh-rsa root@192.168.31.1
```

在路由器上：

```sh
RM_PORT=8091 sh /tmp/router-monitor-go/install.sh
```

安装脚本会检查本机是 `aarch64`，执行二进制和网页自检，然后安装、启动并做健康检查。已有 `/data/router-monitor/config.json` 会原样保留；从旧 Python 版升级时，旧的 `router-monitor.py` 和启动项会被清理。

## 打开面板

```text
http://192.168.31.1:8091/
```

若修改了端口，以 `/data/router-monitor/config.json` 中的 `port` 为准。页面口令也在这个文件中设置。

## WOL 网络唤醒

打开 **网络唤醒** 页签：

1. 在右侧填写设备名称和 MAC；可从“当前在线设备”下拉框预填，广播地址通常留空。
2. 需要小爱同学控制时，在巴法云控制台创建 **TCP 主题（type=3）**，把主题填到设备上，再填写 32 位巴法云私钥并启用。
3. 点击“保存设备”，列表中会出现“唤醒 / 编辑 / 删除”按钮。
4. “全部唤醒”只会唤醒已启用的设备；停用的设备不参与巴法订阅。

路由器会同时向设备广播地址、所选接口的 IPv4 广播地址和 `255.255.255.255` 发送，端口默认 `9`，并额外尝试一次 `9` 端口。WOL 只能开机，不能关机。

## 从 GitHub 手动更新

更新源是一个**公开可读**的 GitHub 仓库目录。默认通过 jsDelivr 的 GitHub 只读镜像分发；更新器会同时读取 fastly、gcore、cdn 三个节点的 `VERSION`、全部版本候选和 GitHub 标签，选择最高版本后改用不可变的 `@<版本号>` 地址下载。若 CDN 缓存仍落后于本机版本，它会继续探测后续补丁标签；单个节点连接被重置时会自动切换节点或 GitHub raw。

路由器只读取 `VERSION`、`SHA256SUMS`、二进制、网页和脚本，不需要在路由器里保存 GitHub 密码或 Token，也不需要 Python。更新只需要 `curl`（或可用的 `wget`）和一个 SHA-256 工具。

### 升级到 v1.6.24

如果当前的 `/data` 空间充足，打开“运维更新”页，依次点击“检查更新”和“立即更新”即可。

如果当前是 v1.5.3 或更早版本，并且日志提示“无法创建持久化备份”，用下面的命令执行一次新版更新器。它会自动清理不需要的旧备份，空间仍不足时使用 `/tmp` 临时备份：

```sh
curl -fsSL -o /tmp/router-monitor-update.sh \
  https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@1.6.24/update.sh
ROUTER_MONITOR_DIR=/data/router-monitor \
ROUTER_MONITOR_START=/data/router-monitor-start.sh \
  sh /tmp/router-monitor-update.sh \
  --base https://gcore.jsdelivr.net/gh/Polarisazz/router-monitor@1.6.24
```

这条命令会把本机升级到 v1.6.24，同时安装新的启动器、更新器和网页。升级后打开“运维更新”页即可使用网页按钮：

1. 点击“检查更新”确认远端版本。
2. 点击“立即更新”下载、校验并自动重启服务。
3. 更新成功后页面会自动刷新；失败时会自动回滚并显示原因。

如果固定标签刚发布、jsDelivr 暂时返回 404，等待几分钟后重试，或临时把 `@1.6.24` 改成 `@latest`。

### 检查更新

```sh
sh /data/router-monitor-start.sh update --check
```

### 执行更新

```sh
sh /data/router-monitor-start.sh update
```

也可以直接调用更新器：

```sh
sh /data/router-monitor/update.sh
```

常用参数：

```sh
# 只检查，不安装
sh /data/router-monitor/update.sh --check

# 版本号相同也强制重装（用于修复文件损坏）
sh /data/router-monitor/update.sh --force

# 列出持久化备份
sh /data/router-monitor/update.sh --list-backups

# 回滚到最近一次更新前备份
sh /data/router-monitor/update.sh --rollback

# 回滚到指定备份（备份目录名先用 --list-backups 查看）
sh /data/router-monitor/update.sh --rollback --backup 备份目录名
```

### 更新流程

1. 从更新源下载 `VERSION`，与本机版本比较。
2. 下载 `SHA256SUMS`，把二进制、网页和脚本下载到 `/tmp`。
3. 逐文件校验 SHA-256；任何一项失败都不会改动正在运行的版本。
4. 用新二进制执行 `--version` 和 `--check`，校验下载的脚本语法。
5. 把当前二进制、`web/index.html`、`update.sh`、启动器、`VERSION` 备份到 `$DEST/backups/`；空间不足时先删除旧备份。
6. 停止服务，替换文件并启动。
7. 请求本机 `/api/health`；启动或健康检查失败时自动恢复备份。

备份目录默认只保留最近一份；若 `/data` 仍放不下备份，会改用 `/tmp` 临时备份完成更新和自动回滚，并在成功后提示没有保留持久化备份。每次成功更新、自动回滚和手动回滚都会写入 `update-history.jsonl`，最多保留 200 行。更新不会覆盖 `config.json`、口令、日志、历史数据或 `update.conf`。

## 页面功能

### 概览

- CPU 总占用、每核心占用、1/5/15 分钟负载、当前/最高频率、温度传感器。
- 内存已用、缓存/缓冲、可用、SWAP；未配置 SWAP 时显示“未配置（仅用物理内存）”。
- 主机名、型号、内核、架构、运行时长、监控自身运行时长。
- 存储分区；`/tmp` 固定在 `/mnt` 上方，`/mnt` 置底。
- WAN 总吞吐趋势、各网卡实时速率、进程按 CPU/内存排序。

### 网络

- WAN 质量条：延迟、抖动、丢包、DNS；显示探测目标和最近探测时间。
- WAN 状态、断开原因、协商速率、IPv4、conntrack。
- 全部网卡明细：状态、速率、双工、MTU、MAC、桥接、累计收发、包数、错误和丢包。
- Wi-Fi 接口和客户端；数据不可用时明确标注原因，不影响有线监控。

### 设备

- **直连局域网设备**：ARP 或 DHCP 能确认的本机二层网络设备。
- **跨网段 / VPN 记录**：只出现在 conntrack 中的私网地址，可能是旁路由、VPN、容器、虚拟机或其它私网；通常没有 MAC 和主机名。
- 每行显示 `ARP`、`DHCP`、`conntrack` 数据来源标签。
- 显示设备型号：优先使用小米设备通过 mDNS `_miio._udp.local` 上报的 miIO 型号，没有上报时只对明确可识别的 DHCP 主机名作推测并标注来源。
- 显示连接数、端口数、近似下载/上传/总流量、最近活跃时间。
- 连接数异常或远端端口过多时标记“疑似扫描”，并给出提示。
- 流量会分别累计 conntrack 原始方向和回包方向；仍未开启内核每设备统计时，数值可能低于真实累计值。

### 历史与告警

- 1 小时、6 小时、24 小时趋势图；历史点按分钟采样，每 5 分钟落盘一次。
- 支持导出 CSV。
- 温度、conntrack、可写磁盘和 WAN 状态变化会生成告警事件；恢复时生成恢复事件。
- 告警最多保留 40 条，页面只显示最近事件；同一状态不会每秒重复发送通知。

### 运维

- 网页内“检查更新 / 立即更新”；检查到新版本后一键完成下载、校验、重启和自动刷新。
- 显示当前版本、远端版本、更新状态、更新历史和更新器日志尾部。
- 选择持久化备份并回滚。
- 查看日志尾部（口令、通知密钥和 Webhook 会脱敏）。
- 下载诊断包（配置安全字段、系统、磁盘、网络、WAN 质量、Wi-Fi、设备、告警、更新历史和日志尾部）。
- 导入/导出 `config.json`。导入后只提示需要重启，不会自动结束当前服务。

## 配置

配置文件：`/data/router-monitor/config.json`。权限应为 `600`。完整模板见 `config.example.json`。

```json
{
  "bind": "0.0.0.0",
  "port": 8091,
  "token": "",
  "interval": 1.0,
  "probe_target": "223.5.5.5:443",
  "probe_dns_name": "www.baidu.com",
  "probe_interval_seconds": 20,
  "timezone": "Asia/Shanghai",
  "alert_temp_c": 85,
  "alert_disk_percent": 90,
  "alert_conntrack_percent": 90,
  "telegram_token": "",
  "telegram_chat_id": "",
  "ntfy_url": "",
  "webhook_url": ""
}
```

| 字段 | 说明 |
|---|---|
| `bind` | 监听地址；`0.0.0.0` 允许局域网访问 |
| `port` | HTTP 端口，默认 8091 |
| `token` | 访问口令；设置后页面和 API 都需要它 |
| `interval` | 采样间隔，单位秒，范围 0.2–3600 |
| `probe_target` | WAN 质量 TCP 探测目标，默认 `223.5.5.5:443` |
| `probe_dns_name` | DNS 解析测试域名，留空则跳过 DNS 测试 |
| `probe_interval_seconds` | 探测间隔，范围 5–300 秒，默认 20 |
| `timezone` | 流量按天统计使用的时区，默认 `Asia/Shanghai`（UTC+8）；也可写 `UTC`、`Asia/Singapore` 或 `UTC+8` |
| `alert_temp_c` | 最高温度告警阈值，`0` 表示关闭 |
| `alert_disk_percent` | 可写磁盘使用率告警阈值，`0` 表示关闭 |
| `alert_conntrack_percent` | conntrack 使用率告警阈值，`0` 表示关闭 |
| `telegram_token` | Telegram Bot Token；与 Chat ID 同时填写才启用 |
| `telegram_chat_id` | Telegram 接收会话 ID |
| `ntfy_url` | ntfy 主题 URL，例如 `https://ntfy.sh/your-topic` |
| `webhook_url` | 接收 JSON 的 Webhook 地址 |

告警通知只在状态变化时发送。Webhook 请求体示例：

```json
{
  "title": "温度过高",
  "message": "最高温度 91.2°C，阈值 85.0°C",
  "level": "critical",
  "ts": 1796220000,
  "active": true
}
```

修改配置后重启：

```sh
sh /data/router-monitor-start.sh restart
```

从 v1.4.7 升级时，旧的 `config.json` 不会被覆盖；缺少的新字段会使用程序默认值。想显式保留全部新选项时，可对照 `config.example.json` 手动补充。

## 挂到路由器 80 端口

如果希望复用现有 nginx、不额外开放 8091：

```sh
sh /data/router-monitor/enable-ui.sh
```

之后访问：

```text
http://192.168.31.1/router-monitor/
```

脚本会把面板改为只监听 `127.0.0.1`，再写 nginx 反向代理。修改前会备份配置，`nginx -t` 或自检失败会自动回滚。

小米官方固件的 `/etc` 是内存盘，重启后 nginx 会恢复出厂配置。此时启动器会自动忽略失效的 bind override，让面板继续在独立端口（默认 8091）启动；需要 80 端口挂载时再执行一次：

```sh
sh /data/router-monitor/enable-ui.sh
```

恢复独立端口：

```sh
sh /data/router-monitor/disable-ui.sh
```

## 常用命令

```sh
# 状态
sh /data/router-monitor-start.sh status

# 启动 / 重启 / 停止
sh /data/router-monitor-start.sh start
sh /data/router-monitor-start.sh restart
sh /data/router-monitor-start.sh stop

# 检查 / 执行 GitHub 更新
sh /data/router-monitor-start.sh update --check
sh /data/router-monitor-start.sh update

# 备份与回滚
sh /data/router-monitor/update.sh --list-backups
sh /data/router-monitor/update.sh --rollback

# 配置与程序自检
/data/router-monitor/router-monitor --config /data/router-monitor/config.json --check

# 健康检查
curl -fsS http://127.0.0.1:8091/api/health

# 日志
tail -f /data/router-monitor/monitor.log
```

## 数据是否真实

- 正常启动时，CPU、内存、磁盘、网卡、进程、温度和 WAN 质量都来自本机 `/proc`、`/sys`、`iw`、DHCP/ARP、conntrack 和实际网络探测。
- 只有显式使用 `--demo` 时才会生成演示数据；正式启动器不会加这个参数。
- 温度取决于内核是否暴露 `thermal_zone` 或 `hwmon` 传感器；没有传感器时页面显示 `—`，程序不会编造温度。
- Wi-Fi 噪声来自 `iw survey`；驱动没有提供噪声时显示 `—`，不会用信号值反推伪造 SNR。

## 常见问题

**Q：为什么不会再提示“未检测到 python3”？**

程序本身已是静态 Go 二进制，启动脚本也不调用 Python。安装过程不会寻找 Python，也不会尝试 opkg。

**Q：SWAP 显示“未配置（仅用物理内存）”是什么意思？**

固件没有启用 swap 分区或 swap 文件。程序仍正常监控物理内存，只是没有交换空间可显示；这不是故障。

**Q：`/` 显示 100%？**

`/` 通常是只读 squashfs 固件分区，按设计就是满的；可写空间看 `/overlay`、`/data` 或 `/userdisk`。这类只读分区和 `/tmp` 不会触发磁盘告警。

**Q：进程 CPU 第一次是 0？**

CPU 百分比需要两次采样求差，启动后约 1 秒出现，属正常现象。

**Q：更新时下载失败？**

先确认路由器能解析并连接 `fastly.jsdelivr.net`、`gcore.jsdelivr.net`、`cdn.jsdelivr.net` 或 `raw.githubusercontent.com`。如果使用 ShellCrash/代理分流，请确认这些域名走代理或可直连；更新器会按节点自动重试，不会因为单个节点 `Connection reset by peer` 就停住。

**Q：怎么彻底删除？**

```sh
sh /data/router-monitor/uninstall.sh --purge
```

若之前挂载过 nginx，卸载脚本会尝试自动恢复；也可以先运行 `disable-ui.sh`。

## 验证范围

- 已通过 Go 单元测试和 HTTP 接口测试：配置校验、口令、401/HEAD/405、安全响应头、告警恢复、历史聚合、WAN/网卡解析、空日志和备份名校验。
- 已用本地 HTTP 镜像模拟 GitHub 更新，覆盖：正常升级、手动回滚、指定备份回滚、坏 SHA-256 中止且不落地、健康检查失败自动回滚、备份轮换只保留一份。
- 已交叉编译并校验产物为静态 ELF64 AArch64。
- 当前环境没有路由器 SSH 凭据，因此尚未在你的 RC06 实机上执行安装和 `/proc` 数据验证；实机温度传感器名称和 Wi-Fi 驱动可用性以路由器输出为准。

## 安全

- 只读 `/proc`、`/sys`，不执行来自网络的命令。
- 更新器只从配置的 HTTP(S) 地址下载，并强制校验 SHA-256；更新源本身仍应是你控制的 GitHub 仓库。
- 绑定 `0.0.0.0` 时只应放在可信局域网；公网访问请通过 VPN，不要直接端口映射。
- 建议在 `config.json` 设置 `token`，并保持配置文件权限 `600`。
- 程序以 root 运行时可读取更完整的进程信息。

## License

MIT
