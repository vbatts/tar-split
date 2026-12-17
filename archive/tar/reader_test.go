package tar_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/vbatts/tar-split/archive/tar"
)

func TestExpectedPaddingSparseMap(t *testing.T) {
	data, err := os.ReadFile("testdata/sparse-formats.tar")
	if err != nil {
		t.Fatal(err)
	}

	// The last block of the GNU PAX 1.0 sparse map is at block 29.
	// Make its unused bytes look like a header for a one-byte file.
	block := data[29*512 : 30*512]
	copy(block[124:136], "00000000001\x00")
	copy(block[148:156], "        ")
	var checksum int
	for _, b := range block {
		checksum += int(b)
	}
	copy(block[148:156], fmt.Sprintf("%06o\x00 ", checksum))

	// Start at the PAX header for the GNU PAX 1.0 sparse entry.
	tr := tar.NewReader(bytes.NewReader(data[25*512:]))
	tr.RawAccounting = true
	hdr, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Name != "sparse-posix-1.0" || hdr.Size != 200 {
		t.Fatalf("unexpected header: %q, size %d", hdr.Name, hdr.Size)
	}

	// The stored data consists of two sparse map blocks and 95 bytes
	// of file data, so the expected padding is 512 - 95.
	if got := tr.ExpectedPadding(); got != 417 {
		t.Errorf("ExpectedPadding() = %d, want 417", got)
	}
	if n, err := io.Copy(io.Discard, tr); n != 200 || err != nil {
		t.Fatalf("reading sparse file: %d bytes, %v", n, err)
	}
	hdr, err = tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Name != "end" || hdr.Size != 4 {
		t.Fatalf("unexpected header: %q, size %d", hdr.Name, hdr.Size)
	}
	if got := tr.ExpectedPadding(); got != 508 {
		t.Errorf("ExpectedPadding() = %d, want 508", got)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("Next() error = %v, want EOF", err)
	}
}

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

// seekCounter is an io.ReadSeeker that counts the seeks that move it.
type seekCounter struct {
	*bytes.Reader
	seeks int
}

func (s *seekCounter) Seek(offset int64, whence int) (int64, error) {
	if offset != 0 {
		s.seeks++
	}
	return s.Reader.Seek(offset, whence)
}

// TestSeek checks that a seekable source is only seeked over while
// RawAccounting is off, and that seeking does not change the entries or the
// expected padding that Next reports.
func TestSeek(t *testing.T) {
	data, err := os.ReadFile("testdata/sparse-formats.tar")
	if err != nil {
		t.Fatal(err)
	}

	walk := func(r io.Reader, raw bool) []string {
		tr := tar.NewReader(r)
		tr.RawAccounting = raw
		var out []string
		for {
			hdr, err := tr.Next()
			if err != nil {
				return append(out, fmt.Sprint(err, len(tr.RawBytes())))
			}
			out = append(out, fmt.Sprintf("%q %c %d %d", hdr.Name, hdr.Typeflag, tr.ExpectedPadding(), len(tr.RawBytes())))
		}
	}

	for _, raw := range []bool{false, true} {
		t.Run(fmt.Sprintf("RawAccounting=%v", raw), func(t *testing.T) {
			want := walk(struct{ io.Reader }{bytes.NewReader(data)}, raw)
			sc := &seekCounter{Reader: bytes.NewReader(data)}
			got := walk(sc, raw)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("with a seekable source:\n got %q\nwant %q", got, want)
			}
			if raw && sc.seeks != 0 {
				t.Errorf("seeked %d times with RawAccounting on", sc.seeks)
			}
			if !raw && sc.seeks == 0 {
				t.Error("never seeked with RawAccounting off")
			}
		})
	}
}
