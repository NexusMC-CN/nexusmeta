# NexusMeta 二、三期：资源解析与安装元数据

2026-10-18。延续已批准的分期：后台生成、HTTP／静态 JSON 为主要接口，本地 Go 核心和 CLI 可脱离网站使用。主站投影与内部 gRPC 是可选扩展，本批不引入它们，不连接业务库。

## 数据流与边界

`inspect` 读取本地资源目录、描述文件或 ZIP/JAR/MCPACK/MCADDON，输出资源报告。`resolve` 从固定官方来源解析指定 Minecraft Java／加载器组合，或从本地 Forge/NeoForge installer 读取安装描述，输出安装元数据。两条命令默认输出 JSON，使用 `--publish --data` 可把结果并入不可变快照，再经既有 `serve`／`export` 分发。没有远程上传、解析任意 URL、执行处理器或启动游戏接口。

沿用一期 `/v1/index.json`、manifest 和不可变快照；旧字段名保持兼容。新报告使用 `schema_version:1`、`document_type` 及 snake_case 自定义字段。manifest 通过 `resources/{sha256}.json` 和 `installations/{sha256}.json` 列出报告；ID 为报告原始 JSON 字节的 SHA256。客户端固定 snapshot 后读取并核验，动态 HTTP 与静态导出的内容一致。

新增报告以内容摘要去重。发布报告保留当前目录与已有报告；后续 sync 替换本次所选目录，同时保留报告。报告是其输入时点的自包含证据，不伪称随目录自动重新解析。首次可以直接发布报告，不要求先同步版本目录。仍使用同一写锁和暂存发布协议，任何失败不得切换入口。保留既有 64 MiB 总预算；清单文件数上限提升为有界的 1024，报告各不超过 4 MiB，超过容量拒绝，显式清理和报告生命周期由后续独立功能处理。

## 二期资源报告

报告包含输入摘要／大小、检测到的多个组件、描述文件证据路径与摘要、声明式依赖和固定诊断码。一个文件可含多个 mod、多个生态描述或多个 Bedrock 包，不能压成一个唯一类型。报告不把插件默认文件名或包格式版本推导为游戏版本列表；只报告上游明示的约束。

支持 Fabric schema 0/1、Quilt schema 1、Forge/NeoForge TOML（兼容旧 Forge mcmod.info）、Bukkit/Paper YAML、pack.mcmeta 及 data/assets 结构、Bedrock manifest 的 header/modules/dependencies。Quilt 复合依赖保留原始 JSON；TOML/YAML 保留结构化原始声明。NeoForge 旧 mods.toml 通过依赖或声明证据判断，证据不足时标明 Forge/NeoForge 待确认。pack.mcmeta 支持 pack_format、supported_formats、min_format/max_format，不用格式号硬猜完整 MC 版本范围。Bedrock data/script 模块为行为包，resources 为资源包，混合或未知模块显式诊断。

输入只读且不解压到磁盘。拒绝越界、重复 ZIP 路径、符号链接和特殊文件；限制输入大小、条目数、解压声明总量、实际描述文件读取量及嵌套深度。MCADDON 只展开一层内嵌包，有限个数与大小。无网络访问、类加载、脚本或变量插值执行。未知 schema／表达式保留证据并给出诊断，不能当作成功验证全部兼容性。

组件的 scope 区分 package 与 embedded；模组内 pack.mcmeta 配合 data/assets 只证明内嵌内容，不自动证明独立数据包/资源包发布。单独 TOML 文件可直接输入；档案中的 TOML 仍须位于 META-INF。旧 mods.toml 的加载器身份只使用正向必需依赖作为证据，可选或冲突声明不用于认定 NeoForge。

语法或 schema 问题生成带 status/diagnostics 的本地报告；invalid/unrecognized 报告不能通过 CLI 发布，partial 可发布但必须由消费者保留诊断。已合法识别的多个组件不会因其他描述失败而被无声覆盖。

## 三期安装元数据

安装计划把输入来源列成有序 sources，每条含 kind、SHA256 和读取时间，远程来源还含 URL 与验证过的 SHA1。vanilla 详情、Fabric/Quilt 加载器 profile 及 Forge/NeoForge 本地 installer 通过 source_index 指向实际输入；本地 installer 不公开机器路径。来源索引是计划内位置，不是跨快照永久 ID。计划不声称仅凭目录来源就验证了安装成品。

发布时校验 source_index 的范围、来源角色以及 installer 的 input_sha256 关联；本地 installer 的 SHA256 指向整个 ZIP，内嵌 version profile 不冒充整个 ZIP 的摘要。远程 profile 的 source SHA256 指向抓取时的原始 JSON 字节，发布报告会重新排版 JSON，因此不能把报告内的 data 字节直接与原始摘要比较；读取原始输入时仍由解析器计算 SHA256。

消费者可分别读取默认用户 JVM 参数、Windows 服务端可选下载项，以及库的 include_in_classpath 和 downloadable。库布尔值缺省为 true；条件规则和原始 profile 继续保留，Windows 服务端 JAR 保持独立下载项。启动器仍需自行处理条件、下载与执行。

内置 Minecraft Java 适配器输出游戏、加载器版本、client/server、目标 OS/arch、Java 要求、主类、游戏/JVM 参数、下载项、库与 native 分类器、assets/logging、条件规则和 installer processors/data。保留上游规则表达式及条件，不把某个平台结果当成所有平台结果；未知规则／缺失平台条件导致需要消费者处理的诊断。参数保留占位符，不代填账号、令牌或本地路径。

Vanilla 使用 Mojang manifest 查找明确 ID，并按详情 SHA1 校验。Fabric/Quilt 必须从该游戏版本的 loader 列表验证所选组合，再读取对应 client/server profile；继承合并只沿已验证的 vanilla 基础版本。Forge/NeoForge 读取调用者提供的本地 installer ZIP 中 install_profile.json/version.json，核对 minecraft 与所选版本，保留坐标、处理器和数据替换声明；不自动执行 JAR，不称为已安装。现代与可解析的旧版 installer 明确区分，未知格式拒绝或标为不完整。

旧 Forge 的 install/versionInfo 格式兼容官方历史 `游戏版本-Forge完整构建` 标识，保留其原始大小写；游戏版本、target/id、继承和 Maven 坐标仍须精确匹配。不对任意标识做大小写折叠，也不扩大现代 Forge 或 NeoForge 的身份校验范围。

元数据状态区分可描述与需要进一步解析；缺少 SHA／大小、需 processor 生成、继承信息不足、旧服务端 bootstrap 等均显式列出，不伪造校验值或可执行安装完成结论。下载 URL 是声明，不在服务端代取任意库 URL。官方详情和 profile 网络读取使用固定 HTTPS host/path、禁止重定向、超时、总预算和响应上限。

其他游戏通过显式 Go adapter 注册表扩展，内置只有 Minecraft Java。注册表不是运行时插件加载或任意代码上传；不提供未实现的 Bedrock 版本安装保证。主站可作为普通 HTTP 消费者，gRPC 如以后需要只能适配同一模型。

服务端安装描述同样应用加载器明确声明的 Java 要求，但不混入 client 主类和库。Java 是声明值，不能由 MC 版本号推算。

## 发布恢复与诊断

Windows 在暂存目录重命名时可能短暂返回访问拒绝。发布仍采用原写锁和 rename 协议，仅对 Windows 的访问拒绝、共享冲突和锁冲突做有界、可取消的重试，永久错误仍失败；不删除目标或退化为逐文件覆盖。CLI 只输出固定阶段与 OS 数字错误码，不输出宿主路径或上游正文。错误码定义见 [Microsoft Win32 文档](https://learn.microsoft.com/en-us/windows/win32/debug/system-error-codes--0-499-)；实际改名行为和重试效果以本项目测试为准，不猜测占用进程。

## 验证

隔离样本覆盖全部资源格式、多个组件、复合依赖、格式版本变体与恶意档案；安装样本覆盖 vanilla 旧/新参数、规则/native、Fabric/Quilt 配对、Forge/NeoForge processors 与版本不匹配。CLI 集成测试覆盖 inspect/resolve/publish/HTTP/export/失败保留。真实官方 profile 只做单独只读 smoke。普通测试不依赖外网，不声称执行游戏或安装器；Linux race 仍由配置的 CI 执行。

## 格式依据

- [Fabric 描述规范](https://wiki.fabricmc.net/documentation%3Afabric_mod_json_spec)、[Quilt RFC](https://github.com/QuiltMC/rfcs/blob/main/specification/0002-quilt.mod.json.md)。
- [Forge 描述文件](https://docs.minecraftforge.net/en/latest/gettingstarted/modfiles/)、[NeoForge 描述文件](https://docs.neoforged.net/docs/gettingstarted/modfiles/)、[旧 Forge mcmod.info](https://docs.minecraftforge.net/en/1.12.x/gettingstarted/structuring/)。
- [Bukkit plugin.yml](https://docs.papermc.io/paper/dev/plugin-yml/)、[Paper 插件依赖](https://docs.papermc.io/paper/dev/getting-started/paper-plugins/)。
- [pack 格式范围变更](https://www.minecraft.net/en-us/article/minecraft-snapshot-25w31a)、[Bedrock manifest](https://learn.microsoft.com/en-us/minecraft/creator/reference/content/addonsreference/packmanifest?view=minecraft-bedrock-stable)。
- [Fabric Meta API](https://github.com/FabricMC/fabric-meta/blob/master/README.md)、[Quilt Meta API](https://meta.quiltmc.org/)、[Forge installer 模型](https://github.com/MinecraftForge/Installer/blob/2.0/src/main/java/net/minecraftforge/installer/json/Install.java)、[NeoForge installer 模型](https://github.com/neoforged/LegacyInstaller/blob/main/src/main/java/net/minecraftforge/installer/json/Install.java)。
