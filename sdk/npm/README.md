# @nexusmc-cn/nexusmeta-client

读取并校验 NexusMeta v1 HTTP 或静态 JSON 快照。ESM、零运行依赖，不包含 Wasm，不解析本地压缩包，不执行安装步骤。支持 Node 22+、具备 Fetch/WebCrypto 的现代浏览器和 Nuxt SSR；浏览器需安全上下文与源站 CORS 配置。

```sh
pnpm add @nexusmc-cn/nexusmeta-client
```

```ts
import { open_snapshot } from '@nexusmc-cn/nexusmeta-client'

const controller = new AbortController()
const snapshot = await open_snapshot({
  base_url: 'https://metadata.example',
  signal: controller.signal,
})
const fabric = await snapshot.get_catalog('fabric')
console.log(snapshot.snapshot_id, fabric.check_pair('1.20.1', '0.16.0'))
const levi = await snapshot.get_catalog('levilamina')
const serverPair = levi.compatibility.pairs.find(pair => pair.target === 'server')
if (serverPair) console.log(levi.check_pair_for_target(serverPair.gameVersion, serverPair.loaderVersion, 'server'))

for (const id of snapshot.list_resource_reports()) {
  const report = await snapshot.get_resource_report(id)
  console.log(report.status, report.components)
}
for (const id of snapshot.list_installation_plans()) {
  const plan = await snapshot.get_installation_plan(id)
  console.log(plan.status, plan.profiles)
}
```

`base_url` 必须是调用者信任的 HTTP(S) origin，可以带尾斜线，不能带子路径、凭据、查询或片段。协议路径固定从 `/v1` 开始；不访问报告内的外部 URL。可注入 `fetch_impl` 适配已有 HTTP 基础设施或确定性测试；实现须遵守 Fetch 契约。所有请求使用 `credentials: 'omit'`、`redirect: 'error'`，非成功状态及重定向直接失败，不重试。

`signal` 适用于打开操作与该句柄后续所有读取；取消后使用新 signal 重新打开快照。SDK 不设隐式超时，可用 `AbortSignal.timeout(ms)`。导入模块不产生 I/O，也不访问 DOM。Nuxt 可在 `useAsyncData` 等请求作用域中打开句柄，将普通报告作为 SSR 数据返回；含方法的句柄不应序列化到页面载荷。

`read_file(path)` 只读取该清单中列出的路径，返回新 `Uint8Array`。`manifest` 和目录句柄递归只读；报告 ID 是报告原字节的 SHA256，不是 `input_sha256`。索引/目录字段保留 camelCase，报告保留 snake_case，客户端方法使用 snake_case。导出 `Index`、`Manifest`、`File`、`Catalog`、`ResourceReport`、`InstallationPlan` 与相关嵌套类型；报告允许未知扩展字段，并检查 `schema_version` / `document_type` 判别头，不重新解释上游声明。

`snapshot.manifest.catalogRefresh` 提供目录刷新模式、起止时间及选定／失败来源；旧快照没有该字段时为 `undefined`。结合 `providers` 的逐来源抓取时间和状态读取，不能把快照发布时间当成所有来源的抓取时间。

`Catalog` 表达公开 JSON 原形，其中 `gameVersions`、`loaderVersions`、`compatibility.pairs` 可以是 `null`（Go 的空切片）。`get_catalog()` 返回的 `CatalogHandle` 使用 `NormalizedCatalog`，将这三个字段的 `null` 归一为只读空数组；其余字段保持原样。字段缺失或错误类型仍会拒绝。`read_file()` 始终保留原始 JSON 字节，不执行这项归一化。

资源报告与安装计划也保留 Go wire 原值：无 `omitempty` 的切片和映射允许 `null`，包括 `launch.game_arguments` / `jvm_arguments`、计划的下载/库/来源/诊断列表、安装器列表、资源报告列表及组件 `constraints`。例如遍历参数应写 `(plan.launch.game_arguments ?? []).map(...)`；遍历约束应先用 `component.constraints ?? {}`。报告读取不执行目录句柄的数组归一化。

`check_pair(game_version, loader_version)` 只使用同一条显式 pair：命中为 `supported`；缺席且来源声明 `known` 为 `unsupported`；缺席且来源为 `partial` 或 `unknown` 为 `unknown`。不会把两个版本列表组合成笛卡尔积。`partial`、`invalid`、`unrecognized`、`needs_resolution` 等报告状态是返回数据，不是传输异常。

基岩目录使用 `gameId: "minecraft-bedrock"`，provider 为 `bedrock-server`、`endstone` 或 `levilamina`。`coverage` 分别说明当前 BDS 链接、已观察到的历史快照或项目已发布版本，不表示完整基岩客户端历史清单。BDS 的 `gameVersions[].downloads` 按正式／预览和 Windows／Linux 保留链接；Endstone／LeviLamina 的 `compatibility.pairs[].target` 明示服务端或客户端。基岩目录须调用 `check_pair_for_target(game_version, loader_version, 'server' | 'client')` 才能得到有证据的配对；旧 `check_pair()` 对基岩始终返回 `unknown`，避免丢掉目标维度。Java `check_pair()` 行为不变，Java 目录没有目标维度证据，因此其 `check_pair_for_target()` 返回 `unknown`。

打开操作读取索引与清单原字节，验证清单 SHA256 等于 `snapshot_id`。后续文件始终从该固定快照读取，入口切换不影响旧句柄。只对实际读取的文件核对 SHA256 与长度；打开成功不表示所有清单文件已读取或来源仍新鲜。SDK 不读取 status、不自动轮询或刷新，stale 与摘要有效性是独立信息。错误通过 Promise rejection 返回；取消保留调用者的 signal reason。

限额：索引 64 KiB、清单 4 MiB、最多 1024 项、所列文件合计 64 MiB；source 单项 16 MiB，资源报告和安装计划单项 4 MiB。使用有界 Fetch stream 读取，按 Fetch 实际解码后的字节计数、限额中断并校验摘要，不用可能描述压缩传输长度的 `Content-Length` 推断正文大小；清单路径必须规范、相对、唯一，且只位于 `catalogs/`、`sources/`、`resources/`、`installations/`。报告文件名必须对应清单 SHA256。这提供来自可信源站的内容一致性，不提供源站身份以外的签名认证。

开发验证：`pnpm install --frozen-lockfile`、`pnpm build`、`pnpm test`、`pnpm typecheck`、`pnpm pack:check`。最后一项在包外离线安装实际 tarball，检查 Node ESM、NodeNext、Bundler 声明及真实 Chromium 页面/Worker 消费。可用 `NEXUSMETA_TEST_BROWSER` 指定 Chromium 可执行文件。本地检查不表示 npm 已发布或生产源站已部署。

`tests/fixtures/publisher/` 来自本仓库 NexusMeta 的真实 `Publish`、`PublishDocuments` 和 `Export`，包含未初始化的 launch 参数切片。样本以 `index.json`、`manifest.json`、`file-0.json` 等短文件名平铺保存，避免 Windows 路径长度限制；`file-N.json` 对应清单 `files[N]`，测试按清单重建原始路径映射，所有文件字节及摘要保持不变。开发者可在仓库中执行 `node tests/generate-publisher-fixtures.mjs` 重新生成（需要 Go）；普通包测试读取已保存字节，不需要 Go。声明回归和 tarball 消费检查同时验证可空 wire 值与未经判空的 `.map()` 错误。
