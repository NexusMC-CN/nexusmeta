# NexusMeta Rust 快照客户端

`nexusmeta-client` 通过 HTTP(S) 读取 NexusMeta v1 服务或静态发布站点。客户端使用 Rust 异步 HTTP，使用方可按需同时引入 `nexusmeta-inspect-rs` 处理本地资源。

```toml
[dependencies]
nexusmeta-client = { path = "../nexusmeta/sdk/rs" }
tokio = { version = "1", features = ["macros", "rt-multi-thread"] }
```

```rust
use nexusmeta_client::Client;

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let client = Client::new("https://meta.example.org")?;
    let snapshot = client.open_snapshot().await?;
    let catalog = snapshot.catalog("fabric").await?;
    println!("snapshot={} provider={}", snapshot.id(), catalog.provider);
    Ok(())
}
```

`open_snapshot` 校验入口和清单，使后续读取固定在同一快照。调用 `manifest()` 可查看每个来源的抓取状态。阶段内需要原始文档时，从 `files()` 取得路径，再调用 `read(path)`。客户端按清单核对响应字节长度与 SHA-256，HTTP 请求设置 30 秒超时并拒绝重定向。

## 与本地解析器组合

`Inspector` 读取本地路径或内存字节，结果与 `Snapshot::resource_report(id)` 共用 `Report` 类型。异步应用应把同步的 `Inspector` 调用放到阻塞任务中，本地解析之后可用 `Snapshot::catalog(provider)` 查询该加载器的版本目录。

下面示例假定应用已经依赖 `nexusmeta-inspect-rs`，并且有一个待解析的 Fabric 模组。

```rust
use std::path::PathBuf;

use nexusmeta_client::{Catalog, Client, Report};
use nexusmeta_inspect::Inspector;

async fn inspect_fabric_mod(
    client: &Client,
    path: PathBuf,
) -> Result<(Report, Catalog), Box<dyn std::error::Error>> {
    let report: Report =
        tokio::task::spawn_blocking(move || Inspector::default().inspect(&path)).await??;
    let snapshot = client.open_snapshot().await?;
    let catalog = snapshot.catalog("fabric").await?;
    Ok((report, catalog))
}
```

`resource_report(id)` 的参数来自清单中 `resources/<id>.json` 条目，对应报告文件原始字节的摘要。本地报告里的 `input_sha256` 标识被解析的输入。安装描述通过 `installation_plan(id)` 读取，对应 `installations/<id>.json`。更多本地用法见 [Rust 解析 SDK](../inspect-rs/README.md)。

在本目录运行 `cargo test --workspace --locked`，可使用已有的服务端发布样本验证快照读取。
