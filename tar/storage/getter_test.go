package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetter(t *testing.T) {
	fgp := NewBufferFileGetPutter()
	files := map[string]map[string][]byte{
		"file1.txt": {"foo": []byte{60, 60, 48, 48, 0, 0, 0, 0}},
		"file2.txt": {"bar": []byte{45, 196, 22, 240, 0, 0, 0, 0}},
	}
	for n, b := range files {
		for body, sum := range b {
			_, csum, err := fgp.Put(n, bytes.NewBufferString(body))
			if err != nil {
				t.Error(err)
			}
			if !bytes.Equal(csum, sum) {
				t.Errorf("checksum: expected 0x%x; got 0x%x", sum, csum)
			}
		}
	}
	for n, b := range files {
		for body := range b {
			r, err := fgp.Get(n)
			if err != nil {
				t.Error(err)
			}
			buf, err := io.ReadAll(r)
			if err != nil {
				t.Error(err)
			}
			if body != string(buf) {
				t.Errorf("expected %q, got %q", body, string(buf))
			}
		}
	}
}

func TestPutter(t *testing.T) {
	fp := NewDiscardFilePutter()
	// map[filename]map[body]crc64sum
	files := map[string]map[string][]byte{
		"file1.txt": {"foo": []byte{60, 60, 48, 48, 0, 0, 0, 0}},
		"file2.txt": {"bar": []byte{45, 196, 22, 240, 0, 0, 0, 0}},
		"file3.txt": {"baz": []byte{32, 68, 22, 240, 0, 0, 0, 0}},
		"file4.txt": {"bif": []byte{48, 9, 150, 240, 0, 0, 0, 0}},
	}
	for n, b := range files {
		for body, sum := range b {
			_, csum, err := fp.Put(n, bytes.NewBufferString(body))
			if err != nil {
				t.Error(err)
			}
			if !bytes.Equal(csum, sum) {
				t.Errorf("checksum on %q: expected %v; got %v", n, sum, csum)
			}
		}
	}
}

func BenchmarkPutter(b *testing.B) {
	files := []string{
		strings.Repeat("foo", 1000),
		strings.Repeat("bar", 1000),
		strings.Repeat("baz", 1000),
		strings.Repeat("fooz", 1000),
		strings.Repeat("vbatts", 1000),
		strings.Repeat("systemd", 1000),
	}
	for i := 0; i < b.N; i++ {
		fgp := NewBufferFileGetPutter()
		for n, body := range files {
			if _, _, err := fgp.Put(fmt.Sprintf("%d", n), bytes.NewBufferString(body)); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestPathFileGetterContainment(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "secret"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	fg := NewPathFileGetter(root)

	for _, name := range []string{"a/b", "./a/b", "/a/b", "//a/b", "a/../a/b", "a/./b"} {
		r, err := fg.Get(name)
		if err != nil {
			t.Errorf("Get(%q): unexpected error: %v", name, err)
			continue
		}
		buf, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(buf) != "inside" {
			t.Errorf("Get(%q): got %q, %v", name, buf, err)
		}
	}

	for _, name := range []string{"../secret", "a/../../secret", "/../secret", "..", "a/../.."} {
		r, err := fg.Get(name)
		if err == nil {
			r.Close()
			t.Errorf("Get(%q): expected error, got none", name)
			continue
		}
		if !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Get(%q): expected os.ErrInvalid, got %v", name, err)
		}
	}
}

func BenchmarkPathFileGetter(b *testing.B) {
	root := b.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr", "share", "doc"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr", "share", "doc", "file.txt"), []byte("x"), 0o644); err != nil {
		b.Fatal(err)
	}
	fg := NewPathFileGetter(root)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r, err := fg.Get("usr/share/doc/file.txt")
		if err != nil {
			b.Fatal(err)
		}
		r.Close()
	}
}
