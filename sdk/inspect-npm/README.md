# @nexusmc-cn/nexusmeta-inspect

在 Node 22.19+ 与现代浏览器的独立 Worker 中检查本地 Minecraft 资源字节。解析器复用 NexusMeta 的 Go 实现，返回现行 `resource_report`，保留多组件、原始声明、摘要与诊断。

同一解析核心也作为可直接导入的 Go module 发布：[`github.com/NexusMC-CN/nexusmeta/sdk/inspect-go`](../inspect-go/README.md)，根包名为 `nexusmetainspect`。Go API 适合 Go 启动器或服务直接检查本地路径/字节；本 npm 包只携带预编译 Wasm，不要求消费方安装 Go。

```ts
import { inspect_resource_bytes, InspectError } from '@nexusmc-cn/nexusmeta-inspect';

const controller = new AbortController();
const report = await inspect_resource_bytes(bytes, {
  file_name: 'fabric.mod.json',
  signal: controller.signal,
  timeout_ms: 30_000,
});
console.log(report.status, report.components);
```

`bytes` 必须是 `Uint8Array`（Node 的 Buffer 也可使用）；`file_name` 是文件名提示，使用规范相对路径，不接受磁盘绝对路径。裸描述文件按 basename 识别，与原生文件入口一致，例如 `metadata/fabric.mod.json` 的报告描述路径为 `fabric.mod.json`；压缩包内部路径保持原样。调用者缓冲区不会被转移或修改。每次调用创建一个 Worker，并在返回、异常、取消或超时后终止。Node 中 Promise 等待线程终止后才结算。导入包不会创建 Worker 或加载 Wasm。

支持 ZIP/JAR/MCPACK/MCADDON/MCWORLD/MCTEMPLATE、LeviLamina .mcmod、Endstone Python .whl、原生 PMMP .phar，以及裸 Fabric/Quilt JSON、Forge/NeoForge TOML、Bukkit/Paper YAML、`pack.mcmeta` 和 Bedrock `manifest.json`。Java 数据包/资源包、OptiFine/Iris 格式光影包、Java/Bedrock 世界与 Bedrock 世界模板使用同一 Go 解析核心。报告组件可带 `metadata`，保留描述、Bedrock 声明和安全的世界摘要；简单 `shaders.properties` 属性行的 Iris 特性与 OptiFine 最低版本声明也写入此字段。复杂属性语法给出诊断，`last_played_unix_ms` 是 Unix 毫秒。已知压缩包扩展名的无效内容不会回退成裸描述文件。文件名只作为解析提示，不推导未声明的 Minecraft 版本或光影加载器兼容性，也不把多个组件压成唯一类型。

Java 插件另支持 Velocity 和 BungeeCord 声明；Bedrock 插件/模组另支持 Nukkit、PMMP 原生 PHAR、Endstone Python wheel 和 LeviLamina 当前 bf45b1 lip .mcmod。plugin.yml 可跨多个 API 家族重名，报告可能标为 ambiguous_plugin_family；Folia 的 folia-supported 只表示声明，不证明运行兼容。PMMP 仅提取根 plugin.yml，不执行 PHP；Endstone 不导入 Python；旧 Levi manifest 不支持。Bedrock .mcaddon 不制造独立组件身份。

`complete`、`partial`、`invalid` 与 `unrecognized` 均为正常报告状态。错误通过 `InspectError.code` 表达：

| code | 含义 |
| --- | --- |
| `INVALID_INPUT` | 参数、文件名、压缩包或底层输入限制不满足约定 |
| `INPUT_TOO_LARGE` | 超过 64 MiB 桥接上限，或解析报告达到原生报告限额 |
| `CANCELLED` | AbortSignal 已取消 |
| `TIMEOUT` | 达到调用超时 |
| `RUNTIME_ERROR` | Worker、Wasm 资产加载或运行故障 |

JS 在复制前检查 64 MiB 上限，Worker 和 Go 桥再次检查。原生解析器仍应用其既有输入与报告限额，裸描述文件最多 2 MiB。默认超时 30 秒，允许整数 1–120,000 毫秒。并发调用相互独立，各自占用 Worker 与 Wasm 内存；批量处理请限制调用并发。

浏览器用法要求 module Worker 与 WebAssembly。将发布包的完整 `dist/` 目录保持相对路径部署，直接从 `dist/index.js` 导入即可；Worker 的脚本、`assets/wasm_exec.js` 和 `assets/resource.wasm` 必须可读取，Wasm 使用 `application/wasm` MIME。浏览器需要加载这些本地部署资产，不会把输入上传到网络。若使用打包器，必须保留 Worker 和资产 URL 的相对关系；本包验收覆盖浏览器直接 ESM 消费，未承诺所有打包器自动复制 Go 资产。SSR 在调用时使用 Node worker_threads。

解析不解包到磁盘，不执行 JAR、脚本、installer processors 或游戏，不读取业务数据库，不请求上游资源。运行时不依赖 Go 编译器或快照客户端。

开发构建需 Go 1.27.4、Node 与 pnpm 11.25.0：

```sh
pnpm install --frozen-lockfile
pnpm build
pnpm typecheck
pnpm test
pnpm pack:check
```

构建从相同 Go 工具链复制 `wasm_exec.js`，并记录 Go 版本、依赖版本及资产 SHA-256 到 `dist/assets/build-info.json`。`pack:check` 安装真实 tarball，在无 Go PATH 的 Node 消费进程、NodeNext/Bundler 类型检查和真实 Chromium Worker 中验证；可通过 `NEXUSMETA_TEST_BROWSER` 指定 Chromium 可执行文件。测试与打包成功不代表 npm 已发布。
