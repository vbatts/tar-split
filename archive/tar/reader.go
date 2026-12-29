package tar

import (
	"archive/tar"
	"bytes"
	"errors"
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
	// archive/tar seeks over skipped payload and padding through
	// accountingReader.Seek, which only allows it while RawAccounting is off.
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

// expectedPadding computes the padding and records the position of
// the next header.
func (tr *Reader) expectedPadding(hdr *Header) int64 {
	a := &tr.src
	switch hdr.Typeflag {
	case TypeXGlobalHeader:
		// The records have already been consumed by Next.
		pad := padding(a.pos)
		a.nextHeader = a.pos + pad
		return pad
	case TypeLink, TypeSymlink, TypeChar, TypeBlock, TypeDir, TypeFifo:
		a.nextHeader = a.pos
		return 0
	}

	// The raw size (or PAX override) is the stored size,
	// not the logical size.
	size := a.headerSize
	if s := hdr.PAXRecords["size"]; s != "" {
		// archive/tar has already validated this value.
		size, _ = strconv.ParseInt(s, 10, 64)
	}

	start := a.headerEnd
	if hdr.Typeflag == TypeGNUSparse {
		// Old GNU sparse extension blocks are not included
		// in the stored size.
		start = a.pos
	}

	// For PAX 1.0, the sparse map is included in the stored size.
	pad := padding(size)
	a.nextHeader = start + size + pad
	return pad
}

func padding(n int64) int64 {
	return -n & (blockSize - 1)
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
	s, _, _ := strings.Cut(strings.Trim(string(b), " \x00"), "\x00")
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

	blk        [blockSize]byte
	nextHeader int64 // offset of next header, or -1 while reading the entry
	headerEnd  int64 // offset immediately after the entry header
	headerSize int64 // stored size from the entry header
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

// Seek lets archive/tar skip unread payload and padding when the source is
// an io.Seeker and RawAccounting is off. With RawAccounting on, the skipped
// bytes must be read so that RawBytes can return the padding, so Seek fails
// and archive/tar falls back to reading and discarding. Only relative seeks,
// the kind archive/tar makes, are supported.
func (a *accountingReader) Seek(offset int64, whence int) (int64, error) {
	s, ok := a.r.(io.Seeker)
	if !ok || a.owner.RawAccounting || whence != io.SeekCurrent {
		return -1, errSeekUnsupported
	}
	n, err := s.Seek(offset, io.SeekCurrent)
	if err != nil {
		return n, err
	}
	a.pos += offset
	return n, nil
}

var errSeekUnsupported = errors.New("tar: seek not supported")

// trackBlocks captures only blocks at known header positions.
func (a *accountingReader) trackBlocks(b []byte) {
	pos := a.pos
	for len(b) > 0 && a.nextHeader >= 0 {
		if pos < a.nextHeader {
			n := min(int64(len(b)), a.nextHeader-pos)
			b = b[n:]
			pos += n
			continue
		}

		offset := pos - a.nextHeader
		if offset >= blockSize {
			a.nextHeader = -1
			return
		}
		off := int(offset)
		n := copy(a.blk[off:], b)
		b = b[n:]
		pos += int64(n)
		if off+n != blockSize {
			continue
		}

		size, ok := parseSize(a.blk[124:136])
		if !ok || size < 0 {
			a.nextHeader = -1
			return // archive/tar reports malformed headers
		}

		switch a.blk[156] {
		case TypeXHeader, TypeGNULongName, TypeGNULongLink:
			// These metadata entries are consumed internally by Next.
			a.nextHeader = pos + size + padding(size)
		default:
			a.headerSize = size
			a.headerEnd = pos
			a.nextHeader = -1
		}
	}
}
