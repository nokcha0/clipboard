//go:build js && wasm

package main

import (
	"fmt"
	"math"
	"syscall/js"
)

type mediaGallery struct {
	element, stage, strip, name, counter, previous, next, download js.Value
	files                                                          []bundleFile
	buttons                                                        []js.Value
	listeners                                                      []js.Func
	thumbnails                                                     []string
	current                                                        int
	revision                                                       int
	closed, pdfLoading                                             bool
	mediaURL                                                       string
	pdf                                                            *pdfPreview
}

func newGallery(files []bundleFile, target js.Value) *mediaGallery {
	g := &mediaGallery{
		element:  element("section", "media-gallery", ""),
		stage:    element("div", "gallery-stage", ""),
		strip:    element("div", "gallery-strip", ""),
		name:     element("span", "gallery-name", ""),
		counter:  element("span", "gallery-count", ""),
		previous: iconButton("Previous attachment", "previous"),
		next:     iconButton("Next attachment", "next"),
		download: iconButton("Download attachment", "download"),
		files:    files,
	}
	g.element.Call("setAttribute", "aria-label", "Attachments")
	g.stage.Call("setAttribute", "role", "region")
	g.stage.Call("setAttribute", "aria-label", "Attachment preview")
	g.stage.Set("tabIndex", 0)
	g.previous.Get("classList").Call("add", "gallery-previous", "gallery-nav")
	g.next.Get("classList").Call("add", "gallery-next", "gallery-nav")
	if target.Get("id").String() == "shared-content" {
		g.download.Set("className", "secondary gallery-download")
		g.download.Call("append", element("span", "", "Download file"))
	}
	g.strip.Call("setAttribute", "role", "group")
	g.strip.Call("setAttribute", "aria-label", "Choose attachment")
	meta := element("p", "gallery-meta", "")
	meta.Call("setAttribute", "role", "status")
	meta.Call("append", g.name, g.counter)
	controls := element("div", "gallery-controls", "")
	controls.Call("append", meta, g.download)
	g.element.Call("append", g.stage, g.previous, g.next, controls, g.strip)

	for index, file := range files {
		button := element("button", "gallery-thumbnail", "")
		button.Set("type", "button")
		button.Set("title", file.name)
		button.Call("setAttribute", "aria-label", fmt.Sprintf("%d of %d: %s", index+1, len(files), file.name))
		if previewTag(file.mime) == "img" && file.blob.Get("size").Float() <= 8<<20 {
			image := element("img", "", "")
			image.Set("alt", "")
			image.Set("loading", "lazy")
			image.Set("decoding", "async")
			url := browser.Get("URL").Call("createObjectURL", file.blob).String()
			image.Set("src", url)
			g.thumbnails = append(g.thumbnails, url)
			button.Call("append", image)
		} else {
			button.Set("textContent", galleryFileLabel(file))
		}
		g.strip.Call("append", button)
		g.buttons = append(g.buttons, button)
		g.listeners = append(g.listeners, listen(button, "click", func(js.Value) { g.show(index) }))
	}
	g.listeners = append(g.listeners,
		listen(g.previous, "click", func(js.Value) { g.show(g.current - 1) }),
		listen(g.next, "click", func(js.Value) { g.show(g.current + 1) }),
		listen(g.download, "click", func(js.Value) {
			file := g.files[g.current]
			downloadBlob(file.blob, file.name, "file", file.mime)
		}),
		listen(g.strip, "keydown", g.keydown),
		listen(g.stage, "keydown", func(event js.Value) {
			if !event.Get("target").Equal(g.stage) {
				return
			}
			switch event.Get("key").String() {
			case "ArrowLeft":
				event.Call("preventDefault")
				g.show(g.current - 1)
			case "ArrowRight":
				event.Call("preventDefault")
				g.show(g.current + 1)
			}
		}),
	)
	g.bindSwipe()
	target.Call("append", g.element)
	g.show(0)
	return g
}

func (g *mediaGallery) bindSwipe() {
	var pointerID, revision int
	var startX, startY float64
	tracking, previewDrag := false, false
	g.listeners = append(g.listeners,
		listen(g.stage, "pointerdown", func(event js.Value) {
			kind := event.Get("pointerType").String()
			if kind != "touch" && kind != "pen" {
				return
			}
			tracking = false
			g.clearSwipePreview()
			if !event.Get("isPrimary").Bool() || event.Get("button").Int() != 0 {
				return
			}
			target := event.Get("target")
			if !target.Call("closest", "button, input, select, textarea, a, audio").IsNull() {
				return
			}
			y := event.Get("clientY").Float()
			video := target.Call("closest", "video")
			// Leave the native video controls' bottom edge available for scrubbing.
			if !video.IsNull() && y >= video.Call("getBoundingClientRect").Get("bottom").Float()-56 {
				return
			}
			pointerID = event.Get("pointerId").Int()
			revision = g.revision
			startX, startY = event.Get("clientX").Float(), y
			tracking = true
			previewDrag = !g.stage.Call("querySelector", "img, video").IsNull() &&
				browser.Call("matchMedia", "(prefers-reduced-motion: no-preference)").Get("matches").Bool()
		}),
		listen(g.stage, "pointermove", func(event js.Value) {
			if !tracking || !previewDrag || revision != g.revision || event.Get("pointerId").Int() != pointerID {
				return
			}
			dx := event.Get("clientX").Float() - startX
			dy := event.Get("clientY").Float() - startY
			if !g.stage.Call("hasAttribute", "data-swiping").Bool() {
				if math.Abs(dx) < 10 || math.Abs(dx) < 1.35*math.Abs(dy) {
					return
				}
				g.stage.Call("setAttribute", "data-swiping", "")
			}
			limit := 36.0
			if (dx > 0 && g.current == 0) || (dx < 0 && g.current == len(g.files)-1) {
				limit = 12
			}
			offset := max(-limit, min(limit, dx*0.3))
			g.stage.Get("style").Call("setProperty", "--gallery-drag", fmt.Sprintf("%.1fpx", offset))
		}),
		listen(g.stage, "pointerup", func(event js.Value) {
			if !tracking || event.Get("pointerId").Int() != pointerID {
				return
			}
			tracking = false
			g.clearSwipePreview()
			dx := event.Get("clientX").Float() - startX
			dy := event.Get("clientY").Float() - startY
			if revision != g.revision || math.Abs(dx) < 48 || math.Abs(dx) < 1.35*math.Abs(dy) {
				return
			}
			event.Call("preventDefault")
			if dx < 0 {
				g.show(g.current + 1)
			} else {
				g.show(g.current - 1)
			}
		}),
		listen(g.stage, "pointercancel", func(event js.Value) {
			if event.Get("pointerId").Int() == pointerID {
				tracking = false
				g.clearSwipePreview()
			}
		}),
	)
}

func (g *mediaGallery) clearSwipePreview() {
	g.stage.Call("removeAttribute", "data-swiping")
	g.stage.Get("style").Call("removeProperty", "--gallery-drag")
}

func galleryFileLabel(file bundleFile) string {
	if isPDF(file.name, file.mime) {
		return "PDF"
	}
	switch previewTag(file.mime) {
	case "img":
		return "Photo"
	case "video":
		return "Video"
	case "audio":
		return "Audio"
	default:
		return "File"
	}
}

func (g *mediaGallery) keydown(event js.Value) {
	index := g.current
	switch event.Get("key").String() {
	case "ArrowLeft":
		index--
	case "ArrowRight":
		index++
	case "Home":
		index = 0
	case "End":
		index = len(g.files) - 1
	default:
		return
	}
	event.Call("preventDefault")
	g.show(index)
	g.buttons[g.current].Call("focus", map[string]any{"preventScroll": true})
}

func (g *mediaGallery) show(index int) {
	if g.closed || index < 0 || index >= len(g.files) || (g.revision > 0 && g.current == index) {
		return
	}
	g.clearStage()
	if g.revision > 0 {
		direction := "forward"
		if index < g.current {
			direction = "backward"
		}
		g.stage.Get("dataset").Set("direction", direction)
	}
	g.current = index
	g.revision++
	file := g.files[index]
	g.name.Set("textContent", file.name)
	g.name.Set("title", file.name)
	g.counter.Set("textContent", fmt.Sprintf("%d / %d", index+1, len(g.files)))
	g.previous.Call("setAttribute", "aria-disabled", fmt.Sprint(index == 0))
	g.next.Call("setAttribute", "aria-disabled", fmt.Sprint(index == len(g.files)-1))
	g.download.Set("title", "Download "+file.name)
	label := "Download " + file.name
	if g.download.Get("classList").Call("contains", "gallery-download").Bool() {
		label = "Download file: " + file.name
	}
	g.download.Call("setAttribute", "aria-label", label)
	for i, button := range g.buttons {
		if i == index {
			button.Call("setAttribute", "aria-current", "true")
			button.Set("tabIndex", 0)
		} else {
			button.Call("removeAttribute", "aria-current")
			button.Set("tabIndex", -1)
		}
	}
	button := g.buttons[index]
	stripBounds := g.strip.Call("getBoundingClientRect")
	buttonBounds := button.Call("getBoundingClientRect")
	if start := buttonBounds.Get("left").Float() - stripBounds.Get("left").Float(); start < 0 {
		g.strip.Call("scrollBy", start, 0)
	} else if end := buttonBounds.Get("right").Float() - stripBounds.Get("right").Float(); end > 0 {
		g.strip.Call("scrollBy", end, 0)
	}
	if isPDF(file.name, file.mime) {
		g.stage.Call("append", element("p", "file-view-note", "Loading PDF…"))
		g.openPDF()
	} else if tag := previewTag(file.mime); tag != "" {
		media, url := viewMedia(tag, file.name, file.mime, file.blob)
		g.mediaURL = url
		g.stage.Call("append", media)
	} else {
		g.stage.Call("append", element("p", "file-view-note", "Download this attachment to open it."))
	}
}

func (g *mediaGallery) openPDF() {
	if g.pdfLoading {
		return
	}
	g.pdfLoading = true
	file, revision := g.files[g.current], g.revision
	go func() {
		viewer, err := openPDF(file.blob, g.stage)
		g.pdfLoading = false
		if g.closed || revision != g.revision {
			if err == nil {
				viewer.close()
			}
			if !g.closed && isPDF(g.files[g.current].name, g.files[g.current].mime) {
				g.openPDF()
			}
			return
		}
		if err != nil {
			g.stage.Call("replaceChildren", element("p", "file-view-note", err.Error()))
			return
		}
		g.pdf = viewer
		g.stage.Call("replaceChildren", viewer.element)
	}()
}

func (g *mediaGallery) clearStage() {
	g.clearSwipePreview()
	if g.pdf != nil {
		g.pdf.close()
		g.pdf = nil
	}
	if g.mediaURL != "" {
		if media := g.stage.Call("querySelector", "video, audio"); !media.IsNull() {
			media.Call("pause")
			media.Call("removeAttribute", "src")
			media.Call("load")
		}
		browser.Get("URL").Call("revokeObjectURL", g.mediaURL)
		g.mediaURL = ""
	}
	g.stage.Call("replaceChildren")
	g.stage.Set("scrollTop", 0)
}

func (g *mediaGallery) close() {
	g.closed = true
	g.clearStage()
	for _, url := range g.thumbnails {
		browser.Get("URL").Call("revokeObjectURL", url)
	}
	for _, listener := range g.listeners {
		listener.Release()
	}
	g.files = nil
}
