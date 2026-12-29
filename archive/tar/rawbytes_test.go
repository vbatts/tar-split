package tar_test

import (
	"bytes"
	"compress/bzip2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/vbatts/tar-split/archive/tar"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/rawbytes.golden.json")

// maxPayloadRead bounds how much of each payload the "read" mode consumes, so
// huge sparse files stay fast; anything left over is skipped by Next.
const maxPayloadRead = 1 << 20

// traceEntry records what the RawAccounting API exposes for one Next call.
type traceEntry struct {
	Name            string `json:",omitempty"`
	Typeflag        string `json:",omitempty"`
	ExpectedPadding int64
	RawAfterNext    string // len:sha256 of RawBytes() right after Next
	PayloadRead     int64  `json:",omitempty"`
	RawAfterPayload string `json:",omitempty"`
	Err             string `json:",omitempty"`
}

func sum(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	h := sha256.Sum256(b)
	return fmt.Sprintf("%d:%s", len(b), hex.EncodeToString(h[:8]))
}

// archiveTrace is the golden record for one archive.
type archiveTrace struct {
	// Reproduces reports whether RawBytes() plus the payloads read through
	// Reader.Read concatenate back to the original archive (excluding any
	// trailing data after the end-of-archive marker). It is false for sparse
	// files, whose payload is read back with the holes expanded.
	Reproduces bool
	Read       []traceEntry
	Skip       []traceEntry
}

// traceArchive walks r, which yields data, the way containers/storage and
// estargz do. With readPayload, it also reports whether RawBytes() plus the
// payload bytes reproduce the input.
func traceArchive(data []byte, r io.Reader, readPayload bool) ([]traceEntry, bool) {
	tr := tar.NewReader(r)
	tr.RawAccounting = true
	var out []traceEntry
	var rebuilt bytes.Buffer
	complete := true
	for {
		hdr, err := tr.Next()
		raw := tr.RawBytes()
		rebuilt.Write(raw)
		if err != nil {
			e := traceEntry{RawAfterNext: sum(raw)}
			if err != io.EOF {
				e.Err = err.Error()
				complete = false
			}
			out = append(out, e)
			break
		}
		e := traceEntry{
			Name:            strconv.Quote(hdr.Name),
			Typeflag:        string(rune(hdr.Typeflag)),
			ExpectedPadding: tr.ExpectedPadding(),
			RawAfterNext:    sum(raw),
		}
		if readPayload {
			n, err := io.Copy(&rebuilt, io.LimitReader(tr, maxPayloadRead))
			if err != nil {
				e.Err = err.Error()
				out = append(out, e)
				complete = false
				break
			}
			e.PayloadRead = n
			if n == maxPayloadRead {
				complete = false
			}
			raw = tr.RawBytes()
			rebuilt.Write(raw)
			e.RawAfterPayload = sum(raw)
		}
		out = append(out, e)
	}
	// Any trailing data after the end-of-archive marker is not consumed by
	// the Reader; callers drain it themselves.
	return out, readPayload && complete && bytes.HasPrefix(data, rebuilt.Bytes())
}

func TestRawBytesGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/*.tar*")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]archiveTrace{}
	for _, fn := range files {
		base := filepath.Base(fn)
		if base == "gnu-sparse-many-zeros.tar.bz2" {
			// Whether this is rejected depends on the archive/tar sparse map
			// limit, which differs across Go releases.
			continue
		}
		f, err := os.Open(fn)
		if err != nil {
			t.Fatal(err)
		}
		var r io.Reader = f
		if strings.HasSuffix(fn, ".bz2") {
			r = bzip2.NewReader(f)
		}
		data, err := io.ReadAll(r)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		read, reproduces := traceArchive(data, bytes.NewReader(data), true)
		skip, _ := traceArchive(data, bytes.NewReader(data), false)
		got[base] = archiveTrace{Reproduces: reproduces, Read: read, Skip: skip}

		// The accounting reader tracks block boundaries itself, so short
		// reads from the source must not change what it reports.
		for _, sr := range []struct {
			name string
			wrap func(io.Reader) io.Reader
		}{
			{"half-reader", iotest.HalfReader},
			{"one-byte-reader", iotest.OneByteReader},
		} {
			t.Run(base+"/"+sr.name, func(t *testing.T) {
				read, reproduces := traceArchive(data, sr.wrap(bytes.NewReader(data)), true)
				skip, _ := traceArchive(data, sr.wrap(bytes.NewReader(data)), false)
				trace := archiveTrace{Reproduces: reproduces, Read: read, Skip: skip}
				if !reflect.DeepEqual(got[base], trace) {
					t.Fatal("short reads produced a different trace")
				}
			})
		}
	}

	const golden = "testdata/rawbytes.golden.json"
	enc, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	enc = append(enc, '\n')
	if *updateGolden {
		if err := os.WriteFile(golden, enc, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	var wantMap map[string]archiveTrace
	if err := json.Unmarshal(want, &wantMap); err != nil {
		t.Fatal(err)
	}
	for name, trace := range got {
		w, _ := json.Marshal(wantMap[name])
		g, _ := json.Marshal(trace)
		if !bytes.Equal(w, g) {
			t.Errorf("%s:\n want %s\n  got %s", name, w, g)
		}
	}
	for name := range wantMap {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: in golden file but not traced", name)
		}
	}
}
