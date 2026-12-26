package resource

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"unicode/utf8"
)

const (
	maxWorldInputBytes = 2 << 20
	maxWorldNBTBytes   = 4 << 20
	maxWorldNBTDepth   = 32
	maxWorldNBTItems   = 100000
	maxWorldFieldBytes = 4096
)

type worldScope byte

const (
	worldSkip worldScope = iota
	worldJavaRoot
	worldData
	worldVersion
	worldBedrockRoot
)

type worldNBTReader struct {
	ctx   context.Context
	data  []byte
	off   int
	order binary.ByteOrder
	items int
	seen  map[string]bool
}

type worldContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r worldContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// parseWorldLevel reads only selected public world metadata. NBT may contain
// player information and seeds, so the full document is never returned.
func parseWorldLevel(ctx context.Context, b []byte) (string, map[string]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if len(b) > maxWorldInputBytes {
		return "", nil, ErrLimit
	}
	var edition string
	var order binary.ByteOrder
	var scope worldScope
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return "", nil, errDescriptor
		}
		decoded, err := io.ReadAll(io.LimitReader(worldContextReader{ctx: ctx, r: zr}, maxWorldNBTBytes+1))
		zr.Close()
		if err != nil {
			if ctx.Err() != nil {
				return "", nil, ctx.Err()
			}
			return "", nil, errDescriptor
		}
		if len(decoded) > maxWorldNBTBytes {
			return "", nil, ErrLimit
		}
		b = decoded
		edition, order, scope = "minecraft-java", binary.BigEndian, worldJavaRoot
	} else {
		if len(b) < 8 || binary.LittleEndian.Uint32(b[:4]) == 0 || uint64(binary.LittleEndian.Uint32(b[4:8])) != uint64(len(b)-8) {
			return "", nil, errDescriptor
		}
		b = b[8:]
		edition, order, scope = "minecraft-bedrock", binary.LittleEndian, worldBedrockRoot
	}
	r := worldNBTReader{ctx: ctx, data: b, order: order, seen: map[string]bool{}}
	kind, err := r.byte()
	if err != nil || kind != 10 {
		return "", nil, errDescriptor
	}
	if _, err = r.nbtString(maxWorldFieldBytes); err != nil {
		return "", nil, err
	}
	metadata := map[string]json.RawMessage{}
	if err = r.compound(scope, 0, metadata); err != nil {
		return "", nil, err
	}
	if edition == "minecraft-java" && !r.seen["Data"] {
		return "", nil, errDescriptor
	}
	if r.off != len(b) {
		return "", nil, errDescriptor
	}
	return edition, metadata, nil
}

func (r *worldNBTReader) take(n int) ([]byte, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	if n < 0 || n > len(r.data)-r.off {
		return nil, errDescriptor
	}
	b := r.data[r.off : r.off+n]
	r.off += n
	return b, nil
}

func (r *worldNBTReader) byte() (byte, error) {
	b, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *worldNBTReader) nbtString(limit int) (string, error) {
	b, err := r.take(2)
	if err != nil {
		return "", err
	}
	n := int(r.order.Uint16(b))
	if n > limit {
		return "", ErrLimit
	}
	b, err = r.take(n)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", errDescriptor
	}
	return string(b), nil
}

func (r *worldNBTReader) count() error {
	r.items++
	if r.items > maxWorldNBTItems {
		return ErrLimit
	}
	return r.ctx.Err()
}

func (r *worldNBTReader) compound(scope worldScope, depth int, metadata map[string]json.RawMessage) error {
	if depth > maxWorldNBTDepth {
		return ErrLimit
	}
	var seen map[string]bool
	if scope != worldSkip {
		seen = map[string]bool{}
	}
	for {
		kind, err := r.byte()
		if err != nil {
			return err
		}
		if kind == 0 {
			return nil
		}
		if err := r.count(); err != nil {
			return err
		}
		name, err := r.nbtString(maxWorldFieldBytes)
		if err != nil {
			return err
		}
		if seen != nil {
			if seen[name] {
				return errDescriptor
			}
			seen[name] = true
		}
		if scope == worldJavaRoot && name == "Data" {
			if kind != 10 {
				return errDescriptor
			}
			r.seen["Data"] = true
			if err := r.compound(worldData, depth+1, metadata); err != nil {
				return err
			}
			continue
		}
		if scope == worldData && name == "Version" {
			if kind != 10 {
				return errDescriptor
			}
			if err := r.compound(worldVersion, depth+1, metadata); err != nil {
				return err
			}
			continue
		}
		if key := worldFieldKey(scope, name); key != "" {
			value, err := r.field(kind, key)
			if err != nil {
				return err
			}
			if key == "last_played_unix_ms" && scope == worldBedrockRoot {
				seconds := value.(int64)
				if seconds > (1<<63-1)/1000 || seconds < (-1<<63)/1000 {
					return errDescriptor
				}
				value = seconds * 1000
			}
			metadata[key] = raw(value)
			continue
		}
		if err := r.skip(kind, depth+1); err != nil {
			return err
		}
	}
}

func worldFieldKey(scope worldScope, name string) string {
	if scope == worldVersion && name == "Name" {
		return "game_version"
	}
	if scope != worldData && scope != worldBedrockRoot {
		return ""
	}
	switch name {
	case "LevelName":
		return "level_name"
	case "DataVersion":
		return "data_version"
	case "GameType":
		return "game_mode"
	case "hardcore":
		return "hardcore"
	case "LastPlayed":
		return "last_played_unix_ms"
	}
	return ""
}

func (r *worldNBTReader) field(kind byte, key string) (any, error) {
	switch key {
	case "level_name", "game_version":
		if kind != 8 {
			return nil, errDescriptor
		}
		return r.nbtString(maxWorldFieldBytes)
	case "data_version", "game_mode":
		if kind != 3 {
			return nil, errDescriptor
		}
		b, err := r.take(4)
		if err != nil {
			return nil, err
		}
		return int32(r.order.Uint32(b)), nil
	case "last_played_unix_ms":
		if kind != 4 {
			return nil, errDescriptor
		}
		b, err := r.take(8)
		if err != nil {
			return nil, err
		}
		return int64(r.order.Uint64(b)), nil
	case "hardcore":
		if kind != 1 {
			return nil, errDescriptor
		}
		b, err := r.byte()
		if err != nil {
			return nil, err
		}
		if b > 1 {
			return nil, errDescriptor
		}
		return b == 1, nil
	}
	return nil, errDescriptor
}

func (r *worldNBTReader) length() (int, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	n := int32(r.order.Uint32(b))
	if n < 0 {
		return 0, errDescriptor
	}
	if n > maxWorldNBTItems {
		return 0, ErrLimit
	}
	return int(n), nil
}

func (r *worldNBTReader) skip(kind byte, depth int) error {
	if depth > maxWorldNBTDepth {
		return ErrLimit
	}
	switch kind {
	case 1:
		_, err := r.take(1)
		return err
	case 2:
		_, err := r.take(2)
		return err
	case 3, 5:
		_, err := r.take(4)
		return err
	case 4, 6:
		_, err := r.take(8)
		return err
	case 7, 11, 12:
		n, err := r.length()
		if err != nil {
			return err
		}
		width := 1
		if kind == 11 {
			width = 4
		} else if kind == 12 {
			width = 8
		}
		_, err = r.take(n * width)
		return err
	case 8:
		b, err := r.take(2)
		if err != nil {
			return err
		}
		_, err = r.take(int(r.order.Uint16(b)))
		return err
	case 9:
		element, err := r.byte()
		if err != nil {
			return err
		}
		n, err := r.length()
		if err != nil {
			return err
		}
		if element == 0 && n != 0 || element > 12 {
			return errDescriptor
		}
		for i := 0; i < n; i++ {
			if err := r.count(); err != nil {
				return err
			}
			if err := r.skip(element, depth+1); err != nil {
				return err
			}
		}
		return nil
	case 10:
		return r.compound(worldSkip, depth, nil)
	}
	return errDescriptor
}
