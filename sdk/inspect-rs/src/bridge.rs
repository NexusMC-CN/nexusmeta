// This file is also the input to rust2go-cli. Keep the wire surface minimal.
pub mod binding {
	#![allow(warnings)]
	rust2go::r2g_include_binding!();
}

#[rust2go::r2g]
pub trait InspectBridge {
	// Use ordinary CGO callbacks rather than architecture-specific assembly.
	#[cgo_callback]
	fn inspect_bytes(name: &String, bytes: &Vec<u8>, timeout_ms: u32) -> String;
	#[cgo_callback]
	fn inspect_path(path: &String, timeout_ms: u32) -> String;
}
