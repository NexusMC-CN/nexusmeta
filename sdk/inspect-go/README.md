# NexusMeta 本地资源解析 Go module

`github.com/NexusMC-CN/nexusmeta/sdk/inspect-go` 提供可直接导入的 Go API，复用 NexusMeta 生成器使用的受限本地资源解析核心。根包名为 `nexusmetainspect`；`input` 与 `resource` 子包用于需要分阶段读取输入或直接消费报告模型的调用方。

```sh
go get github.com/NexusMC-CN/nexusmeta/sdk/inspect-go
```

```go
package main

import (
    "context"
    "fmt"
    "os"

    nexusmetainspect "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go"
)

func main() {
    bytes, _ := os.ReadFile("example.jar")
    report, err := nexusmetainspect.InspectBytes(context.Background(), "example.jar", bytes)
    if err != nil {
        panic(err)
    }
    fmt.Println(report.Status, len(report.Components))
}
```

`Inspect` 接受本地文件或目录；`InspectBytes` 接受调用者已有的归档或裸描述文件字节，并复制输入后再读取。输入、归档、嵌套包、描述文件和报告均沿用既有边界：不解包到磁盘、不跟随符号链接、不执行 JAR、脚本、installer processor 或游戏、不访问网络或业务数据库。报告中的 `complete`、`partial`、`invalid`、`unrecognized` 是正常数据状态；`ErrInput` 与 `ErrLimit` 表示输入或解析上限错误，取消和超时沿用 `context` 错误。

解析 Java 数据包/资源包（含已声明 overlay）、OptiFine/Iris 格式光影包与 Java 世界，以及 Bedrock `.mcpack`、`.mcaddon`、`.mcworld`、`.mctemplate`。`resource_report` v1 的组件可带 `metadata`，保留原声明的描述信息和世界安全摘要；世界 `last_played_unix_ms` 单位为 Unix 毫秒。`shaders.properties` 的简单属性行可提取 Iris 特性和 OptiFine 最低版本声明；复杂语法给出诊断，不能把最低版本声明推为 MC 兼容范围。光影包的加载器和 MC 版本兼容不能由文件布局证明。Bedrock 世界模板以 manifest UUID/版本为身份，并将同目录 `level.dat` 摘要合入模板。输入 ZIP 上限 256 MiB，目录累计 512 MiB，世界 NBT 解压后最多 4 MiB；Go/Wasm 包另有 64 MiB 桥接上限。

Wasm 桥位于 `cmd/resource-wasm`，供 `@nexusmc-cn/nexusmeta-inspect` 的构建脚本编译。应用内仍保留 `internal/input` 与 `internal/resource` 的兼容别名；生成器源码需在同一仓库检出该 module，旧 CLI 与该公共 module 共用一份解析实现。

新增 Java Velocity、BungeeCord，以及 Bedrock Nukkit、PMMP 原生 PHAR、Endstone Python wheel、LeviLamina 当前 lip .mcmod 的声明解析；.mcaddon 继续只报告其内含包。plugin.yml 可跨 Bukkit、Nukkit、BungeeCord 重名，缺少明确线索时报告歧义。Folia 的 folia-supported 只保存作者声明；不能据此推定 Spigot、Purpur、Waterfall 或 Folia 的运行兼容。PMMP 仅提取根 plugin.yml，拒绝无法验证的 OpenSSL 签名；不执行 PHP 或 Python，Endstone C++ 二进制和旧 Levi manifest 不在本轮解析范围。

## 验证

```sh
go test ./...
go vet ./...
go -C consumer test ./...
GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -o resource.wasm ./cmd/resource-wasm
```

`consumer/` 是一个独立 module 的外部导入回归测试，不是发布 API 的运行时依赖。
