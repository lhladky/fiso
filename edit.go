package main

import (
	"bufio"
	"crypto/sha256"
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

func cmdEdit(args []string) error {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	out := fs.String("o", "", "output ISO (default: replace input)")
	force := fs.Bool("force", false, "save even if some entries can't be unpacked on this system")
	pos, err := parseArgs(fs, args, 1, 2)
	if err != nil {
		return err
	}
	src := pos[0]
	if *out == "" {
		*out = src
	}
	rel := isoRel(argOr(pos, 1, "/"))
	if err := checkRebuildable(src); err != nil {
		return err
	}

	img, err := openISO(src)
	if err != nil {
		return err
	}
	label := img.label
	fi, err := img.stat(rel)
	if err != nil {
		img.Close()
		return err
	}
	work, err := workDir(src)
	if err != nil {
		img.Close()
		return err
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := os.Stat(work); err == nil {
		fmt.Printf("An unfinished edit of %s exists. Resume it? [Y/n] ", src)
		if a, _ := in.ReadString('\n'); strings.HasPrefix(strings.ToLower(strings.TrimSpace(a)), "n") {
			if err := os.RemoveAll(work); err != nil {
				img.Close()
				return err
			}
		}
	}
	if _, err := os.Stat(work); err != nil {
		var skipped []string
		err = img.copyOut(".", work, &skipped)
		if err == nil {
			err = refuseSkipped(skipped, *force)
		}
		if err != nil {
			img.Close()
			os.RemoveAll(work)
			return err
		}
	}
	orig, err := img.snapshot()
	img.Close()
	if err != nil {
		return err
	}

	if fi != nil && !fi.IsDir() {
		if err := runEditor(hostPath(work, rel)); err != nil {
			return fmt.Errorf("%w (your edit is kept in %s)", err, work)
		}
	} else {
		openFolder(hostPath(work, rel))
		for done := false; !done; {
			fmt.Print("[Enter] save  [d] show changes  [q] discard: ")
			a, err := in.ReadString('\n')
			switch strings.ToLower(strings.TrimSpace(a)) {
			case "d":
				printChanges(orig, work)
			case "q":
				fmt.Println("Discarded.")
				return os.RemoveAll(work)
			case "":
				if err != nil {
					fmt.Printf("\nNo input; your edit is kept in %s. Run the same command to resume.\n", work)
					return nil
				}
				done = true
			}
		}
	}

	if printChanges(orig, work) == 0 {
		fmt.Println("No changes.")
		return os.RemoveAll(work)
	}
	boot, err := readBoot(src)
	if err != nil {
		return err
	}
	if err := writeISO(work, *out, label, boot); err != nil {
		return fmt.Errorf("%w (your edit is kept in %s)", err, work)
	}
	os.RemoveAll(work)
	fmt.Printf("Saved %s\n", *out)
	return nil
}

// workDir is stable per source ISO so an interrupted edit can be resumed.
func workDir(src string) (string, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(abs))
	return filepath.Join(home, ".fiso", fmt.Sprintf("%s-%x.work", filepath.Base(src), h[:4])), nil
}

type entryStamp struct {
	size  int64
	mtime int64
	dir   bool
}

func (im *image) snapshot() (map[string]entryStamp, error) {
	m := map[string]entryStamp{}
	var walk func(rel string) error
	walk = func(rel string) error {
		ents, err := im.fs.ReadDir(rel)
		if err != nil {
			return err
		}
		for _, e := range ents {
			info, err := e.Info()
			if err != nil {
				return err
			}
			p := path.Join(rel, e.Name())
			m[p] = stampOf(info)
			if info.IsDir() {
				if err := walk(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return m, walk(".")
}

func stampOf(info iofs.FileInfo) entryStamp {
	if info.IsDir() {
		return entryStamp{dir: true}
	}
	if info.Mode()&iofs.ModeSymlink != 0 {
		return entryStamp{size: -1}
	}
	return entryStamp{size: info.Size(), mtime: info.ModTime().Unix()}
}

// printChanges prints M/A/D lines for work compared with the original ISO and returns how many there are.
func printChanges(orig map[string]entryStamp, work string) int {
	now := map[string]entryStamp{}
	filepath.WalkDir(work, func(p string, d iofs.DirEntry, err error) error {
		if err != nil || p == work {
			return nil
		}
		rel, _ := filepath.Rel(work, p)
		if info, err := d.Info(); err == nil {
			now[filepath.ToSlash(rel)] = stampOf(info)
		}
		return nil
	})
	var lines []string
	for p, s := range now {
		o, ok := orig[p]
		switch {
		case !ok:
			lines = append(lines, "A  /"+p)
		case o != s:
			lines = append(lines, "M  /"+p)
		}
	}
	for p := range orig {
		if _, ok := now[p]; !ok {
			lines = append(lines, "D  /"+p)
		}
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i][3:] < lines[j][3:] })
	for _, l := range lines {
		fmt.Println(l)
	}
	return len(lines)
}
