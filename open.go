package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// runEditor opens p in the user's editor and waits for it to exit.
func runEditor(p string) error {
	var cmd *exec.Cmd
	if e := firstEnv("VISUAL", "EDITOR"); e != "" {
		f := strings.Fields(e)
		cmd = exec.Command(f[0], append(f[1:], p)...)
	} else {
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("notepad", p)
		case "darwin":
			cmd = exec.Command("open", "-W", "-n", "-t", p)
		default:
			ed := "vi"
			if _, err := exec.LookPath("nano"); err == nil {
				ed = "nano"
			}
			cmd = exec.Command(ed, p)
		}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor %s: %w", cmd.Path, err)
	}
	return nil
}

// openFolder shows dir in the file browser, or runs a shell in it when there is no GUI.
func openFolder(dir string) {
	if hasGUI() {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("explorer", dir)
		case "darwin":
			cmd = exec.Command("open", dir)
		default:
			cmd = exec.Command("xdg-open", dir)
		}
		if cmd.Start() == nil {
			go cmd.Wait()
			fmt.Printf("Opened %s in your file browser.\n", dir)
			return
		}
	}
	sh := firstEnv("SHELL")
	if runtime.GOOS == "windows" {
		sh = firstEnv("COMSPEC")
		if sh == "" {
			sh = "cmd.exe"
		}
	} else if sh == "" {
		sh = "/bin/sh"
	}
	fmt.Printf("Starting a shell in %s. Type exit when you are done.\n", dir)
	cmd := exec.Command(sh)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if _, exited := cmd.Run().(*exec.ExitError); !exited && cmd.ProcessState == nil {
		fmt.Printf("Edit the files in %s with any tool.\n", dir)
	}
}

func hasGUI() bool {
	switch runtime.GOOS {
	case "windows":
		return true
	case "darwin":
		return os.Getenv("SSH_CONNECTION") == ""
	default:
		return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}
