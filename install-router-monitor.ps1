# ============================================================
#  router-monitor 免 Python 静态版一键部署（Windows PowerShell 5.1+）
#  用法：双击 install-router-monitor.cmd
#        powershell -NoProfile -ExecutionPolicy Bypass -File install-router-monitor.ps1 [路由器IP]
#  说明：使用系统自带 ssh/scp，上传后自动安装并打开浏览器；不需要 Python。
#  注意：本文件必须保存为 UTF-8 with BOM，PowerShell 5.1 才能正确显示中文。
# ============================================================
param(
    [string]$RouterIp = "192.168.31.1",
    [int]$Port = 8091
)

$ErrorActionPreference = "Stop"

try {
    if ($Port -lt 1 -or $Port -gt 65535) {
        Write-Host "[错误] 端口必须是 1..65535（当前：$Port）。" -ForegroundColor Red
        exit 1
    }

    $here = Split-Path -Parent $MyInvocation.MyCommand.Path
    $folder = $null
    foreach ($candidate in @(
        (Join-Path $here "router-monitor"),
        $here,
        (Join-Path $here "router-monitor-go")
    )) {
        if ((Test-Path (Join-Path $candidate "install.sh")) -and
            (Test-Path (Join-Path $candidate "router-monitor"))) {
            $folder = $candidate
            break
        }
    }
    if (-not $folder) {
        Write-Host "[错误] 找不到安装包文件（install.sh 与 router-monitor 二进制）。" -ForegroundColor Red
        Write-Host "       请完整保留安装文件夹，再双击其中的 install-router-monitor.cmd。" -ForegroundColor Red
        exit 1
    }

    $baseName = Split-Path -Leaf $folder
    if ($baseName -notmatch '^[A-Za-z0-9._-]+$') {
        Write-Host "[错误] 安装目录名包含不支持的字符：$baseName" -ForegroundColor Red
        exit 1
    }
    $remoteName = $baseName + "-" + [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    $remoteDir = "/tmp/$remoteName"

    Write-Host "============================================================" -ForegroundColor Cyan
    Write-Host "  router-monitor v1.5.12 免 Python 部署"
    Write-Host "  本机目录  : $folder"
    Write-Host "  目标路由器: $RouterIp"
    Write-Host "  访问端口  : $Port"
    Write-Host "  运行方式  : Linux ARM64 静态二进制，不需要 Python/opkg"
    Write-Host "============================================================" -ForegroundColor Cyan
    Write-Host ""

    foreach ($cmd in @("ssh", "scp")) {
        if (-not (Get-Command $cmd -ErrorAction SilentlyContinue)) {
            Write-Host "[错误] 未找到 $cmd 命令。" -ForegroundColor Red
            Write-Host "       设置 - 应用 - 可选功能 - 添加功能 - OpenSSH 客户端，安装后重试。" -ForegroundColor Red
            exit 1
        }
    }

    if (-not (Test-Connection -ComputerName $RouterIp -Count 1 -Quiet -ErrorAction SilentlyContinue)) {
        Write-Host "[提示] ping 不通 $RouterIp（可能禁 ping），继续尝试 SSH。" -ForegroundColor Yellow
    }

    $sshOpt = @(
        "-o", "HostKeyAlgorithms=+ssh-rsa",
        "-o", "StrictHostKeyChecking=no",
        "-o", "UserKnownHostsFile=NUL",
        "-o", "ConnectTimeout=8"
    )

    Write-Host "[1/2] 上传到路由器 $remoteDir（需要输入 root 密码）..." -ForegroundColor Green
    if ($env:DRYRUN) {
        Write-Host "  [dry-run] scp $($sshOpt -join ' ') -O -r `"$folder`" root@${RouterIp}:$remoteDir" -ForegroundColor DarkGray
    } else {
        & scp @sshOpt -O -r $folder "root@${RouterIp}:$remoteDir"
        if ($LASTEXITCODE -ne 0) {
            Write-Host "  传统 scp(-O) 失败，改用默认模式重试..." -ForegroundColor Yellow
            & scp @sshOpt -r $folder "root@${RouterIp}:$remoteDir"
        }
        if ($LASTEXITCODE -ne 0) {
            Write-Host "[失败] 上传失败。请检查密码、SSH 服务、IP 和防火墙。" -ForegroundColor Red
            exit 1
        }
    }
    Write-Host "      上传完成。" -ForegroundColor Green
    Write-Host ""

    Write-Host "[2/2] 在路由器上安装并启动（会再次要求输入密码）..." -ForegroundColor Green
    if ($env:DRYRUN) {
        Write-Host "  [dry-run] ssh $($sshOpt -join ' ') root@${RouterIp} `"RM_PORT=$Port sh $remoteDir/install.sh`"" -ForegroundColor DarkGray
    } else {
        & ssh @sshOpt "root@${RouterIp}" "RM_PORT=$Port sh $remoteDir/install.sh"
        if ($LASTEXITCODE -ne 0) {
            Write-Host "[失败] 安装返回错误。" -ForegroundColor Red
            Write-Host "       状态：ssh 进去执行 sh /data/router-monitor-start.sh status" -ForegroundColor Red
            Write-Host "       日志：/data/router-monitor/monitor.log" -ForegroundColor Red
            exit 1
        }
    }

    Write-Host ""
    Write-Host "[完成] http://${RouterIp}:$Port/" -ForegroundColor Green
    if (-not $env:DRYRUN) { Start-Process "http://${RouterIp}:$Port/" }
    Write-Host ""
    Write-Host "状态：ssh root@$RouterIp  sh /data/router-monitor-start.sh status"
    Write-Host "日志：/data/router-monitor/monitor.log"
    Write-Host "检查更新：ssh 后执行 sh /data/router-monitor-start.sh update --check"
    Write-Host "回滚：ssh 后执行 sh /data/router-monitor-start.sh update --rollback"
    Write-Host "挂到 80 端口：ssh 后执行 sh /data/router-monitor/enable-ui.sh"
    Write-Host "卸载：sh /data/router-monitor/uninstall.sh"
    exit 0
}
catch {
    Write-Host "[异常] $_" -ForegroundColor Red
    exit 1
}
