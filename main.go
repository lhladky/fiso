package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

var version = "dev"

const usage = `fiso — read/write ISO files

Usage:
  fiso ls <iso> [path]                        list entries
  fiso extract <iso> [path] [-o dir]          copy out a file, folder or everything
  fiso add <iso> <local> <iso-path> [-o out]  add or replace a file or folder
  fiso rm <iso> <iso-path> [-o out]           remove a file or folder
  fiso pack <dir> -o <out.iso> [-label name]  build an ISO from a folder
  fiso edit <iso> [path] [-o out]             edit a file, a folder or the whole ISO
  fiso version

Without -o, add, rm and edit replace <iso> in place.
add, rm and edit refuse to save when some entries can't exist on this system
(they would be dropped); -force saves anyway. UDF images are read-only.
`

var errUsage = errors.New("bad usage")

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"ls": cmdLs, "extract": cmdExtract, "add": cmdAdd, "rm": cmdRm, "pack": cmdPack, "edit": cmdEdit,
		"version": func([]string) error { fmt.Println(version); return nil },
	}
	run, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "fiso:", err)
		os.Exit(1)
	}
}

// parseArgs lets flags appear before, between or after positional arguments.
func parseArgs(fs *flag.FlagSet, args []string, min, max int) ([]string, error) {
	fs.SetOutput(os.Stderr)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) < min || len(pos) > max {
		return nil, errUsage
	}
	return pos, nil
}

func cmdLs(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	pos, err := parseArgs(fs, args, 1, 2)
	if err != nil {
		return err
	}
	img, err := openISO(pos[0])
	if err != nil {
		return err
	}
	defer img.Close()
	return img.list(os.Stdout, argOr(pos, 1, "/"))
}

func cmdExtract(args []string) error {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	out := fs.String("o", ".", "destination folder")
	pos, err := parseArgs(fs, args, 1, 2)
	if err != nil {
		return err
	}
	img, err := openISO(pos[0])
	if err != nil {
		return err
	}
	defer img.Close()
	return img.extract(argOr(pos, 1, "/"), *out)
}

func cmdAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	out := fs.String("o", "", "output ISO (default: replace input)")
	force := fs.Bool("force", false, "save even if some entries can't be unpacked on this system")
	pos, err := parseArgs(fs, args, 3, 3)
	if err != nil {
		return err
	}
	return modify(pos[0], *out, *force, func(work string) error {
		return copyTree(pos[1], hostPath(work, pos[2]))
	})
}

func cmdRm(args []string) error {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	out := fs.String("o", "", "output ISO (default: replace input)")
	force := fs.Bool("force", false, "save even if some entries can't be unpacked on this system")
	pos, err := parseArgs(fs, args, 2, 2)
	if err != nil {
		return err
	}
	return modify(pos[0], *out, *force, func(work string) error {
		p := hostPath(work, pos[1])
		if _, err := os.Lstat(p); err != nil {
			return fmt.Errorf("%s: not in ISO", pos[1])
		}
		return os.RemoveAll(p)
	})
}

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	out := fs.String("o", "", "output ISO")
	label := fs.String("label", "ISOIMAGE", "volume label")
	pos, err := parseArgs(fs, args, 1, 1)
	if err != nil || *out == "" {
		return errUsage
	}
	work, err := os.MkdirTemp("", "fiso-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := copyTree(pos[0], work); err != nil {
		return err
	}
	return writeISO(work, *out, *label, nil)
}

func argOr(a []string, i int, def string) string {
	if i < len(a) {
		return a[i]
	}
	return def
}
