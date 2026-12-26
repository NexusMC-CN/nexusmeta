package repository

import (
	"context"
	"io"
)

// A fixed-size read boundary prevents a growing file from bypassing its stat budget
// and checks request cancellation between every local read.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	if len(p) > 32<<10 {
		p = p[:32<<10]
	}
	return r.reader.Read(p)
}
func readBounded(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(contextReader{ctx, r}, limit+1))
	if e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, errLimits
	}
	return b, nil
}
