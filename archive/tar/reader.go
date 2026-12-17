package tar

import (
	"archive/tar"
	"bytes"
	"io"
	"strconv"
	"strings"
)

const blockSize = 512

// Reader provides sequential access to the contents of a tar archive.
// It wraps [tar.Reader] and provides the same semantics for reading entries.
//
// When [Reader.RawAccounting] is enabled, Reader also records the raw bytes
// of the archive consumed by [Reader.Next] (padding, headers, and extended
// headers), for retrieval with [Reader.RawBytes]. For non-sparse files,
// these bytes, together with the payload bytes returned by [Reader.Read],
// can be used to reproduce the original stream.
//
// For sparse files, [Reader.Read] returns the logical file contents,
// including zero-filled holes, rather than the original archive bytes.
type Reader struct {
	// RawAccounting enables the access needed to reassemble the tar from raw
	// bytes. It may be set at any time; bytes are only kept while it is true.
	RawAccounting bool

	tr  *tar.Reader
	src accountingReader
	pad int64 // see ExpectedPadding
}

// NewReader creates a new Reader reading from r.
func NewReader(r io.Reader) *Reader {
	tr := &Reader{}
	tr.src.r = r
	tr.src.owner = tr
	// The wrapper deliberately does not implement io.Seeker, so that
	// archive/tar reads (rather than seeks over) skipped bytes and they can be
	// accounted for.
	tr.tr = tar.NewReader(&tr.src)
	return tr
}

// Next advances to the next entry in the tar archive.
// The Header.Size determines how many bytes can be read for the next file.
// Any remaining data in the current file is automatically discarded.
//
// io.EOF is returned at the end of the input.
//
// With RawAccounting, the bytes from the previous RawBytes call are discarded
// and replaced by the bytes Next consumes.
func (tr *Reader) Next() (*Header, error) {
	// archive/tar keeps its own sticky error, and some errors (such as
	// ErrInsecurePath) are returned alongside a valid header without being
	// sticky, so the error is passed through rather than remembered here.
	tr.src.raw.Reset()
	tr.src.haveHdr = false
	tr.src.inNext = true
	hdr, err := tr.tr.Next()
	tr.src.inNext = false
	tr.pad = 0
	if hdr != nil {
		tr.pad = tr.expectedPadding(hdr)
	}
	return hdr, err
}

// Read reads from the current file in the tar archive.
// See archive/tar.Reader.Read.
func (tr *Reader) Read(b []byte) (int, error) {
	return tr.tr.Read(b)
}

// RawBytes returns the raw bytes of the archive consumed by [Reader.Next],
// including headers, extended headers, and padding.
//
// For sparse files, [Reader.Read] returns the logical file contents,
// including zero-filled holes, rather than the original archive bytes.
// Combining RawBytes and Read therefore does not necessarily reproduce
// the original archive.
//
// This call resets the raw bytes buffer. The returned slice is only
// valid until the next call to [Reader.Next] or RawBytes.
//
// RawBytes returns nil unless [Reader.RawAccounting] is enabled.
func (tr *Reader) RawBytes() []byte {
	if !tr.RawAccounting {
		return nil
	}
	defer tr.src.raw.Reset() // if we've read them, then flush them.
	return tr.src.raw.Bytes()
}

// ExpectedPadding returns the number of bytes of padding expected after the last header returned by Next()
func (tr *Reader) ExpectedPadding() int64 {
	return tr.pad
}

// expectedPadding computes the padding that follows the data section of the
// entry hdr, which Next has just returned.
func (tr *Reader) expectedPadding(hdr *Header) int64 {
	switch hdr.Typeflag {
	case TypeXGlobalHeader:
		// Next has consumed the global header's records; only their padding
		// remains.
		return padding(tr.src.pos)
	case TypeLink, TypeSymlink, TypeChar, TypeBlock, TypeDir, TypeFifo:
		return 0 // header-only types have no data section
	}
	if !isSparse(hdr) {
		return padding(hdr.Size)
	}
	// For sparse files, hdr.Size is the logical size; the padding depends on
	// the size of the data stored in the archive, which is what the raw
	// header records.
	if s, ok := hdr.PAXRecords["size"]; ok {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return padding(n)
		}
	}
	if tr.src.haveHdr {
		if n, ok := parseSize(tr.src.hdr[124:136]); ok {
			return padding(n)
		}
	}
	return padding(hdr.Size)
}

func padding(n int64) int64 {
	return -n & (blockSize - 1)
}

// isSparse reports whether hdr describes a GNU sparse file in any format.
func isSparse(hdr *Header) bool {
	if hdr.Typeflag == TypeGNUSparse {
		return true
	}
	for k := range hdr.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// parseSize parses a numeric header field, in octal or GNU base-256.
func parseSize(b []byte) (int64, bool) {
	if len(b) > 0 && b[0]&0x80 != 0 {
		var n int64
		for i, c := range b {
			if i == 0 {
				c &= 0x7f
			}
			if n > (1<<63-1)>>8 {
				return 0, false
			}
			n = n<<8 | int64(c)
		}
		return n, true
	}
	s := strings.Trim(string(b), " \x00")
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 8, 64)
	return n, err == nil
}

// accountingReader sits between archive/tar and the source. It tracks the
// stream position, keeps the bytes consumed during Next when RawAccounting is
// enabled, and remembers the last block read during Next that carries a
// valid tar header checksum (the header of the returned entry).
type accountingReader struct {
	r      io.Reader
	owner  *Reader
	inNext bool
	pos    int64
	raw    bytes.Buffer

	blk     [blockSize]byte // block being assembled at the current position
	hdr     [blockSize]byte // last valid header block seen during Next
	haveHdr bool
}

func (a *accountingReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 && a.inNext {
		if a.owner.RawAccounting {
			a.raw.Write(p[:n])
		}
		a.trackBlocks(p[:n])
	}
	a.pos += int64(n)
	return n, err
}

// trackBlocks assembles block-aligned blocks from b, which starts at a.pos.
func (a *accountingReader) trackBlocks(b []byte) {
	pos := a.pos
	for len(b) > 0 {
		off := int(pos % blockSize)
		c := copy(a.blk[off:], b)
		b = b[c:]
		pos += int64(c)
		if off+c == blockSize && validChecksum(&a.blk) {
			a.hdr = a.blk
			a.haveHdr = true
		}
	}
}

// validChecksum reports whether blk is a tar header with a correct checksum.
func validChecksum(blk *[blockSize]byte) bool {
	want, ok := parseSize(blk[148:156])
	if !ok || blk[148] == 0 {
		return false
	}
	var unsigned, signed int64
	for i, c := range blk {
		if i >= 148 && i < 156 {
			c = ' '
		}
		unsigned += int64(c)
		signed += int64(int8(c))
	}
	return want == unsigned || want == signed
}
