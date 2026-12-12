package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"

	"github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"
	"github.com/diskfs/go-diskfs/partition/mbr"
)

const (
	isoSectorSize  = 2048
	systemAreaSize = 16 * isoSectorSize
)

var le = binary.LittleEndian
var be = binary.BigEndian

// bootInfo holds what is needed to make a rebuilt ISO boot like its source.
type bootInfo struct {
	entries []bootEntry
	catalog string // empty when the source hides its boot catalog
	sysArea []byte // the source's first 32 KiB: MBR/GPT/APM of a hybrid ISO
}

type bootEntry struct {
	platform  iso9660.Platform
	emulation iso9660.Emulation
	segment   uint16
	sysType   byte
	loadSize  uint16
	lba       uint32
	path      string // relative to the ISO root, no leading slash
	size      int64
	bootTable bool
}

// imgExtent is where a file lives inside an ISO, in 2048-byte sectors.
type imgExtent struct {
	lba  uint32
	size int64
}

// readBoot returns nil, nil when the ISO at isoPath is not bootable.
func readBoot(isoPath string) (*bootInfo, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	catLBA, ok, err := findBootRecord(f)
	if err != nil || !ok {
		return nil, err
	}
	cat := make([]byte, isoSectorSize)
	if _, err := f.ReadAt(cat, int64(catLBA)*isoSectorSize); err != nil {
		return nil, fmt.Errorf("read boot catalog: %w", err)
	}
	b := &bootInfo{}
	if b.entries, err = parseCatalog(cat); err != nil {
		return nil, err
	}

	files, err := fileExtents(f)
	if err != nil {
		return nil, err
	}
	byLBA := map[uint32]string{}
	for p, e := range files {
		byLBA[e.lba] = p
	}
	b.catalog = byLBA[catLBA]
	for i := range b.entries {
		e := &b.entries[i]
		if e.path = byLBA[e.lba]; e.path == "" {
			return nil, fmt.Errorf("boot image at sector %d is not a file in the ISO, can't preserve it", e.lba)
		}
		e.size = files[e.path].size
		if e.emulation == iso9660.NoEmulation && e.platform != iso9660.EFI {
			var v [4]byte
			if _, err := f.ReadAt(v[:], int64(e.lba)*isoSectorSize+8); err == nil && le.Uint32(v[:]) == 16 {
				e.bootTable = true
			}
		}
	}

	sys := make([]byte, systemAreaSize)
	if _, err := f.ReadAt(sys, 0); err != nil {
		return nil, fmt.Errorf("read system area: %w", err)
	}
	if !bytes.Equal(sys, make([]byte, systemAreaSize)) {
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		same := map[uint32]imgExtent{}
		for _, e := range b.entries {
			same[e.lba] = imgExtent{e.lba, e.size}
		}
		// Dry run against the source: fails early if a partition points at something we can't follow.
		if _, _, err := remapSystemArea(sys, same, uint64(st.Size()/512)); err != nil {
			return nil, err
		}
		b.sysArea = sys
	}
	return b, nil
}

func (b *bootInfo) elTorito() *iso9660.ElTorito {
	if b == nil {
		return nil
	}
	et := &iso9660.ElTorito{HideBootCatalog: b.catalog == ""}
	if b.catalog != "" {
		et.BootCatalog = "/" + b.catalog
	}
	for _, e := range b.entries {
		ent := &iso9660.ElToritoEntry{
			Platform:    e.platform,
			Emulation:   e.emulation,
			BootFile:    "/" + e.path,
			LoadSegment: e.segment,
			BootTable:   e.bootTable,
			SystemType:  mbr.Type(e.sysType),
		}
		// EFI load size follows the (possibly edited) image size; BIOS loaders want the original count.
		if e.platform != iso9660.EFI {
			ent.SetLoadSize(e.loadSize)
		}
		et.Entries = append(et.Entries, ent)
	}
	return et
}

// patch runs on the finished, truncated output ISO.
func (b *bootInfo) patch(outPath string) error {
	if b == nil {
		return nil
	}
	f, err := os.OpenFile(outPath, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := bootRecordToSector17(f); err != nil {
		return err
	}
	if b.sysArea == nil {
		return nil
	}

	// Find the images through the new catalog: go-diskfs can't always read back its own directory tree.
	catLBA, ok, err := findBootRecord(f)
	if err != nil || !ok {
		return fmt.Errorf("no El Torito boot record in the new ISO: %v", err)
	}
	cat := make([]byte, isoSectorSize)
	if _, err := f.ReadAt(cat, int64(catLBA)*isoSectorSize); err != nil {
		return err
	}
	now, err := parseCatalog(cat)
	if err != nil {
		return err
	}
	if len(now) != len(b.entries) {
		return fmt.Errorf("new boot catalog has %d entries, expected %d", len(now), len(b.entries))
	}
	moved := map[uint32]imgExtent{}
	for i, e := range b.entries {
		size := e.size
		// shortcut: an edited BIOS image, or an EFI image over 32 MiB, keeps its old partition size; read the directory tree once go-diskfs can.
		if now[i].platform == iso9660.EFI && now[i].loadSize > 0 {
			size = int64(now[i].loadSize) * 512
		}
		moved[e.lba] = imgExtent{now[i].lba, size}
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	head, tail, err := remapSystemArea(b.sysArea, moved, uint64(st.Size()/512))
	if err != nil {
		return err
	}
	if _, err := f.WriteAt(head, 0); err != nil {
		return err
	}
	if _, err := f.WriteAt(tail, st.Size()); err != nil {
		return err
	}
	return f.Sync()
}

// findBootRecord scans the volume descriptors for the El Torito boot record.
func findBootRecord(r io.ReaderAt) (catLBA uint32, ok bool, err error) {
	vd := make([]byte, isoSectorSize)
	for s := int64(16); s < 64; s++ {
		if _, err := r.ReadAt(vd, s*isoSectorSize); err != nil {
			return 0, false, fmt.Errorf("read volume descriptor %d: %w", s, err)
		}
		if string(vd[1:6]) != "CD001" || vd[0] == 255 {
			return 0, false, nil
		}
		if vd[0] == 0 && bytes.HasPrefix(vd[7:39], []byte("EL TORITO SPECIFICATION")) {
			return le.Uint32(vd[0x47:]), true, nil
		}
	}
	return 0, false, nil
}

// bootRecordToSector17 swaps the El Torito boot record into sector 17: BIOS firmware only looks there,
// but go-diskfs writes it after the Joliet descriptor.
func bootRecordToSector17(f *os.File) error {
	vd := make([]byte, isoSectorSize)
	for s := int64(17); s < 64; s++ {
		if _, err := f.ReadAt(vd, s*isoSectorSize); err != nil {
			return err
		}
		if string(vd[1:6]) != "CD001" || vd[0] == 255 {
			return fmt.Errorf("no El Torito boot record in the new ISO")
		}
		if vd[0] != 0 {
			continue
		}
		if s == 17 {
			return nil
		}
		at17 := make([]byte, isoSectorSize)
		if _, err := f.ReadAt(at17, 17*isoSectorSize); err != nil {
			return err
		}
		if _, err := f.WriteAt(vd, 17*isoSectorSize); err != nil {
			return err
		}
		_, err := f.WriteAt(at17, s*isoSectorSize)
		return err
	}
	return fmt.Errorf("no El Torito boot record in the new ISO")
}

func parseCatalog(cat []byte) ([]bootEntry, error) {
	if cat[0] != 1 || cat[30] != 0x55 || cat[31] != 0xaa {
		return nil, fmt.Errorf("invalid El Torito boot catalog")
	}
	entry := func(off int, platform byte) bootEntry {
		e := cat[off : off+32]
		return bootEntry{
			platform:  iso9660.Platform(platform),
			emulation: iso9660.Emulation(e[1] & 0x0f),
			segment:   le.Uint16(e[2:]),
			sysType:   e[4],
			loadSize:  le.Uint16(e[6:]),
			lba:       le.Uint32(e[8:]),
		}
	}
	entries := []bootEntry{entry(32, cat[1])}
	for off := 64; off+32 <= len(cat); {
		h := cat[off]
		if h != 0x90 && h != 0x91 {
			break
		}
		platform, n := cat[off+1], int(le.Uint16(cat[off+2:]))
		off += 32
		for i := 0; i < n && off+32 <= len(cat); i++ {
			entries = append(entries, entry(off, platform))
			off += 32
			for off+32 <= len(cat) && cat[off] == 0x44 { // selection criteria extension
				off += 32
			}
		}
		if h == 0x91 {
			break
		}
	}
	return entries, nil
}

// fileExtents maps every regular file in the ISO to where its data lives.
func fileExtents(f *os.File) (map[string]imgExtent, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fsys, err := iso9660.Read(file.New(f, true), st.Size(), 0, isoSectorSize)
	if err != nil {
		return nil, fmt.Errorf("read ISO: %w", err)
	}
	out := map[string]imgExtent{}
	var walk func(dir string) error
	walk = func(dir string) error {
		ents, err := fsys.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, d := range ents {
			// go-diskfs reads dot-named entries of its own output (".disk") as "", which would recurse forever.
			if d.Name() == "" || d.Name() == "." || d.Name() == ".." {
				continue
			}
			p := path.Join(dir, d.Name())
			if d.IsDir() {
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if s, ok := info.Sys().(*iso9660.StatT); ok && info.Mode().IsRegular() && info.Size() > 0 {
				out[p] = imgExtent{lba: s.Location, size: info.Size()}
			}
		}
		return nil
	}
	return out, walk(".")
}

// remapSystemArea re-points the hybrid MBR, GPT and APM of sys at the boot images' new places (moved,
// keyed by their old sector) and at an image of isoSectors 512-byte sectors. It returns the new system
// area and the bytes to append after the ISO (the backup GPT, padded to a 2048-byte boundary).
func remapSystemArea(sys []byte, moved map[uint32]imgExtent, isoSectors uint64) (head, tail []byte, err error) {
	head = bytes.Clone(sys)
	total := isoSectors

	if string(head[512:520]) == "EFI PART" {
		var backup []byte
		if total, backup, err = remapGPT(head, moved, isoSectors); err != nil {
			return nil, nil, err
		}
		tail = make([]byte, (total-isoSectors)*512)
		copy(tail[len(tail)-len(backup):], backup)
	}
	if head[510] == 0x55 && head[511] == 0xaa {
		if err := remapMBR(head, moved, total); err != nil {
			return nil, nil, err
		}
	}
	if string(head[0:2]) == "ER" {
		if err := remapAPM(head, moved); err != nil {
			return nil, nil, err
		}
	}
	return head, tail, nil
}

func remapMBR(head []byte, moved map[uint32]imgExtent, total uint64) error {
	// isohybrid MBR boot code keeps the BIOS boot image's 512-byte sector at offset 432.
	if v := le.Uint32(head[432:]); v != 0 && v%4 == 0 {
		if e, ok := moved[v/4]; ok {
			le.PutUint32(head[432:], e.lba*4)
		}
	}
	for i := 0; i < 4; i++ {
		p := head[446+16*i : 462+16*i]
		start := le.Uint32(p[8:])
		switch {
		case start == 0 && le.Uint32(p[12:]) == 0: // unused; isohybrid's whole-image entry has type 0 too
		case p[4] == 0xee:
			le.PutUint32(p[12:], uint32(min(total-1, 0xffffffff)))
		case start == 0:
			le.PutUint32(p[12:], uint32(min(total, 0xffffffff)))
			setCHSEnd(p, total-1)
		case start%4 == 0 && moved[start/4].size > 0:
			e := moved[start/4]
			le.PutUint32(p[8:], e.lba*4)
			le.PutUint32(p[12:], uint32((e.size+511)/512))
		default:
			return fmt.Errorf("MBR partition %d (sector %d) is not a boot image, can't preserve it", i+1, start)
		}
	}
	return nil
}

// setCHSEnd writes the partition's end CHS using the geometry its old end CHS implies.
func setCHSEnd(p []byte, lba uint64) {
	heads, secs := uint64(p[5])+1, uint64(p[6]&0x3f)
	if secs == 0 {
		heads, secs = 64, 32
	}
	c, h, s := lba/(heads*secs), (lba/secs)%heads, lba%secs+1
	if c > 1023 {
		c, h, s = 1023, heads-1, secs
	}
	p[5], p[6], p[7] = byte(h), byte(s)|byte(c>>8)<<6, byte(c)
}

func remapGPT(head []byte, moved map[uint32]imgExtent, isoSectors uint64) (total uint64, backup []byte, err error) {
	h := head[512:1024]
	hdrSize := le.Uint32(h[12:])
	arrLBA, n, esz := le.Uint64(h[72:]), uint64(le.Uint32(h[80:])), uint64(le.Uint32(h[84:]))
	arrLen := n * esz
	if hdrSize < 92 || hdrSize > 512 || esz < 56 || arrLBA*512+arrLen > uint64(len(head)) {
		return 0, nil, fmt.Errorf("unsupported GPT layout in system area")
	}
	arr := head[arrLBA*512 : arrLBA*512+arrLen]
	for i := uint64(0); i < n; i++ {
		e := arr[i*esz : (i+1)*esz]
		if bytes.Equal(e[:16], make([]byte, 16)) {
			continue
		}
		first := le.Uint64(e[32:])
		switch {
		case first == 0:
			le.PutUint64(e[40:], isoSectors-1)
		case first%4 == 0 && moved[uint32(first/4)].size > 0:
			m := moved[uint32(first/4)]
			le.PutUint64(e[32:], uint64(m.lba)*4)
			le.PutUint64(e[40:], uint64(m.lba)*4+uint64(m.size+511)/512-1)
		default:
			return 0, nil, fmt.Errorf("GPT partition %d (sector %d) is not a boot image, can't preserve it", i+1, first)
		}
	}

	arrSectors := (arrLen + 511) / 512
	total = (isoSectors + arrSectors + 1 + 3) / 4 * 4
	backupArr := total - 1 - arrSectors

	le.PutUint64(h[32:], total-1)
	le.PutUint64(h[48:], backupArr-1)
	le.PutUint32(h[88:], crc32.ChecksumIEEE(arr))
	gptHeaderCRC(h, hdrSize)

	backup = make([]byte, (arrSectors+1)*512)
	copy(backup, arr)
	bh := backup[arrSectors*512:]
	copy(bh, h[:hdrSize])
	le.PutUint64(bh[24:], total-1)
	le.PutUint64(bh[32:], 1)
	le.PutUint64(bh[72:], backupArr)
	gptHeaderCRC(bh, hdrSize)
	return total, backup, nil
}

func gptHeaderCRC(h []byte, size uint32) {
	le.PutUint32(h[16:], 0)
	le.PutUint32(h[16:], crc32.ChecksumIEEE(h[:size]))
}

func remapAPM(head []byte, moved map[uint32]imgExtent) error {
	bs := uint32(be.Uint16(head[2:]))
	if bs == 0 || isoSectorSize%bs != 0 {
		return fmt.Errorf("unsupported APM block size %d", bs)
	}
	per := isoSectorSize / bs
	count := uint32(1)
	for blk := uint32(1); blk <= count; blk++ {
		off := blk * bs
		if int(off+bs) > len(head) || string(head[off:off+2]) != "PM" {
			break
		}
		p := head[off : off+bs]
		count = be.Uint32(p[4:])
		if string(bytes.TrimRight(p[48:80], "\x00")) == "Apple_partition_map" {
			continue
		}
		start, cnt := be.Uint32(p[8:]), be.Uint32(p[12:])
		m, ok := moved[start/per]
		if start%per != 0 || !ok {
			return fmt.Errorf("APM partition %d (block %d) is not a boot image, can't preserve it", blk, start)
		}
		newCnt := uint32((m.size + int64(bs) - 1) / int64(bs))
		be.PutUint32(p[8:], m.lba*per)
		be.PutUint32(p[12:], newCnt)
		if be.Uint32(p[84:]) == cnt {
			be.PutUint32(p[84:], newCnt)
		}
	}
	return nil
}
