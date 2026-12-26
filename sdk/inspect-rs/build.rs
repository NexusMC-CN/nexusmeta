use std::{
	env,
	ffi::OsString,
	fs,
	path::{Path, PathBuf},
	process::{Command, ExitStatus},
};

use rust2go_cli::Args;

fn main() {
	let root: PathBuf = PathBuf::from(env::var_os("CARGO_MANIFEST_DIR").expect("crate directory"));
	let out: PathBuf = PathBuf::from(env::var_os("OUT_DIR").expect("build output directory"));
	let target: String = env::var("TARGET").expect("Rust target");
	let host: String = env::var("HOST").expect("Rust host");
	let os: String = env::var("CARGO_CFG_TARGET_OS").expect("target OS");
	let arch: String = env::var("CARGO_CFG_TARGET_ARCH").expect("target architecture");
	let endian: String = env::var("CARGO_CFG_TARGET_ENDIAN").expect("target endianness");
	let goos: &str = match os.as_str() {
		"windows" => "windows",
		"macos" => "darwin",
		"linux" => "linux",
		"android" => "android",
		_ => panic!("unsupported target {target}; this crate does not include Wasm bindings"),
	};
	let goarch: &str = match arch.as_str() {
		"x86" => "386",
		"x86_64" => "amd64",
		"arm" => "arm",
		"aarch64" => "arm64",
		"riscv64" => "riscv64",
		"loongarch64" => "loong64",
		"s390x" => "s390x",
		"powerpc64" if endian == "little" => "ppc64le",
		_ => panic!("unsupported architecture for the Go bridge: {target}"),
	};
	let supported: bool = match os.as_str() {
		"windows" => matches!(goarch, "386" | "amd64" | "arm64"),
		"macos" => matches!(goarch, "amd64" | "arm64"),
		"android" => matches!(goarch, "386" | "amd64" | "arm" | "arm64"),
		"linux" => true,
		_ => false,
	};
	assert!(supported, "unsupported OS/CPU combination: {target}");
	if os == "windows" && target.ends_with("-msvc") {
		assert!(matches!(arch.as_str(), "x86_64" | "aarch64"), "Windows MSVC supports x86_64 and ARM64; x86 requires a separate startup adapter");
	}
	if arch == "arm" {
		assert!(target.starts_with("armv7"), "only ARMv7 is configured: {target}");
	}

	for key in ["NEXUSMETA_INSPECT_GO", "NEXUSMETA_GO_CC", "NEXUSMETA_GO_SHARED_OUT", "CC", "TARGET_CC", "LIBCLANG_PATH", "BINDGEN_EXTRA_CLANG_ARGS", "GO", "GOCACHE", "GOMODCACHE", "GOPROXY"] {
		println!("cargo:rerun-if-env-changed={key}");
	}
	println!("cargo:rerun-if-changed=src/bridge.rs");
	println!("cargo:rerun-if-changed=go");
	println!("cargo:rerun-if-changed=tools/msvc-archive.go");
	let parser: PathBuf = env::var_os("NEXUSMETA_INSPECT_GO")
		.map(PathBuf::from)
		.unwrap_or_else(|| root.join("../inspect-go"))
		.canonicalize()
		.expect("locate sdk/inspect-go, or set NEXUSMETA_INSPECT_GO");
	for entry in ["go.mod", "go.sum", "inspect.go", "input", "resource"] {
		println!("cargo:rerun-if-changed={}", parser.join(entry).display());
	}
	let parser_text: String = parser.to_str().expect("Go module path must be UTF-8").trim_start_matches(r"\\?\").replace('\\', "/");
	let go_dir: PathBuf = out.join("go");
	fs::create_dir_all(&go_dir).expect("create Go build directory");
	let module: String = fs::read_to_string(root.join("go/go.mod")).expect("read bridge go.mod");
	let module: String = module.replace("../../inspect-go", &format!("\"{parser_text}\""));
	fs::write(go_dir.join("go.mod"), module).expect("write Go build module");
	fs::copy(root.join("go/go.sum"), go_dir.join("go.sum")).expect("read bridge go.sum");
	fs::copy(root.join("go/inspect.go"), go_dir.join("inspect.go")).expect("copy Go adapter");
	fs::copy(root.join("go/callback.go"), go_dir.join("callback.go")).expect("copy pinned callback helper");
	let generation: Args = Args {
		src: root.join("src/bridge.rs").to_str().expect("UTF-8 source path").to_owned(),
		dst: go_dir.join("gen.go").to_str().expect("UTF-8 output path").to_owned(),
		..Args::default()
	};
	rust2go_cli::generate(&generation);
	let go: OsString = env::var_os("GO").unwrap_or_else(|| OsString::from("go"));
	let generated_path: PathBuf = go_dir.join("gen.go");
	pin_generated_callbacks(&generated_path);

	let cc_target: String = format!("CC_{}", target.replace('-', "_"));
	println!("cargo:rerun-if-env-changed={cc_target}");
	let compiler: Option<OsString> = env::var_os("NEXUSMETA_GO_CC")
		.or_else(|| env::var_os(&cc_target))
		.or_else(|| env::var_os("TARGET_CC"))
		.or_else(|| env::var_os("CC"))
		.or_else(|| (os == "windows" && arch == "aarch64").then(|| OsString::from("aarch64-w64-mingw32-clang")));
	assert!(host == target || compiler.is_some(), "cross-compiling {host} -> {target} requires NEXUSMETA_GO_CC or {cc_target}; configure the Rust linker separately");
	let dynamic: bool = os == "android";
	let filename: &str = if dynamic { "libnexusmeta_go.so" } else if os == "windows" { "nexusmeta_go.lib" } else { "libnexusmeta_go.a" };
	let library: PathBuf = out.join(filename);
	let mut command: Command = Command::new(&go);
	command.current_dir(&go_dir)
		.env("GOOS", goos).env("GOARCH", goarch).env("CGO_ENABLED", "1")
		.arg("build").arg("-mod=readonly").arg("-trimpath")
		.arg(if dynamic { "-buildmode=c-shared" } else { "-buildmode=c-archive" })
		.arg("-o").arg(&library).arg(".");
	if goarch == "arm" {
		command.env("GOARM", "7");
	}
	if let Some(compiler) = compiler {
		command.env("CC", compiler);
	}
	let status: ExitStatus = command.status().expect("start Go compiler");
	assert!(status.success(), "Go bridge compilation failed for {target}");
	if target == "x86_64-pc-windows-msvc" {
		// Go 1.25 emits Go SEH .pdata only for AMD64. Keep its record
		// normalization architecture-specific; ARM64 C unwind data is emitted
		// by the C compiler and must not be rewritten as AMD64 records.
		let status: ExitStatus = Command::new(&go)
			.current_dir(&go_dir)
			.env_remove("GOOS").env_remove("GOARCH").env_remove("GOARM")
			.env("CGO_ENABLED", "0")
			.arg("run").arg(root.join("tools/msvc-archive.go")).arg(&library)
			.status().expect("start MSVC archive normalization");
		assert!(status.success(), "MSVC archive normalization failed");
	}
	let header: PathBuf = library.with_extension("h");
	let bindings: bindgen::Bindings = bindgen::Builder::default()
		.header(header.to_str().expect("UTF-8 header path"))
		.clang_arg(format!("--target={target}"))
		// The main header is an output of this build, not an input. Watching
		// it creates a rebuild loop whenever Go rewrites it. Included system
		// headers and bindgen environment variables are still tracked.
		.parse_callbacks(Box::new(bindgen::CargoCallbacks::new().rerun_on_header_files(false)))
		.layout_tests(false)
		.generate().expect("generate rust2go bindings; configure LIBCLANG_PATH and target Clang arguments if needed");
	bindings.write_to_file(out.join("_go_bindings.rs")).expect("write generated bindings");
	println!("cargo:rustc-link-search=native={}", out.display());
	println!("cargo:rustc-link-lib={}={}", if dynamic { "dylib" } else { "static" }, "nexusmeta_go");
	if dynamic {
		println!("cargo:warning=Package {} with the Android application for this ABI", library.display());
		if let Some(directory) = env::var_os("NEXUSMETA_GO_SHARED_OUT") {
			let directory: PathBuf = PathBuf::from(directory);
			fs::create_dir_all(&directory).expect("create shared library export directory");
			fs::copy(&library, directory.join(filename)).expect("export Android shared library");
		}
	}
	if os == "linux" {
		for name in ["pthread", "dl", "m", "resolv"] {
			println!("cargo:rustc-link-lib={name}");
		}
	} else if os == "windows" {
		for name in ["ws2_32", "winmm", "ntdll", "bcrypt", "userenv"] {
			println!("cargo:rustc-link-lib={name}");
		}
		if target.ends_with("-msvc") {
			// MinGW-built Go/cgo objects reference out-of-line stdio symbols.
			// Modern MSVC headers inline these; the compatibility library supplies them.
			println!("cargo:rustc-link-lib=legacy_stdio_definitions");
		}
	}
}

/// The generator version is pinned. Refuse an unexpected callback count rather
/// than silently building without the required Go backing-memory protection.
fn pin_generated_callbacks(generated_path: &Path) {
	let generated: String = fs::read_to_string(generated_path).expect("read generated Go glue");
	let callback: &str = "cgocall.CallFuncG0P2(unsafe.Pointer(cb), unsafe.Pointer(&resp_ref), unsafe.Pointer(slot))";
	assert_eq!(generated.matches(callback).count(), 2, "rust2go generator changed; review synchronous string callback pinning");
	// The Go helper pins response bytes until the synchronous Rust callback has
	// copied them. resp_ref is implicitly pinned while passed directly to C;
	// slot points to per-call Rust memory and is not managed by the Go GC.
	let pinned: String = format!("nexusmetaWithPinnedString(resp, func() {{\n\t{callback}\n}})");
	let patched: String = generated.replace(callback, &pinned);
	fs::write(generated_path, patched).expect("write pinned Go callbacks");
}
