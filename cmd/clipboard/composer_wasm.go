//go:build js && wasm

package main

import (
	"errors"
	"strings"
	"syscall/js"
)

func (a *app) bindComposer() {
	listen(node("composer-mode-media"), "change", func(js.Value) { showMediaComposer(true) })
	listen(node("composer-mode-text"), "change", func(js.Value) { showMediaComposer(false) })
	form := node("snippet-form")
	listen(field(form, "text"), "input", func(js.Value) { a.paintTextButton() })
	formSubmit("snippet-form", func(form js.Value) {
		s := a.active
		text := field(form, "text").Get("value").String()
		if s == nil || strings.TrimSpace(text) == "" {
			return
		}
		a.run("vault-message", func() error {
			tier := node("expiry").Get("value").String()
			entry := newItem("text", strings.TrimSpace(field(form, "title").Get("value").String()), tier)
			if entry.Title == "" {
				entry.Excerpt = textExcerpt(text)
			}
			blob := platform.Call("textBlob", text)
			entry.Size = blob.Get("size").Int()
			saved, err := a.saveItem(s, entry, blob)
			if saved {
				form.Call("reset")
				a.notify("Saved.", false)
			}
			return err
		})
	})
	a.bindUpload()
}

func showMediaComposer(media bool) {
	node("composer-mode-media").Set("checked", media)
	node("composer-mode-text").Set("checked", !media)
	node("media-composer").Set("hidden", !media)
	node("snippet-form").Set("hidden", media)
}

func (a *app) resetComposer() {
	showMediaComposer(true)
	a.setFile(undefined)
	node("expiry").Set("value", "7d")
	node("choose-file").Call("removeAttribute", "data-dragging")
	node("snippet-form").Call("reset")
	a.paintTextButton()
}

func (a *app) paintFileButtons() {
	disabled := a.busy || a.selectedFile.IsUndefined()
	node("upload-file").Set("disabled", disabled)
	node("clear-file").Set("disabled", disabled)
}

func (a *app) paintTextButton() {
	text := field(node("snippet-form"), "text").Get("value").String()
	node("upload-text").Set("disabled", a.active == nil || a.busy || strings.TrimSpace(text) == "")
}

func (a *app) setFile(file js.Value) {
	a.selectedFile = file
	selected := !file.IsUndefined()
	node("choose-file").Set("hidden", selected)
	node("paste-file").Set("hidden", selected)
	node("file-selection").Set("hidden", !selected)
	name, size := "", ""
	if selected {
		showMediaComposer(true)
		name = file.Get("name").String()
		storedBytes := asset.Call("encryptedSize", file.Get("size")).Int()
		size = formatSize(int64(storedBytes)) + " encrypted"
	}
	node("file-name").Set("textContent", name)
	node("file-name").Set("title", name)
	node("file-size").Set("textContent", size)
	a.paintFileButtons()
}

func (a *app) chooseFile(files js.Value) {
	if a.active == nil || files.Length() == 0 {
		return
	}
	if files.Length() > 1 {
		a.notify("Choose one file at a time.", true)
		return
	}
	file := files.Index(0)
	if file.Get("size").Float() > fileLimit {
		a.notify("File limit: 256 MiB.", true)
		return
	}
	a.notify("", false)
	a.setFile(file)
}

func (a *app) bindUpload() {
	input := node("file")
	zone := node("choose-file")
	onClick("choose-file", func() { input.Call("click") })
	listen(input, "change", func(js.Value) {
		if !a.busy {
			a.chooseFile(input.Get("files"))
		}
		input.Set("value", "")
	})
	onClick("paste-file", a.pasteFile)
	listen(document, "paste", a.handleFilePaste)
	listen(document, "dragover", func(event js.Value) {
		transfer := event.Get("dataTransfer")
		if transfer.IsNull() || !transfer.Get("types").Call("includes", "Files").Bool() {
			return
		}
		event.Call("preventDefault")
		valid := a.active != nil && !a.busy && zone.Call("contains", event.Get("target")).Bool()
		zone.Call("toggleAttribute", "data-dragging", valid)
		effect := "none"
		if valid {
			effect = "copy"
		}
		transfer.Set("dropEffect", effect)
	})
	listen(zone, "dragleave", func(js.Value) { zone.Call("removeAttribute", "data-dragging") })
	listen(document, "drop", func(event js.Value) {
		zone.Call("removeAttribute", "data-dragging")
		transfer := event.Get("dataTransfer")
		if transfer.IsNull() || !transfer.Get("types").Call("includes", "Files").Bool() {
			return
		}
		event.Call("preventDefault")
		if !a.busy && zone.Call("contains", event.Get("target")).Bool() {
			a.touch()
			a.chooseFile(transfer.Get("files"))
		}
	})
	onClick("clear-file", func() {
		a.setFile(undefined)
		zone.Call("focus", map[string]any{"preventScroll": true})
	})
	onClick("upload-file", a.uploadSelectedFile)
}

func (a *app) pasteFile() {
	s := a.active
	if s == nil || a.busy {
		return
	}
	pending := platform.Call("readClipboardFiles")
	a.run("vault-message", func() error {
		files, err := await(pending)
		if err != nil || s != a.active {
			return err
		}
		if files.Length() == 0 {
			return errors.New("No media on the clipboard.")
		}
		a.chooseFile(files)
		return nil
	})
}

func (a *app) handleFilePaste(event js.Value) {
	if a.active == nil || a.busy || !document.Call("querySelector", "dialog[open]").IsNull() {
		return
	}
	transfer := event.Get("clipboardData")
	if transfer.IsNull() || transfer.IsUndefined() {
		return
	}
	files := transfer.Get("files")
	if files.Length() == 0 {
		files = browser.Get("Array").New()
		items := transfer.Get("items")
		for i := 0; i < items.Length(); i++ {
			part := items.Index(i)
			if part.Get("kind").String() == "file" {
				if file := part.Call("getAsFile"); !file.IsNull() {
					files.Call("push", file)
				}
			}
		}
	}
	if files.Length() > 0 {
		event.Call("preventDefault")
		a.touch()
		a.chooseFile(files)
	}
}

func (a *app) uploadSelectedFile() {
	s, file := a.active, a.selectedFile
	if s == nil || file.IsUndefined() {
		return
	}
	a.run("vault-message", func() error {
		entry := newItem("file", file.Get("name").String(), node("expiry").Get("value").String())
		entry.Size = file.Get("size").Int()
		entry.MIME = file.Get("type").String()
		saved, err := a.saveItem(s, entry, file)
		if saved {
			a.setFile(undefined)
			a.notify("Uploaded.", false)
		}
		return err
	})
}
