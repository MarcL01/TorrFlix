//go:build !(linux || darwin || freebsd || windows)

package sysinfo

import "errors"

func diskFree(string) (uint64, error) { return 0, errors.New("unsupported") }
