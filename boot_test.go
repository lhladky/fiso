package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"
)

func TestBootSurvivesRebuild(t *testing.T) {
	if _, err := exec.LookPath("xorriso"); err != nil {
		t.Skip("xorriso not installed")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	bootMust(t, os.MkdirAll(filepath.Join(src, "boot"), 0o755))
	bootMust(t, os.WriteFile(filepath.Join(src, "boot", "bios.img"), make([]byte, 2048), 0o644))
	bootMust(t, os.WriteFile(filepath.Join(src, "boot", "efi.img"), make([]byte, 64<<10), 0o644))
	bootMust(t, os.WriteFile(filepath.Join(tmp, "mbr.bin"), make([]byte, 432), 0o644))

	in := filepath.Join(tmp, "in.iso")
	out, err := exec.Command("xorriso", "-as", "mkisofs", "-R", "-J", "-o", in,
		"-isohybrid-mbr", filepath.Join(tmp, "mbr.bin"), "-c", "boot/boot.cat",
		"-b", "boot/bios.img", "-no-emul-boot", "-boot-load-size", "4", "-boot-info-table",
		"-eltorito-alt-boot", "-e", "boot/efi.img", "-no-emul-boot", "-isohybrid-gpt-basdat", src).CombinedOutput()
	if err != nil {
		t.Fatalf("xorriso: %v\n%s", err, out)
	}

	b, err := readBoot(in)
	bootMust(t, err)
	if len(b.entries) != 2 || b.entries[0].path != "boot/bios.img" || !b.entries[0].bootTable ||
		b.entries[1].path != "boot/efi.img" || b.entries[1].platform != iso9660.EFI {
		t.Fatalf("entries: %+v", b.entries)
	}
	if b.catalog != "boot/boot.cat" || b.sysArea == nil {
		t.Fatalf("catalog %q, system area kept: %v", b.catalog, b.sysArea != nil)
	}

	ws := filepath.Join(tmp, "ws")
	bootMust(t, os.CopyFS(ws, os.DirFS(src)))
	// An extra file in front of the boot images moves them to new sectors.
	bootMust(t, os.WriteFile(filepath.Join(ws, "aaa.bin"), make([]byte, 1<<20), 0o644))
	rebuilt := filepath.Join(tmp, "out.iso")
	st, err := file.CreateFromPath(rebuilt, 16<<20)
	bootMust(t, err)
	fs, err := iso9660.Create(st, 0, 0, isoSectorSize, ws)
	bootMust(t, err)
	bootMust(t, fs.Finalize(iso9660.FinalizeOptions{RockRidge: true, Joliet: true, ElTorito: b.elTorito()}))
	pvd := make([]byte, isoSectorSize)
	f, err := os.OpenFile(rebuilt, os.O_RDWR, 0)
	bootMust(t, err)
	_, err = f.ReadAt(pvd, 16*isoSectorSize)
	bootMust(t, err)
	bootMust(t, f.Truncate(int64(le.Uint32(pvd[80:]))*isoSectorSize))
	bootMust(t, f.Close())

	bootMust(t, b.patch(rebuilt))

	vd := make([]byte, isoSectorSize)
	f, err = os.Open(rebuilt)
	bootMust(t, err)
	defer f.Close()
	_, err = f.ReadAt(vd, 17*isoSectorSize)
	bootMust(t, err)
	if vd[0] != 0 || string(vd[7:30]) != "EL TORITO SPECIFICATION" {
		t.Fatal("sector 17 is not the El Torito boot record")
	}
	// readBoot re-validates that every MBR/GPT partition points at a boot image of the new ISO.
	again, err := readBoot(rebuilt)
	bootMust(t, err)
	if again.sysArea == nil || again.entries[1].lba == b.entries[1].lba {
		t.Fatalf("boot images did not move or system area lost: %+v", again.entries)
	}
}

func bootMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
