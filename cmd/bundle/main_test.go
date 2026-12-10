package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestPack(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "web")
	if err := os.MkdirAll(filepath.Join(src, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.html"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "assets", "app.js"), []byte("app"), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "bundle.zip")
	if err := pack(src, output); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatalf("files=%d", len(z.File))
	}
	if err := pack(filepath.Join(dir, "missing"), output); err == nil {
		t.Fatal("missing index accepted")
	}
}
