//go:build js && wasm

package main

import (
	"path"
	"slices"
	"strings"
	"syscall/js"
	"time"
)

// Only use known download types for object URLs. Other attachments keep their
// filenames and download as binary data.
var downloadFormats = []struct {
	mime string
	exts []string
}{
	{"image/jpeg", []string{".jpg", ".jpeg", ".jpe", ".jfif"}},
	{"image/png", []string{".png"}},
	{"image/gif", []string{".gif"}},
	{"image/webp", []string{".webp"}},
	{"image/avif", []string{".avif"}},
	{"image/heic", []string{".heic"}},
	{"image/heif", []string{".heif"}},
	{"image/bmp", []string{".bmp"}},
	{"image/tiff", []string{".tiff", ".tif"}},
	{"video/mp4", []string{".mp4", ".m4v"}},
	{"video/webm", []string{".webm"}},
	{"video/ogg", []string{".ogv", ".ogg"}},
	{"audio/mpeg", []string{".mp3", ".mpeg", ".mpga"}},
	{"audio/mp4", []string{".m4a", ".mp4"}},
	{"audio/webm", []string{".weba", ".webm"}},
	{"audio/ogg", []string{".ogg", ".oga", ".opus"}},
	{"audio/wav", []string{".wav"}},
	{"audio/flac", []string{".flac"}},
	{"application/pdf", []string{".pdf"}},
	{"application/zip", []string{".zip"}},
}

func downloadMetadata(title, kind, mime string) (string, string) {
	name := strings.NewReplacer("/", "_", "\\", "_").Replace(title)
	ext := strings.ToLower(path.Ext(name))
	if kind == "text" {
		if name == "" {
			name = "clipboard"
		}
		if ext != ".txt" {
			name += ".txt"
		}
		return name, "text/plain"
	}
	if name == "" {
		name = "clipboard-download"
	}
	mime, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(mime)), ";")
	switch mime {
	case bundleMIME:
		mime = "application/zip"
	case "audio/x-wav", "audio/wave":
		mime = "audio/wav"
	}
	for _, format := range downloadFormats {
		if mime == format.mime {
			if !slices.Contains(format.exts, ext) {
				name += format.exts[0]
			}
			return name, mime
		}
	}
	for _, format := range downloadFormats {
		if slices.Contains(format.exts, ext) {
			return name, format.mime
		}
	}
	return name, "application/octet-stream"
}

func downloadBlob(blob js.Value, title, kind, mime string) {
	name, downloadType := downloadMetadata(title, kind, mime)
	link := element("a", "", "")
	url := browser.Get("URL").Call("createObjectURL", platform.Call("typedBlob", blob, downloadType)).String()
	link.Set("href", url)
	link.Set("download", name)
	link.Call("click")
	time.AfterFunc(time.Second, func() { browser.Get("URL").Call("revokeObjectURL", url) })
}
