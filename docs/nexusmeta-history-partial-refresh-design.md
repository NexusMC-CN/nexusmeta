# NexusMeta 历史目录回补与逐来源刷新

## 目标与边界

目录刷新增加两种可独立核验的能力：用已经发布且完整验证的旧快照补回新版目录缺失的历史版本，以及由操作者显式启用 `sync --partial` 的逐上游失败隔离。普通 `sync` 保持原有严格原子语义：全部选中上游成功才发布；任一失败则保留旧入口并记录失败。`sync --partial` 不改变 `serve` 的只读行为、不访问主站数据库，也不下载 Maven 构件或在运行时启动游戏。

## 历史版本回补

回补只针对最新上游目录**完全没有列出**的游戏版本或加载器版本 ID。将旧快照的候选目录和来源字节完整校验后，再从同一 provider 的旧目录取回对应条目；首次回补的 `historicalSourceSnapshotId` 是该旧目录所在的不可变快照 ID，后续再次回补同一条目时保留最初的来源 ID。新版中存在相同 ID 时必须使用新版条目，哪怕它在后续步骤校验失败，也不能以旧条目替代或静默略过错误。回补不复制旧的 game/loader 支持配对，也不推导新的配对；若新增旧版本使原 `known` 支持矩阵不再完整，应降为 `partial`。

版本报告继续区分来源于当前上游的条目和历史回补条目。`historicalSourceSnapshotId` 是来源说明，并不证明该版本在最新目录仍可下载，也不证明与某个加载器组合兼容。

## 显式逐上游刷新

`sync --partial` 对 `--providers` 指定的上游逐一执行抓取。成功的 provider 用新目录替换；失败且旧快照有已验证目录的 provider 沿用旧目录并标 `retained`；失败且没有旧目录的 provider 标 `missing`，当前快照不捏造该目录。新版目录校验失败也按整个 provider 失败处理：可显式沿用完整旧目录，但不能将旧条目混入校验失败的新版目录，也不能把沿用目录标作已刷新。未选 provider 保留原内容并标 `untouched`；以前标记为 `missing` 的未选 provider 仍在清单中标为 `missing`。至少一个 provider 成功才允许切换快照入口；全失败返回错误、保持旧入口。首次刷新若只部分上游成功，可发布可用目录，但必须明示缺失列表与部分状态。

CLI 的部分刷新结果给出 `index`、`updated`、`retained`、`missing`、`failed`。其中 `failed` 是本次实际抓取失败的选中 provider，未选 provider 不计入失败；混合快照的 manifest 记录每个 provider 的状态。失败信息不得暴露私有 URL、凭据或错误正文。总期限与现有 `sync` 一样默认两分钟、最大十分钟；整个过程持现有独占 writer.lock，完整校验成功目录和沿用目录后以原子入口切换发布。

## 来源时间与公开状态

`publishedAt` 仍表示当前快照入口发布时间，不代表全部 provider 的抓取时间。每个来源的 `fetchedAt` 是它上次成功抓取或条件验证的时间；沿用旧来源必须保留旧时间。manifest 中的 provider 状态区分 `refreshed`、`retained`、`missing`、`untouched`，使消费者能识别混合来源。

`/v1/status.json` 的 `partial` 表示当前快照包含历史回补，或有 `retained`、`missing`、`untouched` 的 provider；因此即使本次选择的 provider 全部刷新成功，只要仍沿用未选目录，状态也保持 `partial`。`stale` 在 `partial` 时必须为 true。当前 `lastAttempt` 取最新快照的 `publishedAt` 与失败记录时间中的较晚者；它不是独立持久化的“最后一次目录抓取时间”，发布资源/安装报告可能推进它。`lastSuccess` 与 `ageSeconds` 保留快照发布意义，来源新鲜度看各 source 的 `fetchedAt`。发布报告不能清除目录失败标志或混合来源状态；只有后续有效目录刷新处理掉失败后才可复原。`export` 输出同一快照及其状态，不把混合来源伪装为全新。

## 验证

使用隔离 HTTP 样本和真实 repository 快照测试以下边界：新版缺失 ID 的回补与来源追溯、新版相同 ID 的优先级、错误新版不可被旧目录掩盖、兼容矩阵状态、单源成功与失败混合、首次缺失、全失败不切入口、未选来源保留、报告发布后仍 stale、导出的状态和 manifest 与在线读取一致。再执行 Go 模块、Go/TypeScript 消费者和文档契约测试。
