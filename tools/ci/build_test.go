package main

import "testing"

// Asset names are what people see on the release page: "macos", not Go's "darwin".
func TestBinaryNames(t *testing.T) {
	want := []string{
		"torrflix_linux_amd64", "torrflix_linux_arm64",
		"torrflix_windows_amd64.exe", "torrflix_windows_arm64.exe",
		"torrflix_macos_amd64", "torrflix_macos_arm64",
	}
	if len(targets) != len(want) {
		t.Fatalf("%d targets, want %d", len(targets), len(want))
	}
	for i, tg := range targets {
		if got := tg.binary(); got != want[i] {
			t.Errorf("%s: binary() = %q, want %q", tg, got, want[i])
		}
	}
}

// UPX packs only the Linux binaries.
func TestPacks(t *testing.T) {
	for _, tg := range targets {
		if got := tg.packs(); got != (tg.os == "linux") {
			t.Errorf("%s: packs() = %v", tg, got)
		}
	}
}
