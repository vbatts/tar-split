package main

import (
	"archive/tar"
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/urfave/cli"
)

// GNU tar pads archives to a multiple of 10 KiB by default, so there are more
// zero blocks than the two that mark the end of the archive.
func TestChecksizeTrailingPadding(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	content := []byte("hello")
	if err := tw.WriteHeader(&tar.Header{Name: "file", Mode: 0644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	buf.Write(make([]byte, 10*1024-buf.Len()))

	archive := filepath.Join(t.TempDir(), "archive.tar")
	if err := os.WriteFile(archive, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	flags := flag.NewFlagSet("checksize", flag.ContinueOnError)
	flags.Bool("work", false, "")
	if err := flags.Parse([]string{archive}); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		CommandChecksize(cli.NewContext(nil, flags, nil))
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("checksize did not return")
	}
}
