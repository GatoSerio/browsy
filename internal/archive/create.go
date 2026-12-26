package archive

import (
	"archive/tar"
	"archive/zip"
	"context"
	"github.com/klauspost/compress/flate"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/gzip"
)

// already-compressed formats are stored in zips as they are.
var stored = map[string]bool{}

func init() {
	for _, e := range strings.Fields("jpg jpeg png gif webp avif heic heif mp4 m4v mov mkv webm avi mp3 m4a aac ogg opus flac zip rar 7z gz tgz bz2 xz zst docx xlsx pptx odt ods odp epub pdf") {
		stored["."+e] = true
	}
}

// CreateFormats are the formats Create can write.
var CreateFormats = map[string]string{"zip": ".zip", "tar.gz": ".tar.gz"}

// Create writes items (absolute paths, stored under names) to w as a zip or
// tar.gz. Symlinks and special files are skipped, so nothing outside the
// items gets in.
func Create(ctx context.Context, w io.Writer, format string, items, names []string, prog Progress) error {
	switch format {
	case "zip":
		zw := zip.NewWriter(w)
		zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, flate.DefaultCompression)
		})
		err := walkItems(ctx, items, names, func(p, name string, info fs.FileInfo) error {
			hdr, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			hdr.Name = name
			if info.IsDir() {
				hdr.Name += "/"
				_, err := zw.CreateHeader(hdr)
				return err
			}
			hdr.Method = zip.Deflate
			if stored[strings.ToLower(filepath.Ext(name))] {
				hdr.Method = zip.Store
			}
			dst, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			return copyFile(ctx, dst, p, prog)
		})
		if err != nil {
			return err
		}
		return zw.Close()
	case "tar.gz":
		gz, _ := gzip.NewWriterLevel(w, gzip.DefaultCompression)
		tw := tar.NewWriter(gz)
		err := walkItems(ctx, items, names, func(p, name string, info fs.FileInfo) error {
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = name
			hdr.Uname, hdr.Gname = "", ""
			if info.IsDir() {
				hdr.Name += "/"
				return tw.WriteHeader(hdr)
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			return copyFile(ctx, tw, p, prog)
		})
		if err != nil {
			return err
		}
		if err := tw.Close(); err != nil {
			return err
		}
		return gz.Close()
	}
	return ErrUnsupported
}

func walkItems(ctx context.Context, items, names []string, fn func(p, name string, info fs.FileInfo) error) error {
	for i, item := range items {
		err := filepath.WalkDir(item, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !d.Type().IsRegular() && !d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(item, p)
			return fn(p, path.Join(names[i], filepath.ToSlash(rel)), info)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(ctx context.Context, dst io.Writer, p string, prog Progress) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 256<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			if prog != nil {
				prog(int64(n), false)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if prog != nil {
		prog(0, true)
	}
	return nil
}
