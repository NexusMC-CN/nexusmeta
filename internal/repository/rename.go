package repository

import (
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// Windows can transiently deny a rename while another handle holds its source
// or destination. Retry only the observed access/sharing errors, with at most
// eight attempts and 635ms of waiting; never remove or copy the destination.
func renameContext(ctx context.Context, old, next string) error {
	for attempt := 0; ; attempt++ {
		if e := ctx.Err(); e != nil {
			return e
		}
		e := os.Rename(old, next)
		if e == nil || attempt == 7 || !transientWindowsRename(e) {
			return e
		}
		timer := time.NewTimer((5 * time.Millisecond) << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func transientWindowsRename(e error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var code syscall.Errno
	return errors.As(e, &code) && (code == 5 || code == 32 || code == 33)
}
