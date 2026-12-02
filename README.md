# router-monitor v1.4.7（免 Python 静态版）

路由器状态监控面板，直接读取 Linux `/proc` 与 `/sys`，提供 CPU、内存、存储、网卡链路与吞吐、进程、温度、连接追踪和 3 分钟趋势图。

这一版改为 **Go 静态二进制**，不再依赖 Python、`python3`、opkg、pip、LuCI、CDN 或前端构建工具。适合小米路由器 RC06（IPQ9574 / aarch64 / OpenWrt 18.06）这类系统。

GitHub 更新仓库：<https://github.com/Polarisazz/router-monitor>

![界面预览](preview.png)

## 本次关键变化

- v1.4.7 修复 ARM 路由器 CPU 型号识别：优先读取 device-tree compatible/model，识别 Qualcomm IPQ9574 等 SoC；无法识别时回退到架构与核心数，不再显示 `unknown`。SWAP 未配置时显示“未配置（仅用物理内存）”并隐藏空进度条；存储列表把 `/tmp` 固定放在 `/mnt` 之前，并将 `/mnt` 置底。
- v1.4.6 流量明细默认展开，移除“明细/收起”按钮；更新器在下载阶段也会在 fastly、gcore、cdn 和 GitHub raw 之间自动切换，单个节点大文件连接被重置时仍可继续。
- v1.4.5 更新器会同时探测 jsDelivr 的 fastly、gcore、cdn 节点，取最高版本后再切换到 `@<版本号>` 的不可变地址下载，避免单个节点缓存旧版。
- v1.4.4 更新源改用 jsDelivr 的 `@latest` 别名，不再读取可能长期缓存的 `@main` 分支。
- v1.4.1 默认更新源改为 `cdn.jsdelivr.net`，并自动迁移旧的 gcore 默认地址。
- 大屏布局为两行三列：第一行 CPU / 内存 / 系统信息，第二行 存储 / 流量 / 进程；首行三个模块等宽等高。
- 网络卡片新增链路状态、协商速率、双工、MTU、MAC、桥接关系、错误/丢包增量和 conntrack 连接数；吞吐图改为上下行双线。
- 新增 GitHub 手动更新：`sh /data/router-monitor-start.sh update`，后续更新不需要反复上传安装包。
- 更新前校验 `VERSION` 与 SHA-256，升级失败或健康检查不通过时自动回滚到旧版本。
- 更新文件先下载到 `/tmp`，避免占用 `/data` 仅剩的几 MB 空间；`config.json`、口令和日志全部保留。
- 移除 Python 运行时依赖，解决安装时反复出现的“未检测到 python3”。
- 提供 Linux ARM64 静态 ELF，无需动态库；目标机型可直接运行。
- 修复进程首次采样、PID 复用和网卡计数重置时可能出现的异常大数值。
- IPv4 地址采集改为 30 秒缓存，避免每秒 fork 一次外部 `ip` 命令。
- 保留 v1.1.0 的 WAN 去重口径、网卡累计流量/包数/错误/丢包明细、高 DPI 图表修复和口令保护。
- 配置解析改为严格标准 JSON；配置损坏时拒绝启动，不静默退回“无口令”模式。
- 前端轮询把口令放在请求头，避免口令反复出现在 nginx access log 的 URL 中。
- 保留持久化启动器、崩溃自动重启、防火墙 include 开机自启和 nginx 80 端口挂载。

## 文件说明

```text
router-monitor-go/
├── router-monitor              Linux ARM64 静态二进制
├── VERSION                     当前版本号
├── SHA256SUMS                  更新文件校验值
├── web/index.html              前端页面
├── config.example.json         配置模板
├── router-monitor-start.sh     /data 持久化启动器
├── update.sh                   GitHub 手动更新器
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

安装后：

```text
/data/router-monitor/              二进制、网页、配置、日志
/data/router-monitor-start.sh      持久化启动器
/etc/config/firewall               include: firewall.router_monitor
```

## 安装

### 方法一：Windows 双击

1. 打开本文件夹（保持全部文件在一起）。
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

安装脚本会先校验本机是 `aarch64`，执行二进制自检，然后安装并启动。旧 Python 版的启动项会被新版本覆盖，不需要先卸载。

## 打开面板

```text
http://192.168.31.1:8091/
```

若修改了端口，以 `/data/router-monitor/config.json` 中的 `port` 为准。

## 从 GitHub 手动更新

更新源是一个**公开可读**的 GitHub 仓库目录。默认通过 jsDelivr 的 GitHub 只读镜像分发，国内网络通常比 `raw.githubusercontent.com` 更稳定。路由器只读取 `VERSION`、`SHA256SUMS`、二进制、网页和脚本，不需要在路由器里保存 GitHub 密码或 Token。

如果你现在还是 v1.2.0、`/data/router-monitor` 里还没有 `update.sh`，不用先上传安装包，在路由器 SSH 里执行一次：

```sh
wget -qO /tmp/router-monitor-update.sh \
  https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@1.4.7/update.sh
sh /tmp/router-monitor-update.sh \
  --base https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@1.4.7
```

如果固件没有 `wget`，把第一行换成：

```sh
curl -fsSL -o /tmp/router-monitor-update.sh \
  https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@1.4.7/update.sh
sh /tmp/router-monitor-update.sh \
  --base https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@1.4.7
```

这条命令会直接把 v1.2.0 升到最新版（当前 v1.4.7），安装新的启动器和更新器，之后就可以只用 `sh /data/router-monitor-start.sh update`。

检查是否有新版本：

```sh
sh /data/router-monitor-start.sh update --check
```

执行更新：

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

# 临时改用官方 GitHub raw
sh /data/router-monitor/update.sh --base https://raw.githubusercontent.com/Polarisazz/router-monitor/main
```

更新流程：

1. 从 GitHub 下载 `VERSION`，与本机二进制版本比较；
2. 把新二进制、网页和脚本下载到 `/tmp`；
3. 按 `SHA256SUMS` 校验每个文件；
4. 用新二进制执行 `--version` 和 `--check`；
5. 停止服务，备份旧文件，替换新文件并启动；
6. 请求本机 `/api/health`；失败则自动恢复旧二进制和旧网页。

更新成功后图形界面右下角/页脚版本号会变化，不需要清理浏览器缓存。

### 更新源配置

默认镜像地址由安装包写入 `/data/router-monitor/update.conf`：

```sh
UPDATE_BASE="https://fastly.jsdelivr.net/gh/Polarisazz/router-monitor@latest"
```

修改后立即生效，可用 `sh /data/router-monitor/update.sh --check` 验证。仓库目录需要保持以下结构：

```text
VERSION
SHA256SUMS
router-monitor
update.sh
router-monitor-start.sh
web/index.html
```

每次发布新版本时，应先把 `VERSION` 和程序内的版本号一起递增，再重新生成 `SHA256SUMS`。版本号相同不会自动更新；确需重装时使用 `--force`。

> 不建议把私有仓库的 PAT 写进路由器。需要私有分发时，优先使用局域网只读镜像，或单独部署带访问控制的 HTTPS 更新源。

> v1.4.5 起更新器会从 fastly、gcore、cdn 三个 jsDelivr 节点分别读取 `@latest` 的 `VERSION`，选中最高版本后改用不可变的 `@<版本号>` 地址下载。v1.4.6 起，某节点在下载大文件时连接中断也会自动切换到其他节点或 GitHub raw。

## 配置

`/data/router-monitor/config.json`：

```json
{
  "bind": "0.0.0.0",
  "port": 8091,
  "token": "",
  "interval": 1.0
}
```

| 字段 | 说明 |
|---|---|
| `bind` | 监听地址；`0.0.0.0` 允许局域网访问 |
| `port` | HTTP 端口，默认 8091 |
| `token` | 访问口令；设置后页面会要求输入，支持中文和 `, : = &` 等特殊字符 |
| `interval` | 采样间隔，单位秒 |

修改后重启：

```sh
sh /data/router-monitor-start.sh restart
```

> 建议设置 `token`。默认空口令意味着同一局域网内可以无验证访问。不要把端口映射到公网。

## 挂到路由器 80 端口

如果希望复用现有 nginx、不额外开放 8091：

```sh
sh /tmp/router-monitor-go/enable-ui.sh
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
sh /tmp/router-monitor-go/disable-ui.sh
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

# 配置与程序自检
/data/router-monitor/router-monitor --config /data/router-monitor/config.json --check

# 健康检查
wget -qO- http://127.0.0.1:8091/api/health

# 日志
tail -f /data/router-monitor/monitor.log
```

## 常见问题

**Q：为什么不会再提示“未检测到 python3”？**

程序本身已是静态 Go 二进制，启动脚本也不调用 Python。安装过程不会寻找 Python，也不会尝试 opkg。

**Q：提示架构不匹配？**

本包是 Linux ARM64（`aarch64` / `arm64`）版本。先执行 `uname -m`；若输出 `armv7l`、`mips` 等，需要另编对应架构。

**Q：页面打不开？**

```sh
sh /data/router-monitor-start.sh status
tail -n 80 /data/router-monitor/monitor.log
```

确认端口没有被其他程序占用，并确认电脑和路由器在同一网段。

**Q：`/` 显示 100%？**

`/` 通常是只读 squashfs 固件分区，按设计就是满的；可写空间看 `/overlay`、`/data` 或 `/userdisk`。

**Q：进程 CPU 第一次是 0？**

CPU 百分比需要两次采样求差，启动后约 1 秒出现，属正常现象。

**Q：怎么彻底删除？**

```sh
sh /tmp/router-monitor-go/uninstall.sh --purge
```

若之前挂载过 nginx，卸载脚本会尝试自动恢复；也可以先运行 `disable-ui.sh`。

## 验证范围

- 已通过 Go 单元测试和 HTTP 接口测试：配置解析、中文/特殊字符口令、401、HEAD、405、安全响应头、WAN 口径和网卡明细。
- 已用 Windows 演示模式实际加载页面并检查接口。
- 已交叉编译并校验产物为静态 ELF64 AArch64（`machine=0xB7`）。
- 已用本地 HTTP 镜像模拟 GitHub 更新，覆盖“已是最新版本”、成功升级、校验失败不落地和服务失败自动回滚。
- 当前环境没有路由器 SSH 密钥或密码，因此尚未在你的 RC06 实机上执行安装和 `/proc` 数据验证。

## 安全

- 只读 `/proc`、`/sys`，不执行来自网络的命令。
- 更新器只从配置的 HTTPS 地址下载，并强制校验 SHA-256；但更新源本身仍应是你控制的 GitHub 仓库。
- 绑定 `0.0.0.0` 时只应放在可信局域网；公网访问请通过 VPN，不要直接端口映射。
- 建议在 `config.json` 设置 `token`。
- 程序以 root 运行时可读取更完整的进程信息。

## License

MIT
