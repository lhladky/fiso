package main

import "github.com/diskfs/go-diskfs/filesystem/iso9660"

// bootInfo holds what is needed to make a rebuilt ISO boot like its source.
type bootInfo struct{}

// readBoot returns nil, nil when the ISO at isoPath is not bootable.
func readBoot(isoPath string) (*bootInfo, error) { return nil, nil }

func (b *bootInfo) elTorito() *iso9660.ElTorito { return nil }

// patch runs on the finished, truncated output ISO.
func (b *bootInfo) patch(outPath string) error { return nil }
