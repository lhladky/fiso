package main

import (
	"encoding/binary"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/diskfs/go-diskfs/backend"
	"github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"
)

type image struct {
	fs      *iso9660.FileSystem
	storage backend.Storage
	label   string
}

func openISO(p string) (*image, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	b, err := file.OpenFromPath(p, true)
	if err != nil {
		return nil, err
	}
	fs, err := iso9660.Read(b, st.Size(), 0, 2048)
	if err != nil {
		b.Close()
		return nil, fmt.Errorf("%s: not an ISO 9660 image: %w", p, err)
	}
	return &image{fs: fs, storage: b, label: strings.TrimSpace(fs.Label())}, nil
}

func (im *image) Close() error { return im.storage.Close() }

// isoRel turns a user-supplied ISO path ("/a/b", "a/b", "/") into go-diskfs form ("a/b", ".").
func isoRel(p string) string {
	c := path.Clean("/" + filepath.ToSlash(p))[1:]
	if c == "" {
		return "."
	}
	return c
}

// hostPath maps an ISO path inside work; path.Clean on a rooted path cannot climb above work.
func hostPath(work, isoPath string) string {
	return filepath.Join(work, filepath.FromSlash(isoRel(isoPath)))
}

func (im *image) stat(rel string) (iofs.FileInfo, error) {
	if rel == "." {
		return nil, nil
	}
	ents, err := im.fs.ReadDir(path.Dir(rel))
	if err == nil {
		for _, e := range ents {
			if e.Name() == path.Base(rel) {
				return e.Info()
			}
		}
	}
	return nil, fmt.Errorf("/%s: not in ISO", rel)
}

func (im *image) list(w io.Writer, p string) error {
	rel := isoRel(p)
	fi, err := im.stat(rel)
	if err != nil {
		return err
	}
	if fi != nil && !fi.IsDir() {
		printEntry(w, fi)
		return nil
	}
	ents, err := im.fs.ReadDir(rel)
	if err != nil {
		return err
	}
	for _, e := range ents {
		info, err := e.Info()
		if err != nil {
			return err
		}
		printEntry(w, info)
	}
	return nil
}

func printEntry(w io.Writer, fi iofs.FileInfo) {
	name := fi.Name()
	if fi.IsDir() {
		name += "/"
	}
	fmt.Fprintf(w, "%s %12d %s %s\n", fi.Mode(), fi.Size(), fi.ModTime().Format("2006-01-02 15:04"), name)
}

// extract copies ISO path p into folder dst: a folder's contents, or a single file by its name.
func (im *image) extract(p, dst string) error {
	rel := isoRel(p)
	fi, err := im.stat(rel)
	if err != nil {
		return err
	}
	var skipped []string
	if fi == nil || fi.IsDir() {
		err = im.copyOut(rel, dst, &skipped)
	} else {
		if err = os.MkdirAll(dst, 0o755); err == nil {
			err = im.copyEntry(rel, fi, filepath.Join(dst, fi.Name()), &skipped)
		}
	}
	warnSkipped(skipped)
	return err
}

func warnSkipped(skipped []string) {
	if len(skipped) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "fiso: %d entries can't exist on this system and were skipped:\n", len(skipped))
	for _, s := range skipped {
		fmt.Fprintln(os.Stderr, "  "+s)
	}
}

// refuseSkipped stops a rebuild that would silently drop entries that couldn't be unpacked here.
func refuseSkipped(skipped []string, force bool) error {
	warnSkipped(skipped)
	if len(skipped) > 0 && !force {
		return fmt.Errorf("saving would drop the %d entries above from the ISO; rerun with -force to accept that", len(skipped))
	}
	return nil
}

// checkRebuildable refuses images with a UDF filesystem: fiso rebuilds from the ISO 9660 tree only,
// so UDF-only content would be lost.
func checkRebuildable(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 6)
	for s := int64(16); s < 64; s++ {
		if _, err := f.ReadAt(buf, s*2048); err != nil {
			return nil
		}
		switch string(buf[1:6]) {
		case "BEA01", "NSR02", "NSR03":
			return fmt.Errorf("%s has a UDF filesystem; fiso can read it but can't rebuild it without losing UDF content", p)
		}
	}
	return nil
}

func (im *image) copyOut(rel, dst string, skipped *[]string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	ents, err := im.fs.ReadDir(rel)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range ents {
		src := path.Join(rel, e.Name())
		if !hostSafe(e.Name(), seen) {
			*skipped = append(*skipped, "/"+src)
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if err := im.copyEntry(src, info, filepath.Join(dst, e.Name()), skipped); err != nil {
			return err
		}
	}
	return nil
}

func (im *image) copyEntry(src string, info iofs.FileInfo, target string, skipped *[]string) error {
	switch {
	case info.IsDir():
		if err := im.copyOut(src, target, skipped); err != nil {
			return err
		}
	case info.Mode()&iofs.ModeSymlink != 0:
		l, ok := info.(interface{ ReadLink() (string, bool) })
		dest := ""
		if ok {
			dest, ok = l.ReadLink()
		}
		if !ok || os.Symlink(dest, target) != nil {
			*skipped = append(*skipped, "/"+src+" (symlink)")
		}
		return nil
	default:
		f, err := im.fs.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		o, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(o, f); err != nil {
			o.Close()
			return fmt.Errorf("/%s: %w", src, err)
		}
		if err := o.Close(); err != nil {
			return err
		}
	}
	// Owner write is added so unpacked files stay editable and deletable (ISO files are often read-only).
	if runtime.GOOS != "windows" {
		_ = os.Chmod(target, info.Mode().Perm()|0o200|dirExec(info))
	}
	return os.Chtimes(target, info.ModTime(), info.ModTime())
}

func dirExec(info iofs.FileInfo) iofs.FileMode {
	if info.IsDir() {
		return 0o700
	}
	return 0
}

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

// hostSafe rejects names that would escape the target folder, clash with an earlier sibling,
// or can't be created on this OS.
func hostSafe(name string, seen map[string]bool) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return false
	}
	key := name
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		key = strings.ToLower(name)
	}
	if seen[key] {
		return false
	}
	seen[key] = true
	if runtime.GOOS != "windows" {
		return true
	}
	if strings.ContainsAny(name, `<>:"\|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	if windowsReserved[base] || (len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9') {
		return false
	}
	for _, r := range name {
		if r < 32 {
			return false
		}
	}
	return true
}

// modify unpacks src, applies change to the unpacked tree and writes the result to out (src when empty).
func modify(src, out string, force bool, change func(work string) error) error {
	if out == "" {
		out = src
	}
	if err := checkRebuildable(src); err != nil {
		return err
	}
	work, err := os.MkdirTemp(filepath.Dir(out), ".fiso-work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	img, err := openISO(src)
	if err != nil {
		return err
	}
	var skipped []string
	err = img.copyOut(".", work, &skipped)
	label := img.label
	img.Close()
	if err != nil {
		return err
	}
	if err := refuseSkipped(skipped, force); err != nil {
		return err
	}
	if err := change(work); err != nil {
		return err
	}
	boot, err := readBoot(src)
	if err != nil {
		return err
	}
	return writeISO(work, out, label, boot)
}

// writeISO builds out from the folder work. go-diskfs deletes work when it finishes.
// The result goes to a temp file first and is renamed over out only when complete.
func writeISO(work, out, label string, boot *bootInfo) error {
	if label == "" {
		label = "ISOIMAGE"
	}
	var size int64 = 64 << 20
	err := filepath.WalkDir(work, func(_ string, d iofs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size += (info.Size()+2047)/2048*2048 + 4096
		return nil
	})
	if err != nil {
		return err
	}
	tmp := out + ".fiso-tmp"
	os.Remove(tmp)
	b, err := file.CreateFromPath(tmp, size)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	fs, err := iso9660.Create(b, 0, 0, 2048, work)
	if err != nil {
		b.Close()
		return err
	}
	err = fs.Finalize(iso9660.FinalizeOptions{
		RockRidge: true, Joliet: true, DeepDirectories: true, Normalize: true,
		VolumeIdentifier: label, ElTorito: boot.elTorito(),
	})
	b.Close()
	if err != nil {
		return err
	}
	if err := truncateToVolume(tmp); err != nil {
		return err
	}
	if err := boot.patch(tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		return err
	}
	ok = true
	return nil
}

// truncateToVolume trims the preallocated file to the volume space size recorded in the PVD.
func truncateToVolume(p string) error {
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	var buf [4]byte
	if _, err := f.ReadAt(buf[:], 16*2048+80); err != nil {
		return err
	}
	return f.Truncate(int64(binary.LittleEndian.Uint32(buf[:])) * 2048)
}

// copyTree copies a local file or folder to dst, keeping modes and symlinks.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d iofs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case info.Mode()&iofs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Remove(target)
			return os.Symlink(l, target)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		o, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm()|0o200)
		if err != nil {
			return err
		}
		if _, err := io.Copy(o, in); err != nil {
			o.Close()
			return err
		}
		if err := o.Close(); err != nil {
			return err
		}
		return os.Chtimes(target, info.ModTime(), info.ModTime())
	})
}
