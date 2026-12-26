# NexusMeta

构建使用 Go 1.27.4，`go.mod` 声明最低 Go 版本为 1.25.0。Go 默认按模块声明自动选择工具链。设置 `GOTOOLCHAIN=local` 时须自行安装 Go 1.27.4。

NexusMeta 是面向启动器的游戏生态元数据生成器，提供 Minecraft Java、Fabric、Quilt、Forge、NeoForge，以及显式选择的基岩专用服务器、Endstone、LeviLamina 版本目录；同时生成本地资源解析报告和安装描述。后台生成不可变快照，通过 HTTP 或静态服务器分发；这是主要接口。启动器读取 JSON，不需要安装 Go。主站投影和内部 gRPC 是可选扩展，没有必需的站点连接或 gRPC 服务。

当前版本 0.3.0，Go 实现，TOML/YAML 使用固定版本的 go-toml 和 go-yaml 解析器。无 PostgreSQL、Redis 或 Node 运行时依赖。Node/pnpm 只是本仓库构建入口。它无需安装到 Minecraft 服务器中，面板和服务端安装工具也可以读取相同目录。

## 构建与运行

在仓库根目录运行以下 Linux 独立部署命令。

```sh
go build -mod=readonly -trimpath -o dist/nexusmeta ./cmd/nexusmeta
./dist/nexusmeta sync --data ./data
./dist/nexusmeta serve --data ./data --listen 127.0.0.1:4418
```

也可使用 Node ^22.19 / ^24.11 / >=26 与 pnpm 11.25：

```sh
pnpm install --frozen-lockfile
pnpm build
pnpm sync --data ./data
pnpm start --data ./data --listen 127.0.0.1:4418
```

Windows 的直接二进制为 `dist/nexusmeta.exe`。构建和正常运行无需 GCC；本机 Go race 需要受支持的 CGO C 工具链。

`sync` 是一次有界更新，默认总期限 2 分钟，可用 `--timeout 5m` 调整，最大 10 分钟。周期更新由部署环境显式调度；`serve` 从磁盘读元数据，不会因客户端访问而抓取上游。默认只监听 loopback，公开访问可使用 HTTPS 反向代理或 CDN。

需要允许某个上游失败而其他上游继续刷新时，显式运行 `sync --partial`。它按 `--providers` 的顺序逐个抓取；未传 `--providers` 时依次选择五个默认上游。至少有一个上游成功才发布新快照，并输出 `index`、`updated`、`retained`、`missing`、`failed`：失败且旧快照有对应目录的是 `retained`，失败且没有旧目录的是 `missing`，两者都列在 `failed`。所有选中上游都失败时保持旧入口并返回失败。混合快照的 manifest 按 provider 记录 `refreshed`、`retained`、`missing` 或 `untouched`，各来源的 `fetchedAt` 仍是实际成功抓取时间，旧来源不会伪装为本次获取。当前快照含历史回补或任一 provider 状态为 `retained`、`missing`、`untouched` 时，`/v1/status.json` 的 `partial` 与 `stale` 为 true。`lastAttempt` 取最新快照发布时间或失败记录时间中较晚者，并非独立的目录抓取时间；发布资源/安装报告可能推进它，但不会清除目录失败标志。普通 `sync` 仍是整批成功后才发布，不隐式改成逐源更新。

## 版本目录与兼容关系

```sh
./dist/nexusmeta sync --data ./data --providers minecraft,fabric,quilt,forge,neoforge \
  --game-version 1.20.1
```

`--providers` 默认包括五个上游。普通 `sync` 的显式选择决定**本次完整快照包含哪些目录**，不合并旧快照中的其他目录；`sync --partial` 会沿用旧快照中的未选或刷新失败的目录并在状态中明示。`--game-version` 可以重复，最多 8 个，为 Fabric/Quilt 增加逐游戏版本查询的兼容证据。所选游戏版本必须出现在相应上游的支持目录中。

基岩目录需显式选择，不改变默认五个 Java 来源：`sync --data ./data --providers bedrock-server,endstone,levilamina`。若只希望单一来源失败时其余继续刷新，再加 `--partial`。各目录与证据边界见 [基岩版本目录设计](docs/nexusmeta-bedrock-catalog-design.md)。

| Provider | 目录来源 | 兼容语义 |
| --- | --- | --- |
| minecraft | Mojang `version_manifest_v2.json` | 保留 release/snapshot/old_alpha/old_beta 与上游顺序，正式版由 type 判定 |
| fabric | Fabric Meta v2 | 全局 game/loader 列表分别保存；显式逐游戏查询的配对标为 partial |
| quilt | Quilt Meta v3 | 与 Fabric 相同，未逐游戏查询的配对保持 unknown |
| forge | Forge 官方 Maven JSON | 使用明确的 game → 完整 build 映射，配对标为 known |
| neoforge | NeoForged Maven XML | 保留构件版本与坐标；仅有版本清单时，游戏兼容标为 unknown |
| bedrock-server | Minecraft 下载服务当前链接 | `minecraft-bedrock`；按 Windows/Linux 与 release/preview 保留当前 BDS 下载，`coverage: current_only`；旧快照回补条目标来源后为 `observed_history` |
| endstone | Endstone Releases 与官方支持版本表 | `minecraft-bedrock`；自身 release 列表与有证据的 BDS `server` 配对，其他配对 unknown |
| levilamina | LeviLamina Releases 与官方支持版本表 | `minecraft-bedrock`；自身 release 列表与明确的 `server`/`client` 配对，模糊版本声明不展开 |

Forge loader ID 保留完整的 `game-build` 身份。NeoForge 不根据版本号猜游戏版本。Fabric/Quilt 两个独立版本列表不表示笛卡尔积兼容，`partial` 下没有出现的配对表示尚未提供证据，不能当作已确认不兼容。

`sync` 保存目录源 manifest 的原始快照，Java Minecraft 每个版本条目的 `url` 仍指向上游详情。它不递归镜像所有详情、游戏文件或 Maven 库；指定 Java 组合的安装元数据由 `resolve` 单独生成。基岩 BDS 当前链接没有上游构件摘要，目录只描述来源与下载地址，不宣称安装完成或历史链接仍可用。Java 与 Bedrock 的 `gameId` 不可混用；基岩目录不提供 Java 的 `latest` 指针。

新版目录缺少的旧版本可从已经验证的旧快照回补，回补的版本条目带 `historicalSourceSnapshotId` 指向首次回补所依据的快照；多次回补仍保留最初来源 ID。新版目录仍列出的相同 ID 始终使用新版记录；对新版条目的校验失败不能通过旧版同 ID 替代。历史版本的兼容配对不会因为仅有版本 ID 就自动推断。

## 资源解析与安装元数据

```sh
# 本地复核 JSON；不创建数据目录、不发布
./dist/nexusmeta inspect --input ./example.jar

# 显式发布资源报告，随后 HTTP 与 export 都能读取
./dist/nexusmeta inspect --input ./example.jar --publish --data ./data

# 生成并发布指定游戏/加载器组合的安装描述
./dist/nexusmeta resolve --game-version 1.20.1 --loader fabric \
  --loader-version 0.16.14 --side client --os linux --arch x86_64 \
  --publish --data ./data

# Forge/NeoForge 由调用者提供本地 installer，只读取，不执行
./dist/nexusmeta resolve --game-version 1.20.1 --loader forge \
  --loader-version 1.20.1-47.3.0 --installer ./forge-installer.jar \
  --publish --data ./data
```

也可使用 `pnpm inspect ...` 和 `pnpm resolve ...`。两条命令默认输出报告 JSON，`--publish` 时输出新的快照 index；其报告路径在 manifest 中。`--timeout` 默认 2 分钟、最大 10 分钟。主接口仍是生成后的 HTTP／静态 JSON，没有远程上传或按请求在线解析接口。

资源输入支持目录、单独描述文件、ZIP/JAR/MCPACK/MCADDON/MCWORLD/MCTEMPLATE、LeviLamina .mcmod、Endstone Python .whl 和原生 PMMP .phar，以及一层嵌套的 Bedrock 包或世界。识别 Fabric/Quilt、Forge/NeoForge、Bukkit/Paper、Velocity/BungeeCord、Nukkit/PMMP、Endstone Python、LeviLamina 当前 lip 模组、Java 数据包/资源包/OptiFine 与 Iris 格式光影包/世界、Bedrock 行为包/资源包/世界/世界模板。Java `pack.mcmeta` 的新旧格式与已声明 overlay、Bedrock manifest v2 的元数据和本地化名称均保留；manifest v3 仍标为不支持。`.mcaddon` 输出所含组件，不制造未声明的独立身份。一个文件可输出多个组件；包格式和依赖约束保留原声明，不推导不存在的 MC 支持集合。语法/未知 schema 通过 status 和 diagnostics 表达；invalid/unrecognized 报告可本地查看，不能经 CLI 发布。partial 表示存在需要复核的声明，不是可安装保证。

组件新增可选 `metadata`，保存包描述、Bedrock 作者/许可证/能力，或世界中可公开展示的名称、游戏模式及版本声明。`last_played_unix_ms` 统一为 Unix 毫秒；不输出世界种子、玩家资料或完整 NBT。世界模板的 manifest UUID/版本是身份来源，`level.dat` 信息并入同目录模板；其 `dependencies` 对象分别保留 `manifest`、`behavior_packs`、`resource_packs`。光影包只根据 `shaders/` 下程序文件识别，`shaders.properties` 可选；简单属性行的 Iris 特性和 OptiFine 最低版本声明写入 `metadata`，复杂属性语法给出诊断。文件布局和最低版本声明不证明特定 OptiFine/Iris 或 MC 版本兼容。Bedrock `texts/languages.json` 存在时只选其中声明的语言；本地化键无法解析会给出诊断。

组件 `scope=package` 表示包本身的描述，`scope=embedded` 表示模组内嵌的 data/assets 或光影内容，不应由后者推导出独立发布。资源输入最多 10000 条目、256 MiB ZIP（目录累计 512 MiB）、声明解压 512 MiB；每份描述最多 2 MiB，累计最多 64 份／16 MiB。世界 `level.dat` 解压后最多 4 MiB，只读取少量字段，不扫描区块。嵌套包最多 8 个、每个 32 MiB、累计 64 MiB，只展开一层；Wasm 桥另有 64 MiB 输入上限。拒绝重复键、重复路径、别名 YAML 与过深结构，不执行其中的类、脚本或入口。

Vanilla 从 Mojang manifest 解析精确版本并校验详情 SHA1；Fabric/Quilt 先验证游戏/加载器配对，再合并相应 client/server profile。Forge/NeoForge 解析本地 installer 的版本描述、安装库、processors/data；不运行 Java 或处理器。安装报告保留条件参数、rules/natives、占位符和来源。`needs_resolution` 明确表示消费者还需处理校验值、平台条件、processor 或服务端 bootstrap；`described` 也只表示元数据已描述，不表示已安装。NexusMeta 不安装 Java、不登录账号、不执行游戏。

新增插件格式：Java 侧读取 Velocity 的根 velocity-plugin.json、BungeeCord 的 bungee.yml，并保留 Bukkit/Paper 的声明。Folia 的 folia-supported 仅是作者声明，不证明线程安全；Spigot、Purpur、Waterfall 没有从描述文件可证明的独立兼容标签。孤立 plugin.yml 在 Bukkit、Nukkit、BungeeCord 之间可能重名，无法确定目标时给出 ambiguous_plugin_family 诊断，不推定可运行性。

Bedrock 侧读取 Nukkit 的 nukkit.yml、PMMP 原生 PHAR 的根 plugin.yml、Endstone Python wheel 的发行元数据与 [endstone] 入口，以及 LeviLamina 当前 bf45b1 lip .mcmod。PMMP PHAR 只验证结构、CRC 和可验证的摘要签名，不运行 PHP；缺少公钥时拒绝 OpenSSL 签名，也不将 ZIP 包装的 .phar 当作原生 PHAR。Endstone 不导入 Python 模块或解析 C++ 二进制。旧 tooth.json 和旧 Levi 运行时 manifest 标为不支持。Bedrock .mcaddon 仍只报告其内含包，不制造独立身份。

其他游戏通过显式 Go adapter 注册扩展，当前内置只有 Minecraft Java。该机制不加载用户上传的代码；主站与 gRPC 扩展可复用同一报告模型。

解析核心位于可直接导入的 [Go 解析模块](sdk/inspect-go/README.md)，根包名为 `nexusmetainspect`，Wasm 桥位于模块的 `cmd/resource-wasm`。生成器的 `internal/input` 和 `internal/resource` 通过兼容别名复用解析核心。从源码构建生成器时需保留 `sdk/inspect-go` 目录。

报告内的 raw/profile 字段保留原声明结构与未知字段，输出时会重新格式化 JSON；source/descriptor 摘要针对读取时的原字节，不能用重新格式化后的对象直接复算。发布文件自身的大小和 SHA256 则由 manifest 给出，客户端按实际 HTTP／静态文件字节校验。

## 启动器读取

可使用 [Go 快照客户端](sdk/go/README.md)、[TypeScript 快照客户端](sdk/npm/README.md)或 [Rust 快照客户端](sdk/rs/README.md)读取以下 HTTP／静态快照协议；npm 快照包不含 Wasm。需要在 Node 或浏览器中解析已有的本地资源字节时，可另装[Go/Wasm 本地解析包](sdk/inspect-npm/README.md)。Rust 应用可集成 [Rust 本地解析适配器](sdk/inspect-rs/README.md)。

1. GET `/v1/index.json`，取得 `snapshotId` 和 `manifestUrl`。
2. GET 该 `manifestUrl`，固定这次读取的快照。
3. 从 manifest 的 `files` 找到所需 `catalogs/{provider}.json`，相对于 manifest 所在目录解析路径，核对大小与 SHA256 后读取。
4. 读取同一快照的 `sources/` 可追溯原始来源、抓取时间、上游 ETag 和摘要。

资源报告与安装描述同样在 manifest 的 `files` 中，路径分别为 `resources/{sha256}.json`、`installations/{sha256}.json`。报告 ID 是文件原字节 SHA256，新自定义字段使用 snake_case：`schema_version`、`document_type` 等；一期 index/catalog 字段保持原协议。首次可以只发布报告；后续 sync 保留报告，报告发布保留现有目录和其他报告。报告保存输入时点的证据，不会随目录刷新自动重新求解。

```js
const base = 'http://127.0.0.1:4418';
const indexResponse = await fetch(`${base}/v1/index.json`);
if (!indexResponse.ok) throw new Error('metadata unavailable');
const index = await indexResponse.json();
const manifestURL = new URL(index.manifestUrl, base);
const response = await fetch(manifestURL);
if (!response.ok) throw new Error('snapshot unavailable');
const manifest = await response.json();
const file = manifest.files.find(file => file.path === 'catalogs/minecraft.json');
if (!file) throw new Error('provider absent from snapshot');
const catalogResponse = await fetch(new URL(file.path, manifestURL));
if (!catalogResponse.ok) throw new Error('catalog unavailable');
const bytes = await catalogResponse.arrayBuffer();
if (bytes.byteLength !== file.size) throw new Error('size mismatch');
const digest = [...new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))]
  .map(byte => byte.toString(16).padStart(2, '0')).join('');
if (digest !== file.sha256) throw new Error('digest mismatch');
const catalog = JSON.parse(new TextDecoder().decode(bytes));
```

HTTP 支持 GET/HEAD/OPTIONS、公开只读 CORS、ETag 和 If-None-Match。index/status 的缓存期限为 30 秒；快照 URL 为一年 immutable。没有有效快照时 index 返回 503，缺失快照返回 404；没有远程写入、刷新或文件上传接口。SHA256 用于完整性检查，不代替 HTTPS 来源认证。

`/v1/status.json` 提供 ready、最近成功/尝试时间、固定失败码、ageSeconds 与 stale。最近目录同步失败或成功快照超过 24 小时，stale 为 true；已有有效快照仍可读取。发布资源报告或安装报告不会解除目录同步失败，只有后续成功的目录同步才会恢复该状态。升级前留下的失败记录也保守保持 stale，直到再次成功同步。

lastSuccess 与 ageSeconds 仍表示当前快照的发布时间与年龄，发布新报告不会重写已保留来源的 fetchedAt，不代表所有目录刚刷新；消费者需分别检查来源时间。静态导出的 status 是导出时状态，离线消费者应自行计算快照年龄。

## 快照、导出和恢复

生成过程先在私有数据目录暂存并校验完整文件，再发布内容摘要命名的快照，最后替换 `v1/index.json`。旧快照保留，客户端可以继续读取旧 URL。选定来源任一失败时，整个更新失败，旧入口保留，状态记录失败；不会混合旧/新来源冒充全新成功。

数据目录必须由单一受信用户管理。`writer.lock` 覆盖抓取和发布，避免两个进程交错更新；服务可以并行读取。异常终止可能留下锁：先停止并确认所有 sync 进程已退出，检查并移除该数据目录中的 `writer.lock` 后重新同步，不能在仍有写进程时删锁。

独立 HTTP reader 在每次读取时复核快照清单及全部引用文件的摘要，HEAD/304 也会做这项校验。快照最多 1024 个文件，合计上限 64 MiB，每份报告最多 4 MiB；HTTP 同时处理最多 8 个请求，并传递取消到文件读取。超过预算的更新会拒绝。高流量分发建议使用 export 后的静态服务器/CDN，不能将本实现视为已通过高并发压测。

Linux 发布会同步文件及必要目录项；Windows 验证进程中断与入口替换，不承诺跨平台断电持久性。若最终提交目录项的同步本身失败，写入结果可能未知，应检查 index/status 后重试；旧快照文件仍保留。

Windows rename 遇到错误码 5/32/33 时最多尝试 8 次，总等待 635 ms，期间可取消；持续占用或永久权限错误仍失败，不删除目标或改为逐文件覆盖。CLI 错误只提供固定阶段和 OS 数字码，便于诊断且不输出本地路径。

```sh
./dist/nexusmeta export --data ./data --out /srv/nexusmeta-public
```

导出目标须是数据目录以外的新目录或空目录，不覆盖已有站点文件。导出固定一个有效快照，验证全部引用和摘要，再发布 `v1/`；可以直接交给静态服务器/CDN。不要把整个私有 data 目录作为静态目录，也不要手改内容摘要快照中的文件。

没有自动回收旧快照；清理属于部署方显式操作，应先制定消费者缓存和保留期限。复制/备份时建议使用 export 固定完整快照。

## 测试与分期

```sh
go test ./... -count=1 -cover
go vet ./...
go test -race ./...  # Linux CI；需要受支持的 C 工具链
pnpm build
pnpm test
pnpm vet
```

默认测试使用隔离 HTTP 样本，不访问真实上游。真实只读同步的结果单独记录；目录刷新、HTTP 消费和静态导出均可脱离主站运行。

- 一期：本目录实现的版本目录、支持证据、快照、HTTP/静态分发。
- 二期：本地解析核心与 CLI，覆盖 Fabric/Quilt、Forge/NeoForge TOML、Bukkit/Paper、pack.mcmeta 与 Bedrock addon，返回声明和证据。
- 三期：安装依赖、Java/平台条件、启动参数、processors 声明及显式游戏适配器扩展点；没有处理器执行或完整安装器。

设计见[整体架构](docs/nexusmeta-design.md)和[资源解析与安装](docs/nexusmeta-parsing-installation-design.md)。参考 [Modrinth Daedalus](https://github.com/modrinth/code/tree/main/apps/daedalus_client) 的后台生成和静态分发思路，Go 实现不复制其 Rust 代码或补丁数据。

## 独立静态发布

Linux / 宝塔 + EdgeOne 的可重复发布、回滚、快照保留与隔离配置见 [静态部署指南](docs/nexusmeta-static-deployment.md)。Nginx 模板位于 `deploy/nginx/nexusmeta.conf`，发布入口为 `python3 deploy/publish.py`。静态 status 仅表示导出时刻的状态。
