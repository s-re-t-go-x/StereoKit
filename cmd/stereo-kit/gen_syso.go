//go:build ignore

// gen_syso generates cmd/stereo-kit/app.ico and cmd/stereo-kit/resource_windows.syso
// embedding RT_ICON (type=3), RT_GROUP_ICON (type=14, id=1), and RT_MANIFEST (type=24, id=1)
// with lang=1033 for windows/amd64.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"
)

type iconFrame struct {
	size int
	data []byte
}

type rsrcTypeGroup struct {
	typeID  uint32
	entries []rsrcIDEntry
}

type rsrcIDEntry struct {
	id   uint32
	data []byte
}

func main() {
	svgPath := filepath.Join("internal", "ui", "icon.svg")
	manifestPath := filepath.Join("cmd", "stereo-kit", "app.manifest")
	icoPath := filepath.Join("cmd", "stereo-kit", "app.ico")
	sysoPath := filepath.Join("cmd", "stereo-kit", "resource_windows.syso")

	svgBytes, err := os.ReadFile(svgPath)
	if err != nil {
		log.Fatalf("read icon.svg: %v", err)
	}
	svgDoc, err := ui.ParseSVG(svgBytes)
	if err != nil {
		log.Fatalf("parse icon.svg: %v", err)
	}
	if unsup := svgDoc.Unsupported(); len(unsup) > 0 {
		log.Fatalf("icon.svg has unsupported features: %v", unsup)
	}

	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		log.Fatalf("read manifest: %v", err)
	}

	sizes := []int{16, 24, 32, 48, 64, 256}
	frames := make([]iconFrame, 0, len(sizes))
	for _, sz := range sizes {
		img := svgDoc.Image(sz, sz, nil)
		var data []byte
		if sz == 256 {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				log.Fatalf("encode 256px png: %v", err)
			}
			data = buf.Bytes()
		} else {
			data = encodeDIB32(img, sz)
		}
		frames = append(frames, iconFrame{size: sz, data: data})
	}

	if err := os.WriteFile(icoPath, buildICO(frames), 0o644); err != nil {
		log.Fatalf("write app.ico: %v", err)
	}

	iconEntries := make([]rsrcIDEntry, len(frames))
	for i, f := range frames {
		iconEntries[i] = rsrcIDEntry{id: uint32(i + 1), data: f.data}
	}

	groups := []rsrcTypeGroup{
		{typeID: 3, entries: iconEntries},                                              // RT_ICON
		{typeID: 14, entries: []rsrcIDEntry{{id: 1, data: buildGroupIconDir(frames)}}}, // RT_GROUP_ICON
		{typeID: 24, entries: []rsrcIDEntry{{id: 1, data: manifest}}},                  // RT_MANIFEST
	}

	syso := buildCOFFRsrc(groups)
	if err := os.WriteFile(sysoPath, syso, 0o644); err != nil {
		log.Fatalf("write syso: %v", err)
	}
}

func icoDimByte(sz int) uint8 {
	if sz >= 256 {
		return 0
	}
	return uint8(sz)
}

func encodeDIB32(img *image.RGBA, sz int) []byte {
	andRowBytes := ((sz + 31) / 32) * 4
	xorSize := sz * sz * 4
	andSize := andRowBytes * sz
	out := make([]byte, 40+xorSize+andSize)

	// BITMAPINFOHEADER (40 bytes)
	binary.LittleEndian.PutUint32(out[0:], 40)
	binary.LittleEndian.PutUint32(out[4:], uint32(sz))
	binary.LittleEndian.PutUint32(out[8:], uint32(sz*2)) // XOR + AND height
	binary.LittleEndian.PutUint16(out[12:], 1)           // biPlanes
	binary.LittleEndian.PutUint16(out[14:], 32)          // biBitCount
	binary.LittleEndian.PutUint32(out[16:], 0)           // BI_RGB
	binary.LittleEndian.PutUint32(out[20:], uint32(xorSize+andSize))

	// Bottom-up BGRA pixels; un-premultiply image.RGBA RGB channels by alpha.
	pos := 40
	for y := sz - 1; y >= 0; y-- {
		for x := 0; x < sz; x++ {
			c := img.RGBAAt(x, y)
			var r, g, b uint8
			if c.A > 0 {
				a := uint32(c.A)
				half := a / 2
				r = uint8(min(255, (uint32(c.R)*255+half)/a))
				g = uint8(min(255, (uint32(c.G)*255+half)/a))
				b = uint8(min(255, (uint32(c.B)*255+half)/a))
			}
			out[pos+0] = b
			out[pos+1] = g
			out[pos+2] = r
			out[pos+3] = c.A
			pos += 4
		}
	}
	// AND mask remains zeroed (alpha channel provides full transparency).
	return out
}

func buildICO(frames []iconFrame) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Reserved uint16
		Type     uint16
		Count    uint16
	}{0, 1, uint16(len(frames))})

	offset := uint32(6 + len(frames)*16)
	for _, f := range frames {
		dim := icoDimByte(f.size)
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			Width       uint8
			Height      uint8
			ColorCount  uint8
			Reserved    uint8
			Planes      uint16
			BitCount    uint16
			BytesInRes  uint32
			ImageOffset uint32
		}{
			Width:       dim,
			Height:      dim,
			Planes:      1,
			BitCount:    32,
			BytesInRes:  uint32(len(f.data)),
			ImageOffset: offset,
		})
		offset += uint32(len(f.data))
	}
	for _, f := range frames {
		buf.Write(f.data)
	}
	return buf.Bytes()
}

func buildGroupIconDir(frames []iconFrame) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Reserved uint16
		Type     uint16
		Count    uint16
	}{0, 1, uint16(len(frames))})

	for i, f := range frames {
		dim := icoDimByte(f.size)
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			Width      uint8
			Height     uint8
			ColorCount uint8
			Reserved   uint8
			Planes     uint16
			BitCount   uint16
			BytesInRes uint32
			ID         uint16
		}{
			Width:      dim,
			Height:     dim,
			Planes:     1,
			BitCount:   32,
			BytesInRes: uint32(len(f.data)),
			ID:         uint16(i + 1),
		})
	}
	return buf.Bytes()
}

func buildCOFFRsrc(groups []rsrcTypeGroup) []byte {
	const (
		langENUS           = 1033
		dirHeaderSize      = 16
		dirEntrySize       = 8
		dataEntrySize      = 16
		coffHeaderSize     = 20
		sectionHeaderSize  = 40
		relocSize          = 10
		imageFileAMD64     = 0x8664
		scnInitializedData = 0x40000040
		relAMD64Addr32NB   = 0x0003
		symClassStatic     = 3
	)

	// PE .rsrc binary search requires integer IDs in strictly ascending order.
	sortedGroups := slices.Clone(groups)
	slices.SortFunc(sortedGroups, func(a, b rsrcTypeGroup) int {
		return int(a.typeID) - int(b.typeID)
	})
	totalItems := 0
	for i := range sortedGroups {
		sortedGroups[i].entries = slices.Clone(sortedGroups[i].entries)
		slices.SortFunc(sortedGroups[i].entries, func(a, b rsrcIDEntry) int {
			return int(a.id) - int(b.id)
		})
		totalItems += len(sortedGroups[i].entries)
	}

	rootSize := dirHeaderSize + len(sortedGroups)*dirEntrySize
	typeDirsOffset := rootSize
	typeDirsSize := 0
	for _, g := range sortedGroups {
		typeDirsSize += dirHeaderSize + len(g.entries)*dirEntrySize
	}
	langDirsOffset := typeDirsOffset + typeDirsSize
	langDirsSize := totalItems * (dirHeaderSize + dirEntrySize)
	dataEntriesOffset := langDirsOffset + langDirsSize
	dataEntriesSize := totalItems * dataEntrySize
	payloadOffset := dataEntriesOffset + dataEntriesSize

	totalPayload := 0
	for _, g := range sortedGroups {
		for _, e := range g.entries {
			totalPayload += (len(e.data) + 3) &^ 3
		}
	}

	rsrc := make([]byte, payloadOffset+totalPayload)
	writeDir := func(off int, idEntries int) {
		binary.LittleEndian.PutUint16(rsrc[off+14:], uint16(idEntries))
	}
	writeEntry := func(off int, id uint32, target uint32, isDir bool) {
		binary.LittleEndian.PutUint32(rsrc[off:], id)
		if isDir {
			target |= 0x80000000
		}
		binary.LittleEndian.PutUint32(rsrc[off+4:], target)
	}

	// Level 1: Root directory (type IDs)
	writeDir(0, len(sortedGroups))
	curTypeDir := typeDirsOffset
	curLangDir := langDirsOffset
	curDataEntry := dataEntriesOffset
	curPayload := payloadOffset
	relocOffsets := make([]uint32, 0, totalItems)

	for gi, g := range sortedGroups {
		writeEntry(dirHeaderSize+gi*dirEntrySize, g.typeID, uint32(curTypeDir), true)
		writeDir(curTypeDir, len(g.entries))
		for ei, e := range g.entries {
			writeEntry(curTypeDir+dirHeaderSize+ei*dirEntrySize, e.id, uint32(curLangDir), true)
			writeDir(curLangDir, 1)
			writeEntry(curLangDir+dirHeaderSize, langENUS, uint32(curDataEntry), false)

			// Inline addend curPayload is resolved relative to .rsrc section symbol via ADDR32NB relocation.
			binary.LittleEndian.PutUint32(rsrc[curDataEntry:], uint32(curPayload))
			binary.LittleEndian.PutUint32(rsrc[curDataEntry+4:], uint32(len(e.data)))
			relocOffsets = append(relocOffsets, uint32(curDataEntry))

			copy(rsrc[curPayload:], e.data)
			curLangDir += dirHeaderSize + dirEntrySize
			curDataEntry += dataEntrySize
			curPayload += (len(e.data) + 3) &^ 3
		}
		curTypeDir += dirHeaderSize + len(g.entries)*dirEntrySize
	}

	rawPtr := uint32(coffHeaderSize + sectionHeaderSize)
	relocPtr := rawPtr + uint32(len(rsrc))
	symPtr := relocPtr + uint32(len(relocOffsets)*relocSize)

	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Machine              uint16
		NumberOfSections     uint16
		TimeDateStamp        uint32
		PointerToSymbolTable uint32
		NumberOfSymbols      uint32
		SizeOfOptionalHeader uint16
		Characteristics      uint16
	}{
		Machine:              imageFileAMD64,
		NumberOfSections:     1,
		PointerToSymbolTable: symPtr,
		NumberOfSymbols:      1,
	})

	var secName [8]byte
	copy(secName[:], ".rsrc")
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Name                 [8]byte
		VirtualSize          uint32
		VirtualAddress       uint32
		SizeOfRawData        uint32
		PointerToRawData     uint32
		PointerToRelocations uint32
		PointerToLinenumbers uint32
		NumberOfRelocations  uint16
		NumberOfLinenumbers  uint16
		Characteristics      uint32
	}{
		Name:                 secName,
		SizeOfRawData:        uint32(len(rsrc)),
		PointerToRawData:     rawPtr,
		PointerToRelocations: relocPtr,
		NumberOfRelocations:  uint16(len(relocOffsets)),
		Characteristics:      scnInitializedData,
	})

	buf.Write(rsrc)

	for _, off := range relocOffsets {
		_ = binary.Write(&buf, binary.LittleEndian, struct {
			VirtualAddress   uint32
			SymbolTableIndex uint32
			Type             uint16
		}{
			VirtualAddress:   off,
			SymbolTableIndex: 0,
			Type:             relAMD64Addr32NB,
		})
	}

	var symName [8]byte
	copy(symName[:], ".rsrc")
	_ = binary.Write(&buf, binary.LittleEndian, struct {
		Name               [8]byte
		Value              uint32
		SectionNumber      int16
		Type               uint16
		StorageClass       uint8
		NumberOfAuxSymbols uint8
	}{
		Name:          symName,
		Value:         0,
		SectionNumber: 1,
		StorageClass:  symClassStatic,
	})

	_ = binary.Write(&buf, binary.LittleEndian, uint32(4))
	return buf.Bytes()
}
