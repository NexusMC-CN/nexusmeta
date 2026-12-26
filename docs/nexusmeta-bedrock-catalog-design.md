# NexusMeta 基岩版本目录

## 范围与来源

基岩目录使用 `gameId: minecraft-bedrock`，不复用 Java 的 Mojang manifest 或 `latest.release/latest.snapshot`。本次提供三个显式选择的 provider：

| Provider | 一手来源 | 收录范围 |
| --- | --- | --- |
| `bedrock-server` | Minecraft 下载服务 `api/v1.0/download/links` | 当前 BDS 正式版和预览版的 Windows/Linux 链接；不声称包含客户端或完整历史 |
| `endstone` | Endstone GitHub Releases、官方支持版本表 | 已发布 Endstone 版本；仅以表格或明确发布说明建立 BDS 服务端配对 |
| `levilamina` | LeviLamina GitHub Releases、官方支持版本 Markdown | 已发布 LeviLamina 版本；按明确声明分别建立 BDS 服务端与客户端配对 |

Mojang `bedrock-samples/version.json` 是 Add-On 样例覆盖索引，不是游戏版本全集或下载目录，本次不混入 `bedrock-server`。官方发布日志也不是可机器校验的完整下载 manifest。Endstone/LeviLamina 的 GitHub tag 提供自身版本身份，不意味着支持同号或同日期的基岩版本。没有明确配对的版本保持 `compatibility.status: partial` 下的 unknown，不造出负面或正面结论。

## 目录语义

`bedrock-server` 的 `coverage: current_only` 表示本次官方接口当前显示的链接；每个版本的 `downloads` 保留 `channel`、`platform` 和原始 URL。各渠道、平台可在同一时刻指向不同版本。先前已验证快照中不再出现在当前接口的版本仍按既有回补规则保存，带 `historicalSourceSnapshotId`，目录改为 `coverage: observed_history`。旧下载 URL 是历史观察，不保证仍可下载；相同版本 ID 的当前条目始终优先，旧条目不能掩盖当前数据错误。多个快照逐次回补仍保留最早的来源快照 ID。

`endstone` 与 `levilamina` 的 `coverage: published_releases` 只表示抓取了来源公开的 release 列表；不宣称列出所有 Git tag 或完整的基岩兼容矩阵。`compatibility.pairs[].target` 是 `server` 或 `client`。Endstone 只建立 `server` 配对；LeviLamina 两种 target 独立记录，模糊的 `1.20.8x` 一类基岩声明不被展开成精确版本。旧的无 target 消费方法对基岩返回 unknown，消费者须显式选择 target。

兼容配对按完整版本 ID 精确查询。Endstone 的支持说明可能写 `1.26.60`，而 BDS 下载文件名可能写 `1.26.60.6`；这两种 ID 不自动等同，也不做前缀匹配。缺少明确的四段版本证据时，跨目录查询保持 unknown。

## 刷新与安全

普通 `sync` 默认仍选择原有五个 Java 来源，所有选中来源成功才切换入口。基岩来源通过 `--providers bedrock-server,endstone,levilamina` 显式选择；需要失败隔离时仍须显式使用 `--partial`。每份原始来源保存 URL、实际抓取时间与原字节 SHA256。Endstone 的官方 HTML、LeviLamina 的官方 Markdown 原字节仅作为受限来源保存，HTTP 与静态导出均以 `text/plain` 和 `nosniff` 分发；不执行 HTML 或安装器。来源失败时既有 provider 状态与 `partial/stale` 语义继续适用。

已存在 Java 快照时，增量加入基岩目录可运行 `sync --partial --providers bedrock-server,endstone,levilamina`，让未选的 Java 来源以 `untouched` 状态保留；若要全部重新验证，可显式选择八个 provider 运行普通 `sync`。直接对已有 Java 快照执行仅选择三个基岩 provider 的普通 `sync` 会生成仅含这三个来源的新快照。

快照 `status.partial` 只描述混合来源或历史回补，不能替代各目录的 `coverage` 和 `compatibility.status`。例如三个基岩来源都成功抓取时，快照可为非 partial，但 BDS 仍只有当前链接，Endstone/LeviLamina 的未知配对仍为 unknown。

兼容配对的 `evidenceUrl` 必须指向同份快照内的原始来源。下载接口未提供构件摘要时不伪造校验值；下载和安装仍由消费者自行校验并决定。上线前应对真实上游抓取、HTTP/静态导出、Go/TypeScript 客户端和平台部署模板分别验证。
