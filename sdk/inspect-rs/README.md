# NexusMeta 本地资源解析 Rust crate

`nexusmeta-inspect-rs` 提供可直接导入的 Rust API，通过 rust2go 复用 [Go 解析核心](../inspect-go/README.md)的受限本地资源解析核心。导入名为 `nexusmeta_inspect`；`Report`、`Component`、`Descriptor` 与 `Diagnostic` 为对应的 Rust 报告模型，支持 serde 序列化和反序列化。

```toml
[dependencies]
nexusmeta-inspect-rs = { path = "../nexusmeta/sdk/inspect-rs" }
```

`inspect` 接受本地文件或目录；`inspect_bytes` 接受调用者已有的归档或裸描述文件字节，并复制输入后再读取。输入、归档、嵌套包、描述文件和报告均沿用 Go 解析器的既有边界：不解包到磁盘、不跟随符号链接、不执行 JAR、脚本、installer processor 或游戏、不访问网络或业务数据库。路径须为 UTF-8；字节输入上限为 256 MiB，调用方读取文件时也应控制内存占用。

报告中的 `complete`、`partial`、`invalid`、`unrecognized` 是正常数据状态；`InspectError` 表示输入、解析上限、超时或桥接错误。接口为同步阻塞调用，默认解析期限为 30 秒，可通过 `Inspector::with_timeout` 设置；期限由 Go context 协作检查，不保证阻塞 IO 能在期限内返回，当前不提供外部取消句柄。

`input_sha256` 是输入摘要，组件中的 `descriptor_sha256` 是对应描述文件的摘要。可缺省字符串使用 `Option<String>`；`constraints` 使用 `HashMap<String, serde_json::Value>`，`dependencies` 与描述文件原始内容保留为 JSON，不将不同加载器的依赖表达式强行统一。模组附带的数据包或资源包会标记为 `scope = "embedded"`，不能作为独立可安装包处理。

Go 适配层位于 `go/`，rust2go 接口位于 `src/bridge.rs`；构建脚本在 `OUT_DIR` 生成桥接代码和库文件。Rust 与 NexusMeta 生成器共用一份 Go 解析实现，不重复实现解析规则。此 crate 不包含 HTTP 快照客户端或 Wasm 桥接。

## 调用示例

以下示例放入调用方的 `src/main.rs`。路径示例可在调用方目录执行 `cargo run -- "example.jar"`；内存字节示例不需要命令行参数。

### 输出完整 JSON

```rust

use std::{env, error::Error, path::PathBuf};

use nexusmeta_inspect::{inspect, Report};

fn main() -> Result<(), Box<dyn Error>> {
	let path: PathBuf = env::args_os().nth(1).map(PathBuf::from).ok_or("provide a file or directory path")?;
	let report: Report = inspect(&path)?;
	println!("{}", serde_json::to_string_pretty(&report)?);
	Ok(())
}

```

此示例还需在调用方的 `Cargo.toml` 中添加 `serde_json = "1"`。

### 读取模组信息并处理错误

```rust

use std::{env, path::PathBuf, process::ExitCode, time::Duration};

use nexusmeta_inspect::{Component, Diagnostic, InspectError, Inspector, Report};

fn main() -> ExitCode {
	let path: Option<PathBuf> = env::args_os().nth(1).map(PathBuf::from);
	let path: PathBuf = match path {
		Some(path) => path,
		None => {
			eprintln!("用法：mod-info <模组.jar 或目录路径>");
			return ExitCode::FAILURE;
		}
	};
	let inspector: Inspector = match Inspector::with_timeout(Duration::from_secs(10)) {
		Ok(inspector) => inspector,
		Err(error) => {
			eprintln!("无法配置解析器：{error}");
			return ExitCode::FAILURE;
		}
	};
	let report: Report = match inspector.inspect(&path) {
		Ok(report) => report,
		Err(error) => {
			match error {
				InspectError::InvalidInput => eprintln!("文件不存在、输入无效或超过输入上限"),
				InspectError::LimitExceeded => eprintln!("解析过程超过资源上限"),
				InspectError::Timeout => eprintln!("解析超时"),
				_ => eprintln!("解析调用失败：{error}"),
			}
			return ExitCode::FAILURE;
		}
	};

	// invalid / partial / unrecognized 是报告状态，仍需读取诊断信息。
	println!("解析状态：{}", report.status);
	println!("输入 SHA256：{}", report.input_sha256);
	println!("输入大小：{} 字节", report.input_size);
	println!("组件数量：{}", report.components.len());
	report.components.iter().for_each(|component: &Component| {
		println!("\n名称：{}", component.display_name.as_deref().unwrap_or("未声明"));
		println!("ID：{}", component.id.as_deref().unwrap_or("未声明"));
		println!("版本：{}", component.version.as_deref().unwrap_or("未声明"));
		println!("类型：{}", component.kind);
		println!("加载器：{}", component.loader);
		println!("运行环境：{}", component.environment.as_deref().unwrap_or("未声明"));
		println!("描述文件：{}", component.descriptor_path);
		println!("约束：{:?}", component.constraints);
		println!("依赖：{}", component.dependencies);
	});
	report.diagnostics.iter().for_each(|diagnostic: &Diagnostic| {
		eprintln!("[{}] {}：{}", diagnostic.severity, diagnostic.code, diagnostic.message);
	});
	ExitCode::SUCCESS
}

```

### 解析内存字节

```rust

use std::error::Error;

use nexusmeta_inspect::{inspect_bytes, Component, Report};

fn main() -> Result<(), Box<dyn Error>> {
	// 此处使用内存中的描述文件，也可以传入已读取的 JAR/ZIP 字节。
	// 传入 JAR 字节时，name 应为 "example.jar"，不传本地绝对路径。
	let bytes: &[u8] = br#"{
		"schemaVersion": 1,
		"id": "demo_mod",
		"name": "Demo Mod",
		"version": "1.0.0",
		"environment": "client",
		"depends": { "minecraft": ">=1.20.1", "fabricloader": ">=0.15.0" }
	}"#;
	let report: Report = inspect_bytes("fabric.mod.json", bytes)?;
	println!("状态：{}，SHA256：{}", report.status, report.input_sha256);
	if let Some(component) = report.components.first() {
		let component: &Component = component;
		println!("ID：{}", component.id.as_deref().unwrap_or("未声明"));
		println!("版本：{}", component.version.as_deref().unwrap_or("未声明"));
		println!("加载器：{}", component.loader);
		println!("依赖：{}", component.dependencies);
	}
	Ok(())
}

```

## 验证

```sh

cargo check --all-targets --locked

```

`cargo check` 会生成 Go 归档或共享库并检查 Rust 代码，不执行 Rust 最终链接或运行，不能代替目标平台运行验收。
