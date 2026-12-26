/// MSVC does not run Go's GNU .ctors startup entry. Start the static Go
/// runtime once before entering its generated CGO exports.
pub(crate) fn initialize() {
	#[cfg(all(target_os = "windows", target_env = "msvc", any(target_arch = "x86_64", target_arch = "aarch64")))]
	{
		use std::sync::Once;

		extern "C" {
			#[cfg_attr(target_arch = "x86_64", link_name = "_rt0_amd64_windows_lib")]
			#[cfg_attr(target_arch = "aarch64", link_name = "_rt0_arm64_windows_lib")]
			fn start_go_runtime();
		}

		static INITIALIZE: Once = Once::new();
		INITIALIZE.call_once(|| {
			// SAFETY: the pinned Go toolchain's c-archive entry has the Win64
			// C ABI, starts its runtime thread, and must be called only once.
			// Both AMD64 and ARM64 entry points use their platform's C ABI.
			// The generated CGO export waits for that thread to finish init.
			unsafe { start_go_runtime() };
		});
	}
}
