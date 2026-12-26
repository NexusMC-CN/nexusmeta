# NexusMeta 内容包与世界元数据解析

## 目标与边界

本次扩展现有只读 `resource_report` v1 解析器，不增加在线上传、安装执行、主站数据库依赖或版本兼容性推断。解析核心仍在 `sdk/inspect-go`，NexusMeta CLI、Go API 和 Go/Wasm 包复用同一实现。

支持 Java 数据包、资源包、OptiFine/Iris 格式光影包与世界存档，以及 Bedrock `.mcpack`、`.mcaddon`、`.mcworld` 和 `.mctemplate`。`.mcaddon` 输出所含组件，不制造没有独立声明的“附加包”身份。

## 报告契约

保留 `schema_version: 1`，组件增加可选 `metadata` 对象，存放作者声明或世界文件中可核实的描述性信息。`constraints` 继续保存包格式及最低引擎版本等兼容约束；`dependencies` 保留 Bedrock 包依赖与世界引用的包 ID/版本。新增 `shader_pack`、`world`、`world_template` 组件类型；它们不等于主站的资源分类，也不自动产生发布记录的加载器或 MC 版本组合。

Java `pack.mcmeta` 的 `description` 作为原结构放入组件 `metadata`，不把描述冒充标题；已声明 overlay 中的 data/assets 同样是包角色证据。Bedrock manifest v2 的名称、UUID、版本继续使用既有顶层字段；已声明的 description、authors、license、url、product_type、capabilities、pack_scope 可放入 `metadata`。有 `texts/languages.json` 时只从声明语言中选取本地化名称，优先 `en_US`，否则按声明顺序；未解本地化键给出诊断。`world_template` 模块单独识别。未知模块及 manifest v3 保持可诊断，不能误认成已支持格式。

Java 光影包以包根或唯一一层包装目录下的 `shaders/` 程序文件为证据；`shaders.properties` 可选。报告记录文件路径、摘要和结构，并从简单的字面 `key=value` 行提取 `iris.features.required`、`iris.features.optional` 与 `version.<mc_ver>` 声明。后者是最低 OptiFine 版本声明，不是 MC 兼容版本集合。属性续行、转义和其他分隔语法会给出诊断，不猜测其值。解析器不执行或编译着色器。`loader` 使用 `shaderpack` 表示包格式；不能仅凭文件布局断言某个版本的 OptiFine 或 Iris 一定可用，也不把资源包 `assets/*/shaders/` 误判成独立光影包。

Java 世界从 gzip NBT `level.dat` 的 `Data` 复合标签读取少量公开描述字段；Bedrock 世界从带长度前缀的小端 NBT `level.dat` 读取同类字段，并可利用 `levelname.txt` 和世界包引用清单。两版的 `LastPlayed` 统一输出为 `last_played_unix_ms`。只在根目录或唯一一层包装目录识别世界。世界报告不暴露完整 NBT、种子、玩家资料或区块数据；不将声明的 DataVersion / Version.Name 推导为可运行版本范围。世界模板的 manifest 是模板身份来源，不同时生成一个独立世界组件；其 `dependencies` 对象分别保留 `manifest` 与世界包引用。世界内部附带的行为包和资源包不视为独立发布。

## 输入与失败语义

维持既有归档、条目、嵌套层级、描述文件和报告上限；`level.dat` 读取和 NBT 解压额外有界，并检查取消。已知的 `.mcworld` / `.mctemplate` 坏 ZIP 应拒绝为 `ErrInput`。错误的世界描述进入 `invalid_descriptor` 诊断；无法判明类型的包维持 `unrecognized` 或 `partial`，不静默猜测。大于 Go 归档上限 256 MiB 或 Wasm 桥接上限 64 MiB 的世界包仍会拒绝，目录模式也受既有 512 MiB 总量限制。

## 验证

以真实字节构造的 Java/Bedrock NBT 和 ZIP 夹具检查字段、类型、嵌套包、包装目录、损坏格式、越界输入及不误判；先运行失败测试，再实现。验证 Go 解析 module、独立 Go consumer、NexusMeta CLI、Go/Wasm 原生一致性及 TypeScript 包的构建与测试。

格式依据：[Bedrock pack manifest](https://learn.microsoft.com/en-us/minecraft/creator/reference/content/addonsreference/packmanifest)、[Minecraft 文件扩展名](https://learn.microsoft.com/en-us/minecraft/creator/documents/minecraftfileextensions)、[世界模板结构](https://learn.microsoft.com/en-us/minecraft/creator/documents/createaworldtemplate)、[Iris 光影包识别实现](https://github.com/IrisShaders/Iris/blob/26.1/common/src/main/java/net/irisshaders/iris/Iris.java)。Java `level.dat` 字段按实际 NBT 结构解析，未将其描述为完整的 Mojang 官方 schema。
