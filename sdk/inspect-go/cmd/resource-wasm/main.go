//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"syscall/js"

	nexusmetainspect "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go"
)

const maxBridgeBytes = 64 << 20

func inspect(_ js.Value, args []js.Value) any {
	if len(args) != 2 || args[0].Type() != js.TypeObject || !args[0].InstanceOf(js.Global().Get("Uint8Array")) || args[1].Type() != js.TypeString {
		return `{"error":"INVALID_INPUT"}`
	}
	n := args[0].Get("byteLength").Int()
	if n > maxBridgeBytes {
		return `{"error":"INPUT_TOO_LARGE"}`
	}
	b := make([]byte, n)
	if js.CopyBytesToGo(b, args[0]) != n {
		return `{"error":"INVALID_INPUT"}`
	}
	report, err := nexusmetainspect.InspectBytes(context.Background(), args[1].String(), b)
	if errors.Is(err, nexusmetainspect.ErrLimit) {
		return `{"error":"INPUT_TOO_LARGE"}`
	}
	if err != nil {
		return `{"error":"INVALID_INPUT"}`
	}
	encoded, err := json.Marshal(struct {
		Report nexusmetainspect.Report `json:"report"`
	}{report})
	if err != nil {
		return `{"error":"RUNTIME_ERROR"}`
	}
	return string(encoded)
}

func main() {
	callback := js.FuncOf(inspect)
	js.Global().Set("nexusmetaInspect", callback)
	select {}
}
