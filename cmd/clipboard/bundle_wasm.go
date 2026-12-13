//go:build js && wasm

package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"syscall/js"
	"unicode"
)

const (
	bundleMIME     = "application/vnd.clipboard.media+zip"
	bundleMaxFiles = 32
)

type bundleFile struct {
	name, mime string
	blob       js.Value
}

func bundleFiles(files []js.Value) []bundleFile {
	result := make([]bundleFile, 0, len(files))
	used := make(map[string]bool)
	for _, file := range files {
		name := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
				return '_'
			}
			return r
		}, file.Get("name").String())
		name = strings.Trim(name, " .")
		if name == "" {
			name = "Attachment"
		}
		runes := []rune(name)
		if len(runes) > 250 {
			name = string(runes[:250])
		}
		ext := path.Ext(name)
		base := strings.TrimSuffix(name, ext)
		candidate := name
		for suffix := 2; used[strings.ToLower(candidate)]; suffix++ {
			candidate = fmt.Sprintf("%s (%d)%s", base, suffix, ext)
		}
		used[strings.ToLower(candidate)] = true
		mime := file.Get("type").String()
		if len(mime) > 255 {
			mime = ""
		}
		result = append(result, bundleFile{candidate, mime, file})
	}
	return result
}

func bundleSize(files []bundleFile) int64 {
	const zip32Limit = 1<<32 - 1
	var offset, directory int64
	for _, file := range files {
		size := int64(file.blob.Get("size").Float())
		directory += int64(46 + len(file.name) + len(file.mime))
		if offset >= zip32Limit || size >= zip32Limit {
			directory += 28 // ZIP64 extra field: sizes and local header offset.
		}
		offset += size + int64(46+len(file.name))
		if size >= zip32Limit {
			offset += 8 // ZIP64 data descriptor.
		}
	}
	end := int64(22)
	if offset >= zip32Limit || directory >= zip32Limit {
		end += 76 // ZIP64 end record and locator.
	}
	return offset + directory + end
}

type blobReader struct {
	blob js.Value
	size int64
}

func (r blobReader) ReadAt(p []byte, offset int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if offset < 0 || offset >= r.size {
		return 0, io.EOF
	}
	end := min(r.size, offset+int64(len(p)))
	bytes, err := await(r.blob.Call("slice", float64(offset), float64(end)).Call("arrayBuffer"))
	if err != nil {
		return 0, err
	}
	n := js.CopyBytesToGo(p, browser.Get("Uint8Array").New(bytes))
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type blobWriter struct{ parts js.Value }

func (w blobWriter) Write(p []byte) (int, error) {
	bytes := browser.Get("Uint8Array").New(len(p))
	n := js.CopyBytesToJS(bytes, p)
	// Blob parts can be combined without retaining an additional full-sized JS buffer.
	w.parts.Call("push", browser.Get("Blob").New([]any{bytes}))
	return n, nil
}

func packBundle(files []bundleFile) (js.Value, error) {
	parts := browser.Get("Array").New()
	archive := zip.NewWriter(blobWriter{parts})
	buffer := make([]byte, 1<<20)
	for _, file := range files {
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: file.name, Comment: file.mime, Method: zip.Store})
		if err != nil {
			return undefined, err
		}
		size := int64(file.blob.Get("size").Float())
		reader := blobReader{file.blob, size}
		if _, err = io.CopyBuffer(entry, io.NewSectionReader(reader, 0, size), buffer); err != nil {
			return undefined, err
		}
	}
	if err := archive.Close(); err != nil {
		return undefined, err
	}
	return browser.Get("Blob").New(parts, map[string]any{"type": "application/zip"}), nil
}

func readBundle(blob js.Value) ([]bundleFile, error) {
	size := int64(blob.Get("size").Float())
	archive, err := zip.NewReader(blobReader{blob, size}, size)
	invalid := errors.New("Could not open these attachments. Download the ZIP to open them.")
	if err != nil || len(archive.File) < 2 || len(archive.File) > bundleMaxFiles {
		return nil, invalid
	}
	files := make([]bundleFile, 0, len(archive.File))
	for _, entry := range archive.File {
		offset, err := entry.DataOffset()
		if err != nil || entry.Method != zip.Store || entry.Flags&1 != 0 || entry.FileInfo().IsDir() ||
			offset < 0 || offset > size || entry.UncompressedSize64 != entry.CompressedSize64 ||
			entry.UncompressedSize64 > uint64(size-offset) {
			return nil, invalid
		}
		end := offset + int64(entry.UncompressedSize64)
		files = append(files, bundleFile{entry.Name, entry.Comment, blob.Call("slice", float64(offset), float64(end), entry.Comment)})
	}
	return files, nil
}
