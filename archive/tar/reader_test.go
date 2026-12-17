package tar_test

import (
	"bytes"
	"testing"

	"github.com/vbatts/tar-split/archive/tar"
)

// TestInsecurePathNotSticky checks that, as in archive/tar, ErrInsecurePath
// comes with a header and does not stop the caller from reading on.
func TestInsecurePathNotSticky(t *testing.T) {
	t.Setenv("GODEBUG", "tarinsecurepath=0")

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"../evil", "good"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 3, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
	hdr, err := tr.Next()
	if err != tar.ErrInsecurePath {
		t.Fatalf("first Next: got err %v, want ErrInsecurePath", err)
	}
	if hdr == nil || hdr.Name != "../evil" {
		t.Fatalf("first Next: got header %+v, want ../evil", hdr)
	}
	if got := tr.ExpectedPadding(); got != 509 {
		t.Errorf("ExpectedPadding after ErrInsecurePath = %d, want 509", got)
	}
	hdr, err = tr.Next()
	if err != nil {
		t.Fatalf("second Next: %v", err)
	}
	if hdr.Name != "good" {
		t.Fatalf("second Next: got %q, want good", hdr.Name)
	}
}
