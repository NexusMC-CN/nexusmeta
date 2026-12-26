package resource

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
)

func nbtTestTag(order binary.ByteOrder, kind byte, name string, payload []byte) []byte {
	result := make([]byte, 3+len(name)+len(payload))
	result[0] = kind
	order.PutUint16(result[1:3], uint16(len(name)))
	copy(result[3:], name)
	copy(result[3+len(name):], payload)
	return result
}

func nbtTestCompound(tags ...[]byte) []byte {
	result := []byte{}
	for _, tag := range tags {
		result = append(result, tag...)
	}
	return append(result, 0)
}

func nbtTestRoot(order binary.ByteOrder, tags ...[]byte) []byte {
	return nbtTestTag(order, 10, "", nbtTestCompound(tags...))
}

func nbtTestString(order binary.ByteOrder, value string) []byte {
	result := make([]byte, 2+len(value))
	order.PutUint16(result, uint16(len(value)))
	copy(result[2:], value)
	return result
}

func nbtTestInt(order binary.ByteOrder, value uint32) []byte {
	result := make([]byte, 4)
	order.PutUint32(result, value)
	return result
}

func nbtTestLong(order binary.ByteOrder, value uint64) []byte {
	result := make([]byte, 8)
	order.PutUint64(result, value)
	return result
}

func nbtTestGzip(t *testing.T, payload []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestParseWorldLevelJavaSelectsSafeFields(t *testing.T) {
	order := binary.BigEndian
	data := nbtTestCompound(
		nbtTestTag(order, 8, "LevelName", nbtTestString(order, "Java Map")),
		nbtTestTag(order, 3, "DataVersion", nbtTestInt(order, 3465)),
		nbtTestTag(order, 10, "Version", nbtTestCompound(
			nbtTestTag(order, 8, "Name", nbtTestString(order, "1.20.1")),
		)),
		nbtTestTag(order, 3, "GameType", nbtTestInt(order, 1)),
		nbtTestTag(order, 1, "hardcore", []byte{1}),
		nbtTestTag(order, 4, "LastPlayed", nbtTestLong(order, 1700000000000)),
		nbtTestTag(order, 4, "RandomSeed", nbtTestLong(order, 123456789)),
		nbtTestTag(order, 10, "Player", nbtTestCompound(
			nbtTestTag(order, 8, "Name", nbtTestString(order, "private player")),
		)),
	)
	compressed := nbtTestGzip(t, nbtTestRoot(order, nbtTestTag(order, 10, "Data", data)))
	edition, metadata, err := parseWorldLevel(context.Background(), compressed)
	if err != nil {
		t.Fatal(err)
	}
	if edition != "minecraft-java" {
		t.Fatalf("edition = %q", edition)
	}
	want := map[string]string{
		"level_name": `"Java Map"`, "data_version": "3465", "game_version": `"1.20.1"`,
		"game_mode": "1", "hardcore": "true", "last_played_unix_ms": "1700000000000",
	}
	if len(metadata) != len(want) {
		t.Fatalf("unexpected metadata, possible private-data leak: %v", metadata)
	}
	for key, expected := range want {
		if string(metadata[key]) != expected {
			t.Errorf("%s = %s; want %s", key, metadata[key], expected)
		}
	}
}

func TestParseWorldLevelBedrockLittleEndian(t *testing.T) {
	order := binary.LittleEndian
	root := nbtTestRoot(order,
		nbtTestTag(order, 8, "LevelName", nbtTestString(order, "地图")),
		nbtTestTag(order, 3, "GameType", nbtTestInt(order, 1)),
		nbtTestTag(order, 4, "LastPlayed", nbtTestLong(order, 1700000000)),
		nbtTestTag(order, 11, "UnrelatedArray", append(nbtTestInt(order, 2), append(nbtTestInt(order, 42), nbtTestInt(order, 43)...)...)),
	)
	input := make([]byte, 8+len(root))
	order.PutUint32(input[:4], 8)
	order.PutUint32(input[4:8], uint32(len(root)))
	copy(input[8:], root)
	edition, metadata, err := parseWorldLevel(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if edition != "minecraft-bedrock" || len(metadata) != 3 || string(metadata["level_name"]) != `"地图"` || string(metadata["game_mode"]) != "1" || string(metadata["last_played_unix_ms"]) != "1700000000000" {
		t.Fatalf("edition=%q metadata=%v", edition, metadata)
	}
	for _, value := range metadata {
		if !json.Valid(value) {
			t.Fatalf("invalid JSON field %s", value)
		}
	}
}

func TestParseWorldLevelRejectsMalformedOrUnboundedInput(t *testing.T) {
	order := binary.BigEndian
	valid := nbtTestRoot(order, nbtTestTag(order, 10, "Data", nbtTestCompound(
		nbtTestTag(order, 8, "LevelName", nbtTestString(order, "ok")),
	)))
	tooDeep := nbtTestTag(order, 8, "LevelName", nbtTestString(order, "ok"))
	for i := 0; i < 40; i++ {
		tooDeep = nbtTestTag(order, 10, "Nested", nbtTestCompound(tooDeep))
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"truncated", nbtTestGzip(t, valid[:len(valid)-1])},
		{"missing_data", nbtTestGzip(t, nbtTestRoot(order, nbtTestTag(order, 8, "LevelName", nbtTestString(order, "wrong scope"))))},
		{"deep_nesting", nbtTestGzip(t, nbtTestRoot(order, nbtTestTag(order, 10, "Data", nbtTestCompound(tooDeep))))},
		{"decompression_bomb", nbtTestGzip(t, bytes.Repeat([]byte{0}, (4<<20)+1))},
		{"garbage", []byte("not a level.dat")},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := parseWorldLevel(context.Background(), tt.data)
			if err == nil {
				t.Fatal("malformed world data accepted")
			}
		})
	}
	bedrock := nbtTestRoot(binary.LittleEndian, nbtTestTag(binary.LittleEndian, 8, "LevelName", nbtTestString(binary.LittleEndian, "ok")))
	header := make([]byte, 8+len(bedrock))
	binary.LittleEndian.PutUint32(header[:4], 8)
	binary.LittleEndian.PutUint32(header[4:8], uint32(len(bedrock)+1))
	copy(header[8:], bedrock)
	if _, _, err := parseWorldLevel(context.Background(), header); err == nil {
		t.Fatal("incorrect Bedrock NBT length accepted")
	}
	overflow := nbtTestRoot(binary.LittleEndian, nbtTestTag(binary.LittleEndian, 4, "LastPlayed", nbtTestLong(binary.LittleEndian, 1<<63-1)))
	overflowFile := make([]byte, 8+len(overflow))
	binary.LittleEndian.PutUint32(overflowFile[:4], 8)
	binary.LittleEndian.PutUint32(overflowFile[4:8], uint32(len(overflow)))
	copy(overflowFile[8:], overflow)
	if _, _, err := parseWorldLevel(context.Background(), overflowFile); err == nil {
		t.Fatal("Bedrock seconds overflowed Unix milliseconds")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := parseWorldLevel(ctx, nbtTestGzip(t, valid)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
}

func TestParseWorldLevelRejectsDuplicateMetadata(t *testing.T) {
	order := binary.BigEndian
	data := nbtTestCompound(
		nbtTestTag(order, 8, "LevelName", nbtTestString(order, "one")),
		nbtTestTag(order, 8, "LevelName", nbtTestString(order, "two")),
	)
	_, _, err := parseWorldLevel(context.Background(), nbtTestGzip(t, nbtTestRoot(order, nbtTestTag(order, 10, "Data", data))))
	if err == nil {
		t.Fatal("duplicate LevelName accepted")
	}
}
