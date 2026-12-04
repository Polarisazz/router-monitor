# router-monitor Go 源码

这里是 `router-monitor` 的 Go 后端源码和单元测试。前端源码位于仓库根目录的 `web/index.html`，程序没有第三方 Go 依赖。

## 环境要求

- Go 1.21 或更高版本
- 目标设备通常为 Linux ARM64；可以在 Windows、macOS 或 Linux 上交叉编译

## 测试

在 `src/` 目录执行：

```sh
go test ./...
go vet ./...
```

## 构建

Linux / macOS：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -buildvcs=false -trimpath -ldflags="-s -w" -o ../router-monitor .
```

Windows PowerShell：

```powershell
$env:CGO_ENABLED = "0"
$env:GOOS = "linux"
$env:GOARCH = "arm64"
go build -buildvcs=false -trimpath -ldflags="-s -w" -o ../router-monitor .
```

生成的 `router-monitor` 是静态 Linux ARM64 二进制，会覆盖仓库根目录的发布文件。发布前应同时运行测试，并重新生成根目录的 `SHA256SUMS`。

## 运行

仓库中的发布脚本会传入网页目录和配置文件。手动运行示例：

```sh
./router-monitor -web ../web -config ../config.json -port 8091
```
