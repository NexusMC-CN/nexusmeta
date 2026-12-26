# NexusMeta：版本目录与静态分发

2026-10-18。方向已确定为后台生成、启动器 HTTP 消费，资源解析可在本地运行。服务源码位于仓库根目录，不依赖主站业务库、网站登录、NexusIndex、NexusMedia 或内部 gRPC。

## 职责与分期

一期提供 Minecraft Java、Fabric、Quilt、Forge、NeoForge 版本目录、明确支持关系及原始来源快照。二期增加五类资源描述文件的本地解析；三期补充安装元数据和其他游戏适配器扩展点，具体契约见[资源解析与安装设计](nexusmeta-parsing-installation-design.md)。HTTP／静态 JSON 始终是主要接口，主站接入和内部 gRPC 都是可选扩展，不成为核心运行依赖。所有阶段都不执行 JAR、处理器、脚本或游戏启动，不自动修改主站受控字典。

游戏版本、加载器版本和两者的支持关系分别建模。Catalog 具有 `schemaVersion:1`、`gameId:minecraft-java`、`provider`、`gameVersions`、`loaderVersions`、`compatibility`。版本号保留上游拼写和顺序，不假定统一 SemVer。数组无条目时可能为 null，消费者应视为没有条目。

compatibility.status 为 known/partial/unknown；pairs 中每项均含 gameVersion、loaderVersion、evidenceUrl。Forge 的映射给出完整已知配对；Fabric/Quilt 显式逐游戏请求给出部分配对；NeoForge Maven 版本目录不提供明确 MC 配对，所以保持 unknown。没有条目不自动表示不兼容；未取证和已确认不兼容必须区别。

## 生成协议

官方 Minecraft Java 目录保留 Mojang 明示的最新正式版和快照指针，以及版本条目中的 complianceLevel。latest 必须指向本次官方目录内相应类型的条目，不能指向旧快照回补条目；不从目录顺序猜测最新版本。旧快照中无这些字段的目录仍可读取。

新抓取的官方目录缺少 latest 或传入 null 时拒绝发布；字段可选仅用于兼容已有快照。老快照即使没有 provider 状态，报告发布后仍按原始来源文件的获取时间判断目录是否 stale。

目录快照的 manifest 另存 catalogRefresh：publish、默认 sync 或显式 sync-partial 的模式、开始与完成时间、选定和失败的上游。来源 URL、SHA256、获取时间和保留来源快照 ID 仍分别保存在文件与 provider 状态；报告发布沿用最近一次目录刷新记录，不冒充一次新的目录刷新。全部选定上游失败时不发布新快照，status 的失败时间仍记录该次尝试。旧快照无 catalogRefresh 时继续按旧格式读取。部分或历史来源的快照继续显式显示 partial/stale，默认 sync 的全成全败语义不变。

`sync` 有总期限和独占 writer.lock；所有选定上游成功后发布，任一失败保留旧入口并记录最近失败。提供者选择决定本次快照完整内容，不静默混入未刷新目录。

目录同步失败独立于报告发布：后续发布资源报告或安装报告仍保持 stale，只有成功完成目录提交才恢复。恢复信息属于私有写入状态，公开 lastFailure 仍只含 at/code；旧记录或无效恢复信息按未恢复处理。lastSuccess/ageSeconds 保留当前快照的发布时间语义，来源新鲜度仍由各 source 的 fetchedAt 判断。

固定 HTTPS 上游、禁止重定向，单请求 15 秒、最多三次尝试、单响应 16 MiB。每目录最多 100000 个游戏/加载器版本、200000 个配对。保留原始 JSON/XML、SHA256、源 URL、ETag、Last-Modified 和成功验证时间。不会读取不可信清单中的任意 URL 作为代理；版本详情 URL 仅作为声明输出。

保留上一有效快照的来源作为条件请求缓存，校验缓存摘要再复用 304；304 不得在没有有效缓存时当成空成功。更新失败的中间数据不会覆盖已发布缓存。

暂存快照内含：

```text
manifest.json
catalogs/{provider}.json
sources/{provider}/{index}.json|xml
```

manifest 文件的 SHA256 是 snapshotId。所有文件及其大小、摘要、媒体类型和提供者写入 manifest；原始 source 文件还携带来源信息。文件先完整落盘，校验全部引用后才替换入口。旧快照保留；Linux 对必要目录同步，Windows 的实测保证限于进程中断一致性。最终入口 rename 后持久化步骤失败属于提交结果未知，运维应核对当前入口，不伪称完全回滚。

当前每次动态 HTTP 读取都会复核完整快照，即使响应只是 index 或 304，也会读取来源文件；这是保留的完整性门禁。二、三期扩展后快照最多1024个文件、总计64 MiB，每份资源/安装报告最多4 MiB，读取按块及文件之间复核取消。此实现没有高并发吞吐承诺，较大规模公开分发采用静态 export/CDN。

## HTTP 与启动器契约

- `/v1/index.json`：schemaVersion、snapshotId、manifestUrl、publishedAt。入口是短缓存指针。
- `/v1/snapshots/{snapshotId}/manifest.json`：schemaVersion、createdAt、files。每项 path 相对于 manifest 所在目录解析。
- `/v1/snapshots/{snapshotId}/catalogs/{provider}.json`：规范化目录。
- `/v1/snapshots/{snapshotId}/sources/{provider}/{index}.json|xml`：原始来源，精确路径以 manifest 为准。
- `/v1/status.json`：ready、lastAttempt、lastSuccess、lastFailure、ageSeconds、stale。

仅 GET/HEAD/OPTIONS；CORS*、nosniff、ETag/If-None-Match。index/status max-age=30，immutable snapshot max-age=31536000。缺少有效入口返回503，缺失文件返回404，其他方法405。没有远程更新/上传/管理端点，访问不触发抓取。客户端先固定 snapshot 再加载相关文件，避免跨更新拼接。公开 HTTPS 和缓存部署由运营方配置。

独立 `serve` 具有固定在途上限、HTTP超时和有界关闭；静态 `export` 只向新空目录输出已验证文件。数据根是私有受信目录，HTTP 不公开失败文件、锁、暂存、任意未列入 manifest 的文件或符号链接。

## 主站与未来扩展

如果主站未来读取目录更新字典，必须由 Node 显式投影、保留已有ID、revision/dirty门禁和平台加载器分类。NexusMeta 不直接访问主库、不创建新的内容实体或标签层级、不扩展发布兼容声明。二期本地解析不依赖 NexusMedia；网站可在其既有授权后复用受管字节，不重造上传和回收。

Java 目录使用 `gameId: minecraft-java`；显式选择的基岩 BDS、Endstone 和 LeviLamina 目录使用 `gameId: minecraft-bedrock`，来源与消费语义见 [基岩版本目录设计](nexusmeta-bedrock-catalog-design.md)。基岩当前 BDS 下载链接和已观察的历史快照不构成完整的客户端或服务端历史版本清单。安装描述生成目前仍面向 Java，未来若扩展基岩安装信息，须分别表达平台、client/server 条件与每个组合的真实证据。
