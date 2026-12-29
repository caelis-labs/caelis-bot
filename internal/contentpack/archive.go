package contentpack

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func ReadArchive(b []byte) (*Pack, error) {
	if len(b) > MaxPack {
		return nil, errors.New("archive exceeds 64 MiB")
	}
	z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if e != nil {
		return nil, e
	}
	if len(z.File) > MaxFiles+1 {
		return nil, errors.New("too many archive entries")
	}
	p := &Pack{Files: map[string][]byte{}}
	seen := map[string]bool{}
	var total uint64
	var manifest []byte
	for _, f := range z.File {
		key := strings.ToLower(f.Name)
		if !validPath(f.Name) || seen[key] || !f.Mode().IsRegular() || (f.Method != zip.Store && f.Method != zip.Deflate) {
			return nil, errors.New("invalid, duplicate or non-regular archive entry")
		}
		seen[key] = true
		limit := uint64(MaxFile)
		if f.Name == "manifest.json" {
			limit = 65536
		}
		total += f.UncompressedSize64
		if f.UncompressedSize64 > limit || total > MaxPack {
			return nil, errors.New("unpacked content limit")
		}
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		data, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		r.Close()
		if e != nil {
			return nil, e
		}
		if uint64(len(data)) != f.UncompressedSize64 {
			return nil, errors.New("archive size mismatch")
		}
		if f.Name == "manifest.json" {
			manifest = data
		} else {
			p.Files[f.Name] = data
		}
	}
	if e = StrictJSON(manifest, &p.Manifest); e != nil {
		return nil, fmt.Errorf("manifest: %w", e)
	}
	return p, Verify(p)
}
func readRegular(name string, limit int64) ([]byte, error) {
	info, e := os.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected bounded regular file")
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !os.SameFile(info, actual) {
		return nil, errors.New("file changed during open")
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("file limit")
	}
	return b, e
}
func ReadFile(name string) (*Pack, []byte, error) {
	b, e := readRegular(name, MaxPack)
	if e != nil {
		return nil, nil, e
	}
	if bytes.HasPrefix(b, []byte("glTF")) {
		if len(b) > MaxFile {
			return nil, nil, errors.New("model too large")
		}
		item, err := inspectItem(b)
		if err != nil {
			return nil, nil, err
		}
		item.Path = "model.glb"
		return &Pack{Manifest: Manifest{Release: item.Release, Schema: 1, Items: []Item{item}}, Files: map[string][]byte{item.Path: b}}, b, nil
	}
	p, e := ReadArchive(b)
	return p, b, e
}
