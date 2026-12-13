//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"syscall/js"
)

type pdfPage struct {
	element, canvas js.Value
	failed          bool
}

type pdfPreview struct {
	element, toolbar, field, status, pagesElement, scrollRoot, engine js.Value
	pages                                                             []pdfPage
	rendered                                                          map[int]struct{}
	cleanup                                                           []func()
	frameCallback                                                     js.Func
	frame, current                                                    int
	editing, rendering, closed                                        bool
}

func openPDF(file, scrollRoot js.Value) (*pdfPreview, error) {
	engine, err := await(platform.Call("loadPDF", file))
	if err != nil {
		return nil, err
	}
	count := engine.Get("pageCount").Float()
	if !(count >= 1 && count <= maxPDFPages && count == math.Trunc(count)) {
		engine.Call("close")
		return nil, errors.New("Could not preview this PDF. Download to open.")
	}

	view := &pdfPreview{
		element: element("div", "pdf-preview", ""), toolbar: element("form", "pdf-toolbar", ""),
		field: element("input", "", ""), status: element("span", "pdf-status", ""),
		pagesElement: element("div", "pdf-pages", ""), scrollRoot: scrollRoot, engine: engine,
		pages: make([]pdfPage, int(count)), rendered: make(map[int]struct{}),
	}
	view.toolbar.Call("setAttribute", "aria-label", "PDF navigation")
	view.field.Set("type", "text")
	view.field.Set("inputMode", "numeric")
	view.field.Set("autocomplete", "off")
	view.field.Set("value", "1")
	pageCount := strconv.Itoa(len(view.pages))
	total := "of " + pageCount
	view.field.Call("setAttribute", "aria-description", total)
	view.field.Get("style").Call("setProperty", "--pdf-page-digits", strconv.Itoa(len(pageCount)))
	label := element("label", "", "Page")
	label.Call("append", view.field)
	jump := element("button", "secondary", "Go")
	jump.Set("type", "submit")
	jump.Call("setAttribute", "aria-label", "Go to page")
	dark := element("button", "secondary pdf-theme", "Dark")
	dark.Set("type", "button")
	dark.Call("setAttribute", "aria-label", "Dark PDF preview")
	dark.Call("setAttribute", "aria-pressed", "true")
	view.status.Call("setAttribute", "role", "status")
	view.toolbar.Call("append", label, element("span", "", total), jump, dark, view.status)
	view.element.Call("append", view.toolbar, view.pagesElement)

	pages := document.Call("createDocumentFragment")
	for i := range view.pages {
		view.pages[i].element = element("div", "pdf-page", "")
		pages.Call("append", view.pages[i].element)
	}
	view.pagesElement.Call("append", pages)
	if err := view.render(0); err != nil {
		view.close()
		return nil, errors.New("Could not preview this PDF. Download to open.")
	}
	view.bind(dark)
	return view, nil
}

func (v *pdfPreview) bind(dark js.Value) {
	add := func(target js.Value, name string, handler func(js.Value)) {
		callback := listen(target, name, handler)
		v.cleanup = append(v.cleanup, func() {
			target.Call("removeEventListener", name, callback)
			callback.Release()
		})
	}
	add(dark, "click", func(js.Value) {
		dark.Call("setAttribute", "aria-pressed", strconv.FormatBool(dark.Call("getAttribute", "aria-pressed").String() != "true"))
	})
	add(v.field, "input", func(js.Value) {
		v.editing = true
		v.status.Set("textContent", "")
	})
	add(v.toolbar, "submit", func(event js.Value) {
		event.Call("preventDefault")
		page, ok := pdfPageNumber(v.field.Get("value").String(), len(v.pages))
		if !ok {
			v.status.Set("textContent", fmt.Sprintf("Enter a page from 1 to %d.", len(v.pages)))
			return
		}
		v.status.Set("textContent", "")
		v.editing = false
		v.setCurrent(page - 1)
		y := v.pages[v.current].element.Call("getBoundingClientRect").Get("top").Float()
		top := v.scrollRoot.Call("getBoundingClientRect").Get("top").Float()
		v.scrollRoot.Call("scrollBy", map[string]any{"top": y - top - v.toolbar.Get("offsetHeight").Float(), "behavior": "instant"})
		v.schedule()
	})
	v.frameCallback = js.FuncOf(func(js.Value, []js.Value) any {
		v.frame = 0
		if !v.closed {
			v.update()
		}
		return nil
	})
	v.cleanup = append(v.cleanup, v.frameCallback.Release)
	add(v.scrollRoot, "scroll", func(js.Value) { v.schedule() })
	resize := js.FuncOf(func(js.Value, []js.Value) any { v.schedule(); return nil })
	observer := browser.Get("ResizeObserver").New(resize)
	for _, target := range []js.Value{v.pagesElement, v.toolbar, v.scrollRoot} {
		observer.Call("observe", target)
	}
	v.cleanup = append(v.cleanup, func() {
		observer.Call("disconnect")
		resize.Release()
	})
}

func (v *pdfPreview) schedule() {
	if !v.closed && v.frame == 0 {
		v.frame = browser.Call("requestAnimationFrame", v.frameCallback).Int()
	}
}

func (v *pdfPreview) setCurrent(index int) {
	if index != v.current && !v.toolbar.Call("contains", document.Get("activeElement")).Bool() {
		v.editing = false
	}
	v.current = index
	if !v.editing {
		v.field.Set("value", strconv.Itoa(index+1))
	}
}

func (v *pdfPreview) update() {
	if !v.element.Get("isConnected").Bool() || v.pagesElement.Get("offsetWidth").Int() == 0 {
		return
	}
	pageAt := func(offset float64) int {
		return pdfPageAt(len(v.pages), offset, func(index int) float64 {
			page := v.pages[index].element
			return page.Get("offsetTop").Float() + page.Get("offsetHeight").Float()
		})
	}
	top := max(0, v.toolbar.Call("getBoundingClientRect").Get("bottom").Float()-v.pagesElement.Call("getBoundingClientRect").Get("top").Float())
	height := v.scrollRoot.Get("clientHeight").Float()
	candidate := pageAt(top + 1)
	remaining := v.scrollRoot.Get("scrollHeight").Float() - height - v.scrollRoot.Get("scrollTop").Float()
	current := candidate
	if top > 0 && remaining <= 1 {
		current = len(v.pages) - 1
	}
	v.setCurrent(current)

	// Keep a small window of canvases and just one worker render in flight.
	first := max(0, candidate-1)
	last := min(len(v.pages)-1, max(current+1, pageAt(top+height)))
	for index := range v.rendered {
		if index < first || index > last {
			v.release(index)
		}
	}
	if v.rendering {
		return
	}
	pending := func(index int) bool { return v.pages[index].canvas.IsUndefined() && !v.pages[index].failed }
	next := current
	if !pending(next) {
		for next = first; next <= last && !pending(next); next++ {
		}
	}
	if next > last {
		return
	}
	v.rendering = true
	go func() {
		if err := v.render(next); err != nil && !v.closed {
			v.pages[next].failed = true
			note := fmt.Sprintf("Could not preview page %d. Download to open.", next+1)
			v.pages[next].element.Call("append", element("p", "file-view-note", note))
		}
		v.rendering = false
		v.schedule()
	}()
}

func (v *pdfPreview) render(index int) error {
	if v.closed {
		return nil
	}
	canvas := element("canvas", "", "")
	canvas.Call("setAttribute", "role", "img")
	canvas.Call("setAttribute", "aria-label", fmt.Sprintf("PDF page %d of %d", index+1, len(v.pages)))
	scale := js.FuncOf(func(_ js.Value, args []js.Value) any { return pdfRenderScale(args[0].Float(), args[1].Float()) })
	defer scale.Release()
	_, err := await(v.engine.Call("render", index, canvas, scale))
	if err != nil || v.closed {
		return err
	}
	page := &v.pages[index]
	dimensions := fmt.Sprintf("%d / %d", canvas.Get("width").Int(), canvas.Get("height").Int())
	page.element.Get("style").Set("aspectRatio", dimensions)
	page.element.Call("append", canvas)
	page.canvas = canvas
	v.rendered[index] = struct{}{}
	return nil
}

func (v *pdfPreview) release(index int) {
	page := &v.pages[index]
	page.canvas.Set("width", 0)
	page.canvas.Set("height", 0)
	page.canvas.Call("remove")
	page.canvas = undefined
	delete(v.rendered, index)
}

func (v *pdfPreview) close() {
	if v.closed {
		return
	}
	v.closed = true
	browser.Call("cancelAnimationFrame", v.frame)
	for _, cleanup := range v.cleanup {
		cleanup()
	}
	for index := range v.rendered {
		v.release(index)
	}
	v.engine.Call("close")
}
