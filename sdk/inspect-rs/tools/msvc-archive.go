// Command msvc-archive normalizes Go's AMD64 COFF archive for the MSVC linker.
// It retains unwind information and all archive offsets; only record order,
// and matching relocation offsets are changed.
package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fail(fmt.Errorf("usage: msvc-archive <Go archive>"))
	}
	archive, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail(err)
	}
	if !bytes.HasPrefix(archive, []byte("!<arch>\n")) {
		fail(fmt.Errorf("not an ar archive"))
	}
	found := false
	for offset := 8; offset < len(archive); {
		if len(archive)-offset < 60 || string(archive[offset+58:offset+60]) != "`\n" {
			fail(fmt.Errorf("invalid archive member header"))
		}
		size, err := strconv.Atoi(strings.TrimSpace(string(archive[offset+48 : offset+58])))
		if err != nil || size < 0 || size > len(archive)-offset-60 {
			fail(fmt.Errorf("invalid archive member size"))
		}
		name := strings.TrimSuffix(strings.TrimSpace(string(archive[offset:offset+16])), "/")
		if name == "go.o" {
			if found {
				fail(fmt.Errorf("multiple go.o archive members"))
			}
			if err := normalize(archive[offset+60 : offset+60+size]); err != nil {
				fail(err)
			}
			found = true
		}
		offset += 60 + size + size%2
	}
	if !found {
		fail(fmt.Errorf("go.o archive member not found"))
	}
	if err := os.WriteFile(os.Args[1], archive, 0o600); err != nil {
		fail(err)
	}
}

type entry struct {
	index int
	start uint64
}

func normalize(body []byte) error {
	file, err := pe.NewFile(bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer file.Close()
	if file.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || (file.SizeOfOptionalHeader != 0 && file.SizeOfOptionalHeader != 240) {
		return fmt.Errorf("expected an AMD64 COFF object")
	}
	pdata := file.Section(".pdata")
	if pdata == nil {
		return fmt.Errorf("unexpected Go unwind layout")
	}
	if pdata.Size%12 != 0 || len(pdata.Relocs) != int(pdata.Size/4) {
		return fmt.Errorf("unexpected .pdata relocation layout")
	}
	dataEnd := uint64(pdata.Offset) + uint64(pdata.Size)
	relocEnd := uint64(pdata.PointerToRelocations) + uint64(len(pdata.Relocs))*10
	if dataEnd > uint64(len(body)) || relocEnd > uint64(len(body)) {
		return fmt.Errorf("COFF section exceeds member size")
	}
	data := bytes.Clone(body[pdata.Offset:dataEnd])
	relocations := bytes.Clone(body[pdata.PointerToRelocations:relocEnd])
	byOffset := make(map[uint32]int, len(pdata.Relocs))
	for index, relocation := range pdata.Relocs {
		const imageRelAMD64Addr32NB = 0x0003
		if relocation.Type != imageRelAMD64Addr32NB || relocation.VirtualAddress%4 != 0 || relocation.VirtualAddress >= pdata.Size {
			return fmt.Errorf("unsupported .pdata relocation")
		}
		if _, exists := byOffset[relocation.VirtualAddress]; exists {
			return fmt.Errorf("duplicate .pdata relocation")
		}
		byOffset[relocation.VirtualAddress] = index
	}
	entries := make([]entry, pdata.Size/12)
	var textSection int16
	for index := range entries {
		relocation := pdata.Relocs[byOffset[uint32(index*12)]]
		if int(relocation.SymbolTableIndex) >= len(file.COFFSymbols) {
			return fmt.Errorf("invalid COFF symbol index")
		}
		symbol := file.COFFSymbols[relocation.SymbolTableIndex]
		if index == 0 {
			textSection = symbol.SectionNumber
		}
		if symbol.SectionNumber <= 0 || symbol.SectionNumber != textSection {
			return fmt.Errorf(".pdata entries reference different text sections")
		}
		entries[index] = entry{index, uint64(symbol.Value) + uint64(binary.LittleEndian.Uint32(data[index*12:]))}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].start < entries[j].start })
	for destination, item := range entries {
		copy(body[int(pdata.Offset)+destination*12:], data[item.index*12:item.index*12+12])
		for field := 0; field < 3; field++ {
			oldRelocation := byOffset[uint32(item.index*12+field*4)]
			newOffset := int(pdata.PointerToRelocations) + (destination*3+field)*10
			copy(body[newOffset:newOffset+10], relocations[oldRelocation*10:oldRelocation*10+10])
			binary.LittleEndian.PutUint32(body[newOffset:newOffset+4], uint32(destination*12+field*4))
		}
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "MSVC Go archive normalization:", err)
	os.Exit(1)
}
