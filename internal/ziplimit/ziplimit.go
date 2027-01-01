// Package ziplimit opens zip files from users without letting a huge
// central directory use a lot of memory. archive/zip reads every entry of
// the central directory into memory as soon as a zip is opened (about 330
// bytes each), whatever the entry count in the directory end record says, so
// a small file listing a million entries costs hundreds of MB before any
// later limit applies. The central directory is counted here first, with
// almost no memory, and the zip refused when it is too big.
package ziplimit

import (
	"archive/zip"
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// ErrTooMany is returned for a zip whose central directory is over the
// limits.
var ErrTooMany = errors.New("the zip file lists too many entries")

// Limit bounds the central directory of a zip.
type Limit struct {
	Entries  int   // entries in the central directory
	DirBytes int64 // bytes of the central directory
}

// Default suits documents, books and comics.
var Default = Limit{Entries: 50000, DirBytes: 32 << 20}

// NewReader is zip.NewReader with the Default limit.
func NewReader(r io.ReaderAt, size int64) (*zip.Reader, error) {
	return Default.NewReader(r, size)
}

// OpenReader is zip.OpenReader with the Default limit.
func OpenReader(name string) (*ReadCloser, error) {
	return Default.OpenReader(name)
}

// NewReader checks the zip's central directory, then opens it.
func (l Limit) NewReader(r io.ReaderAt, size int64) (*zip.Reader, error) {
	if err := l.Check(r, size); err != nil {
		return nil, err
	}
	return zip.NewReader(r, size)
}

// ReadCloser is an open zip file, as zip.ReadCloser.
type ReadCloser struct {
	*zip.Reader
	f *os.File
}

func (rc *ReadCloser) Close() error { return rc.f.Close() }

// OpenReader opens the zip file at name, checking it first.
func (l Limit) OpenReader(name string) (*ReadCloser, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	zr, err := l.NewReader(f, fi.Size())
	if err != nil {
		f.Close()
		return nil, err
	}
	return &ReadCloser{Reader: zr, f: f}, nil
}

const (
	endLen       = 22 // directory end record, without the comment
	end64LocLen  = 20
	end64Len     = 56
	dirHeaderLen = 46
	endSig       = 0x06054b50
	end64LocSig  = 0x07064b50
	end64Sig     = 0x06064b50
	dirHeaderSig = 0x02014b50
)

// Check finds the central directory the way archive/zip does and counts
// its entries, reading no more of it than the limits allow. Files that are
// not zips are left for zip.NewReader to refuse.
//
// A directory size of 0xffff meant a zip64 end up to Go 1.26, and means just
// that size since Go 1.27: both ways of reading it have to be within the
// limits, so that they hold whichever Go built this.
func (l Limit) Check(r io.ReaderAt, size int64) error {
	for _, size64 := range []uint64{0xffff, 0xffffffff} {
		if err := l.check(r, size, size64); err != nil {
			return err
		}
	}
	return nil
}

// check is Check where the directory size size64 announces a zip64 end.
func (l Limit) check(r io.ReaderAt, size int64, size64 uint64) error {
	records, dirSize, dirOffset, endOffset, ok := directoryEnd(r, size, size64)
	if !ok {
		return nil
	}
	if records > uint64(l.Entries) || dirSize > uint64(l.DirBytes) {
		return ErrTooMany
	}
	// archive/zip starts at baseOffset+dirOffset, where baseOffset allows
	// for data before the zip, or at dirOffset when it finds a header
	// there. Count from both.
	base := endOffset - int64(dirSize) - int64(dirOffset)
	if err := l.count(r, size, base+int64(dirOffset)); err != nil {
		return err
	}
	if base > 0 {
		return l.count(r, size, int64(dirOffset))
	}
	return nil
}

// count counts the central directory headers from start. archive/zip keeps
// reading headers until one is not valid, whatever the directory end says,
// so this does the same.
func (l Limit) count(r io.ReaderAt, size, start int64) error {
	if start < 0 || start >= size {
		return nil
	}
	br := bufio.NewReader(io.NewSectionReader(r, start, size-start))
	var h [dirHeaderLen]byte
	var n int
	var bytes int64
	for {
		if _, err := io.ReadFull(br, h[:]); err != nil {
			return nil
		}
		if binary.LittleEndian.Uint32(h[:]) != dirHeaderSig {
			return nil
		}
		v := int64(binary.LittleEndian.Uint16(h[28:])) + int64(binary.LittleEndian.Uint16(h[30:])) + int64(binary.LittleEndian.Uint16(h[32:]))
		if _, err := br.Discard(int(v)); err != nil {
			return nil
		}
		n++
		bytes += dirHeaderLen + v
		if n > l.Entries || bytes > l.DirBytes {
			return ErrTooMany
		}
	}
}

// directoryEnd reads the directory end record (and its zip64 version), as
// archive/zip's readDirectoryEnd does.
func directoryEnd(r io.ReaderAt, size int64, size64 uint64) (records, dirSize, dirOffset uint64, endOffset int64, ok bool) {
	var buf []byte
	for i, bLen := range []int64{1024, 65 * 1024} {
		bLen = min(bLen, size)
		buf = make([]byte, bLen)
		if _, err := r.ReadAt(buf, size-bLen); err != nil && err != io.EOF {
			return
		}
		if p := findEnd(buf); p >= 0 {
			buf = buf[p:]
			endOffset = size - bLen + int64(p)
			break
		}
		if i == 1 || bLen == size {
			return
		}
	}
	le := binary.LittleEndian
	records = uint64(le.Uint16(buf[10:]))
	dirSize = uint64(le.Uint32(buf[12:]))
	dirOffset = uint64(le.Uint32(buf[16:]))
	if records == 0xffff || dirSize == size64 || dirOffset == 0xffffffff {
		if loc := endOffset - end64LocLen; loc >= 0 {
			var b [end64LocLen]byte
			if _, err := r.ReadAt(b[:], loc); err != nil {
				return
			}
			if le.Uint32(b[:]) == end64LocSig && le.Uint32(b[4:]) == 0 && le.Uint32(b[16:]) == 1 {
				p := int64(le.Uint64(b[8:]))
				var e [end64Len]byte
				if p < 0 {
					return
				}
				if _, err := r.ReadAt(e[:], p); err != nil || le.Uint32(e[:]) != end64Sig {
					return
				}
				endOffset = p
				records = le.Uint64(e[32:])
				dirSize = le.Uint64(e[40:])
				dirOffset = le.Uint64(e[48:])
			}
		}
	}
	if dirSize > 1<<63-1 || dirOffset > 1<<63-1 {
		return
	}
	return records, dirSize, dirOffset, endOffset, true
}

func findEnd(b []byte) int {
	for i := len(b) - endLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(b[i:]) == endSig {
			n := int(binary.LittleEndian.Uint16(b[i+endLen-2:]))
			if n+endLen+i > len(b) {
				return -1
			}
			return i
		}
	}
	return -1
}
