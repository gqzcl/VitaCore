package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDiscoverRemoteConfigs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"legacy.json", "capture.json", "alpha.json", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := discoverRemoteConfigs(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(dir, "capture.json"),
		filepath.Join(dir, "alpha.json"),
		filepath.Join(dir, "legacy.json"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	missing, err := discoverRemoteConfigs(filepath.Join(dir, "does-not-exist"))
	if err != nil || len(missing) != 0 {
		t.Fatalf("expected empty nil for missing dir, got (%v, %v)", missing, err)
	}
}
