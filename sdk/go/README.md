# NexusMeta Go 快照客户端

独立 Go module，要求 Go 1.25+，仅依赖标准库。读取 NexusMeta v1 HTTP 服务或相同目录结构的静态站点，无生成器 `internal` 包依赖。

```sh
go get github.com/NexusMC-CN/nexusmeta/sdk/go
```

```go
package main

import (
    "context"
    "fmt"
    "time"

    nexusmeta "github.com/NexusMC-CN/nexusmeta/sdk/go"
)

func main() {
    ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
    defer cancel()
    client, err := nexusmeta.New("https://metadata.example.org", nil)
    if err != nil { panic(err) }
    snapshot, err := client.Current(ctx)
    if err != nil { panic(err) }
    catalog, err := snapshot.Catalog(ctx, "quilt")
    if err != nil { panic(err) }
    fmt.Println(snapshot.ID(), catalog.CheckPair("1.20.1", "0.26.4"))
}
```

`New` 的地址是调用者信任的 HTTP(S) 源站，不带子路径、凭据、查询或 fragment。可以注入 `*http.Client`；客户端复制配置并禁用重定向，不修改原客户端。默认客户端超时 30 秒；注入客户端的超时由调用者配置，每次读取均接受 context，可用 deadline 或取消终止。

`Current` 校验入口版本、固定 manifest 地址和原字节 SHA-256，并固定快照 ID。入口切换后旧句柄仍读取旧快照。`Files()` 返回文件表深副本；`Read(ctx, path)` 只读取清单列出的固定快照路径，逐项检查实际长度和 SHA-256。`Current` 成功仅代表入口与 manifest 已验证，尚未读取的文件不算完成字节校验。SHA-256 用于完整性校验，源站可信度由调用者决定；本包不隐式轮询或刷新，来源 stale 与摘要有效性是两个概念。

`Manifest().CatalogRefresh` 提供本次目录刷新模式、起止时间及选定／失败来源；旧快照没有该字段时为 `nil`。与 `Manifest().Providers` 的逐来源抓取时间和状态结合读取，不能把快照发布时间当成所有来源的抓取时间。

入口上限 64 KiB，manifest 上限 4 MiB，文件表最多 1024 项、合计最多 64 MiB。仅允许规范相对路径 `catalogs/`、`sources/`、`resources/`、`installations/`，拒绝重复路径。source 单项最多 16 MiB；报告和安装计划单项最多 4 MiB，文件名须等于摘要。读取超限立即停止，响应必须为 HTTP 200，重定向不跟随。

`Catalog(ctx, provider)` 支持 Java 的 minecraft、fabric、quilt、forge、neoforge，以及基岩的 bedrock-server、endstone、levilamina；检查 `gameId`、provider、版本身份、下载渠道／平台、重复 ID 和 pair 引用。Java 的 Mojang `latest` 和 `complianceLevel` 保留原始字段；基岩的 `coverage` 区分当前服务端链接、已观察历史与项目发布列表。`CheckPair` 保持 Java 语义：命中显式 pair 为 `Supported`，`known` 且缺席为 `Unsupported`，`partial`／`unknown` 且缺席为 `Unknown`。基岩必须调用 `CheckPairForTarget(gameVersion, loaderVersion, "server"|"client")`；无 target 的 `CheckPair` 对基岩始终返回 `Unknown`，不能混淆客户端与服务端配对。两份独立版本列表不会生成笛卡尔积关系。

从 `Files()` 中选择 `resources/<id>.json` 或 `installations/<id>.json` 后，分别调用 `ResourceReport(ctx, id)` 和 `InstallationPlan(ctx, id)`。ID 为小写 SHA-256。两者校验准确的 `schema_version: 1` 与 `document_type`，保持公开 snake_case 字段；报告 `partial`、`invalid`、`unrecognized` 正常返回。`Raw` 保留完整原始 JSON，包括未来字段；上游声明、条件参数和 processors 使用 `json.RawMessage`。本包不下载游戏文件、不解压到磁盘、不执行任何脚本、JAR、处理器或游戏。

错误可通过 `errors.Is` 判断 `ErrInvalid`、`ErrLimit`、`ErrIntegrity`、`ErrNotListed`；网络和 context 错误保留。JSON 拒绝重复键、受控字段的大小写别名、无效 UTF-8 和尾随文档；该检查递归覆盖嵌套对象、列表和类型化 map 值，真正未知的扩展字段与原始 JSON 证据保持兼容。HTTP 错误返回状态码，不读取错误正文。

```sh
go test ./...
go vet ./...
go mod verify
```

发布时 module tag 使用子目录前缀，例如 `sdk/go/v0.1.0`。本目录完成构建和测试不表示 tag 已发布或源站已部署；首次 tag 发布前可用 `go mod edit -replace` 指向本目录作本地消费验证。
