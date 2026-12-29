// Package tar is a thin wrapper around the standard library's archive/tar.
//
// It exists so that callers can get at the raw bytes of a tar stream that
// surround each file's payload (headers, extended headers and padding), which
// is what tar-split needs in order to reassemble an archive bit-for-bit. See
// [Reader.RawAccounting] and [Reader.RawBytes].
//
// This package used to carry a fork of archive/tar. Every type, constant and
// function other than [Reader] is now an alias of its standard-library
// counterpart, so values such as a [*Header] can be passed directly between
// this package and archive/tar, and parsing fixes arrive with each Go release.
package tar

import (
	"archive/tar"
	"io"
	"io/fs"
)

// Header is an alias of [tar.Header].
type Header = tar.Header

// Format is an alias of [tar.Format].
type Format = tar.Format

// Writer is an alias of [tar.Writer].
type Writer = tar.Writer

// Type flags for [tar.Header.Typeflag]. See [archive/tar].
const (
	TypeReg  = tar.TypeReg
	TypeRegA = tar.TypeRegA //nolint:staticcheck // Deprecated, kept for compatibility.

	TypeLink    = tar.TypeLink
	TypeSymlink = tar.TypeSymlink
	TypeChar    = tar.TypeChar
	TypeBlock   = tar.TypeBlock
	TypeDir     = tar.TypeDir
	TypeFifo    = tar.TypeFifo

	TypeCont          = tar.TypeCont
	TypeXHeader       = tar.TypeXHeader
	TypeXGlobalHeader = tar.TypeXGlobalHeader
	TypeGNUSparse     = tar.TypeGNUSparse
	TypeGNULongName   = tar.TypeGNULongName
	TypeGNULongLink   = tar.TypeGNULongLink
)

// Formats for Header.Format. See [archive/tar].
const (
	FormatUnknown = tar.FormatUnknown
	FormatUSTAR   = tar.FormatUSTAR
	FormatPAX     = tar.FormatPAX
	FormatGNU     = tar.FormatGNU
)

// Errors returned by [Reader] and [Writer].
// These are the same error values as in [archive/tar].
var (
	ErrHeader          = tar.ErrHeader
	ErrWriteTooLong    = tar.ErrWriteTooLong
	ErrFieldTooLong    = tar.ErrFieldTooLong
	ErrWriteAfterClose = tar.ErrWriteAfterClose
	ErrInsecurePath    = tar.ErrInsecurePath
)

// NewWriter creates a new Writer writing to w. See archive/tar.NewWriter.
func NewWriter(w io.Writer) *Writer {
	return tar.NewWriter(w)
}

// FileInfoNames is an alias of [tar.FileInfoNames].
type FileInfoNames = tar.FileInfoNames

// FileInfoHeader creates a partially-populated Header from fi.
// See [tar.FileInfoHeader].
func FileInfoHeader(fi fs.FileInfo, link string) (*Header, error) {
	return tar.FileInfoHeader(fi, link)
}
