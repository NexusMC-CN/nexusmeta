package main

import (
	"runtime"
	"unsafe"
)

// nexusmetaWithPinnedString protects the backing bytes referenced by the
// generated C.StringRef for the entire synchronous Rust callback.
// KeepAlive alone preserves reachability; it does not satisfy CGO pinning rules.
func nexusmetaWithPinnedString(response string, callback func()) {
	var pin runtime.Pinner
	if len(response) > 0 {
		pin.Pin(unsafe.StringData(response))
	}
	defer pin.Unpin()
	// The generated resp_ref descriptor is passed directly to C by cgocall and
	// is implicitly pinned for that call. Its referenced Go string bytes need
	// the explicit pin above. The generated KeepAlive calls remain unchanged.
	// slot points to this invocation's Rust stack Option<String>, not Go memory;
	// the Rust callback copies the string before returning and does not retain
	// resp_ref or its backing pointer. None of these slots is shared globally.
	callback()
	runtime.KeepAlive(response)
}
