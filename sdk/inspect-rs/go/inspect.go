package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	nexusmetainspect "github.com/NexusMC-CN/nexusmeta/sdk/inspect-go"
)

type inspector struct{}

func init() {
	InspectBridgeImpl = inspector{}
}

func (inspector) inspect_bytes(name *string, bytes *[]byte, timeoutMS *uint32) string {
	return guarded(func() (nexusmetainspect.Report, error) {
		if name == nil || bytes == nil || timeoutMS == nil || len(*name) == 0 || len(*name) > 1024 || len(*bytes) > 256<<20 || *timeoutMS == 0 {
			return nexusmetainspect.Report{}, nexusmetainspect.ErrInput
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutMS)*time.Millisecond)
		defer cancel()
		return nexusmetainspect.InspectBytes(ctx, *name, *bytes)
	})
}

func (inspector) inspect_path(path *string, timeoutMS *uint32) string {
	return guarded(func() (nexusmetainspect.Report, error) {
		if path == nil || timeoutMS == nil || len(*path) == 0 || len(*path) > 32768 || strings.ContainsRune(*path, 0) || *timeoutMS == 0 {
			return nexusmetainspect.Report{}, nexusmetainspect.ErrInput
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutMS)*time.Millisecond)
		defer cancel()
		return nexusmetainspect.Inspect(ctx, *path)
	})
}

func guarded(call func() (nexusmetainspect.Report, error)) (result string) {
	result = `{"error":"RUNTIME_ERROR"}`
	defer func() {
		if recover() != nil {
			result = `{"error":"RUNTIME_ERROR"}`
		}
	}()
	report, err := call()
	if err != nil {
		code := "RUNTIME_ERROR"
		switch {
		case errors.Is(err, nexusmetainspect.ErrInput):
			code = "INVALID_INPUT"
		case errors.Is(err, nexusmetainspect.ErrLimit):
			code = "LIMIT_EXCEEDED"
		case errors.Is(err, context.Canceled):
			code = "CANCELLED"
		case errors.Is(err, context.DeadlineExceeded):
			code = "TIMEOUT"
		}
		body, _ := json.Marshal(map[string]string{"error": code})
		return string(body)
	}
	body, err := json.Marshal(struct {
		Report nexusmetainspect.Report `json:"report"`
	}{report})
	if err != nil {
		return result
	}
	return string(body)
}
