//go:build js && wasm

package main

import (
	"strings"
	"syscall/js"
)

func dismissOnBackdrop(dialog js.Value) {
	outside := func(event js.Value) bool {
		if !event.Get("target").Equal(dialog) {
			return false
		}
		bounds := dialog.Call("getBoundingClientRect")
		x, y := event.Get("clientX").Float(), event.Get("clientY").Float()
		return x < bounds.Get("left").Float() || x >= bounds.Get("right").Float() ||
			y < bounds.Get("top").Float() || y >= bounds.Get("bottom").Float()
	}
	startedOutside := false
	listen(dialog, "pointerdown", func(event js.Value) { startedOutside = outside(event) })
	listen(dialog, "click", func(event js.Value) {
		if startedOutside && outside(event) {
			dialog.Call("close")
		}
		startedOutside = false
	})
}

func (a *app) bindFullView() {
	dialog := node("preview-dialog")
	dismissOnBackdrop(dialog)
	listen(dialog, "close", func(js.Value) {
		if !dialog.Get("open").Bool() {
			a.clearPreview()
		}
	})
	onClick("share-preview", func() {
		if a.active != nil && a.previewEntry.ID != "" {
			a.share(a.active, a.previewEntry)
		}
	})
	listen(node("text-format"), "change", func(js.Value) {
		a.renderFullText()
		message("preview-message", "", false)
	})
	onClick("copy-preview", func() {
		text, id := a.previewText, a.previewEntry.ID
		pending := platform.Call("copy", text)
		go func() {
			_, err := await(pending)
			if !dialog.Get("open").Bool() || a.previewEntry.ID != id {
				return
			}
			if err != nil {
				message("preview-message", "Could not copy.", true)
			} else {
				message("preview-message", "Copied.", false)
			}
		}()
	})
}

func textFormatLabel(format string) string {
	switch format {
	case "markdown":
		return "Markdown"
	case "code":
		return "Code"
	default:
		return "Plain text"
	}
}

func codeBlock(text, language, filename string) js.Value {
	template := element("template", "", "")
	template.Set("innerHTML", renderCode(text, language, filename))
	content := template.Get("content")
	numbers := content.Call("querySelectorAll", ".ln")
	for i := 0; i < numbers.Length(); i++ {
		numbers.Index(i).Call("setAttribute", "aria-hidden", "true")
	}
	return content
}

func (a *app) renderFullText() {
	format := node("text-format").Get("value").String()
	if format == "auto" {
		format = a.previewFormat
	}
	renderFormattedText(node("preview-content"), a.previewText, a.previewFile, format)
}

func renderFormattedText(target js.Value, text, filename, format string) {
	target.Get("dataset").Set("format", format)
	target.Set("scrollTop", 0)
	target.Set("scrollLeft", 0)

	if format == "markdown" {
		markup, err := renderMarkdown(text)
		if err == nil {
			template := element("template", "", "")
			template.Set("innerHTML", markup)
			fragment := template.Get("content")
			// Avoid making requests for image URLs embedded in stored text.
			images := fragment.Call("querySelectorAll", "img")
			for i := 0; i < images.Length(); i++ {
				image := images.Index(i)
				image.Call("replaceWith", image.Get("alt").String())
			}
			blocks := fragment.Call("querySelectorAll", "pre > code")
			for i := 0; i < blocks.Length(); i++ {
				block := blocks.Index(i)
				language := strings.TrimPrefix(block.Get("className").String(), "language-")
				block.Get("parentElement").Call("replaceWith", codeBlock(block.Get("textContent").String(), language, ""))
			}
			article := element("article", "markdown-text", "")
			article.Call("append", fragment)
			target.Call("replaceChildren", article)
			return
		}
	}
	if format == "code" {
		language := ""
		if source, hint, fenced := fencedCode(text); fenced {
			text = source
			language = hint
		}
		target.Call("replaceChildren", codeBlock(text, language, filename))
		return
	}
	target.Call("replaceChildren", element("pre", "snippet-text", text))
}
