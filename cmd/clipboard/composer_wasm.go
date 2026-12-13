//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall/js"
	"unicode/utf16"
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
		a.run("composer-message", func() error {
			tier := node("expiry").Get("value").String()
			entry := newItem("text", strings.TrimSpace(field(form, "title").Get("value").String()), tier)
			if entry.Title == "" {
				entry.Excerpt = textExcerpt(text)
			}
			blob := platform.Call("textBlob", text)
			entry.Size = int64(blob.Get("size").Float())
			saved, err := a.saveItem(s, entry, blob)
			if saved {
				form.Call("reset")
				toastMessage("composer-message", "Saved.", false)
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
	a.setFiles(nil)
	node("expiry").Set("value", "7d")
	node("choose-file").Call("removeAttribute", "data-dragging")
	node("file-selection").Call("removeAttribute", "data-dragging")
	node("snippet-form").Call("reset")
	a.paintTextButton()
}

func (a *app) keepComposerDraft() {
	form := node("snippet-form")
	a.pendingDraft = composerDraft{
		salt: a.active.salt, files: a.selectedFiles,
		title: field(form, "title").Get("value").String(), text: field(form, "text").Get("value").String(),
		tier: node("expiry").Get("value").String(), media: node("composer-mode-media").Get("checked").Bool(),
		compress: node("compress-upload").Get("checked").Bool(),
	}
}

func (a *app) restoreComposerDraft(s *session) {
	draft := a.pendingDraft
	a.pendingDraft = composerDraft{}
	if draft.salt != s.salt {
		return
	}
	form := node("snippet-form")
	field(form, "title").Set("value", draft.title)
	field(form, "text").Set("value", draft.text)
	node("expiry").Set("value", draft.tier)
	a.setFiles(draft.files)
	node("compress-upload").Set("checked", draft.compress)
	showMediaComposer(draft.media)
	if len(draft.files) > 0 {
		message("composer-message", "Draft restored. Select Upload to try again.", false)
	}
}

func (a *app) paintFileButtons() {
	disabled := a.busy || len(a.selectedFiles) == 0
	node("upload-file").Set("disabled", disabled)
	node("clear-file").Set("disabled", disabled)
}

func (a *app) paintTextButton() {
	text := field(node("snippet-form"), "text").Get("value").String()
	node("upload-text").Set("disabled", a.active == nil || a.busy || strings.TrimSpace(text) == "")
}

func (a *app) setFiles(files []js.Value) {
	a.selectedFiles = files
	selected := len(files) > 0
	picker := node("choose-file")
	moveFocus := selected && document.Get("activeElement").Equal(picker)
	picker.Set("hidden", selected)
	node("file-selection").Set("hidden", !selected)
	list := node("selected-files")
	list.Call("replaceChildren")
	list.Set("hidden", len(files) < 2)
	name, size := "", ""
	if selected {
		showMediaComposer(true)
		name = files[0].Get("name").String()
		if len(files) > 1 {
			name = fmt.Sprintf("%d files", len(files))
			for index, file := range files {
				filename := file.Get("name").String()
				label := element("span", "", filename)
				label.Set("title", filename)
				remove := iconButton(fmt.Sprintf("Remove file %d: %s", index+1, filename), "close")
				remove.Get("dataset").Set("index", strconv.Itoa(index))
				row := element("li", "", "")
				row.Call("append", label, remove)
				list.Call("append", row)
			}
		}
		bytes := selectedFileSize(files)
		if bytes >= 1_000_000 {
			size = fmt.Sprintf("%.2f MB selected", float64(bytes)/1_000_000)
		} else {
			size = formatSize(bytes) + " selected"
		}
	} else {
		node("compress-upload").Set("checked", true)
	}
	node("compress-option").Set("hidden", !selected || !platform.Get("supportsCompression").Bool())
	node("file-name").Set("textContent", name)
	node("file-name").Set("title", name)
	node("file-size").Set("textContent", size)
	a.paintFileButtons()
	if moveFocus {
		node("add-files").Call("focus", map[string]any{"preventScroll": true})
	}
}

func selectedFileSize(files []js.Value) int64 {
	if len(files) == 1 {
		return int64(files[0].Get("size").Float())
	}
	return bundleSize(bundleFiles(files))
}

func (a *app) chooseFiles(files js.Value) {
	if a.active == nil || files.Length() == 0 {
		return
	}
	if len(a.selectedFiles)+files.Length() > bundleMaxFiles {
		message("composer-message", fmt.Sprintf("Choose up to %d files per upload.", bundleMaxFiles), true)
		return
	}
	next := slices.Clone(a.selectedFiles)
	for index := 0; index < files.Length(); index++ {
		next = append(next, files.Index(index))
	}
	if selectedFileSize(next) > int64(platform.Get("maxAttachmentBytes").Float()) {
		message("composer-message", "Upload limit: 256 MiB total.", true)
		return
	}
	message("composer-message", "", false)
	a.setFiles(next)
}

func (a *app) bindUpload() {
	input := node("file")
	zone := node("choose-file")
	selection := node("file-selection")
	dropTarget := func() js.Value {
		if len(a.selectedFiles) > 0 {
			return selection
		}
		return zone
	}
	onClick("choose-file", func() { input.Call("click") })
	onClick("add-files", func() { input.Call("click") })
	listen(input, "change", func(js.Value) {
		if !a.busy {
			a.chooseFiles(input.Get("files"))
		}
		input.Set("value", "")
	})
	listen(document, "paste", a.handlePaste)
	pasteTarget := node("native-paste")
	// The target only provides the native Paste menu; do not insert rich HTML.
	listen(pasteTarget, "beforeinput", func(event js.Value) { event.Call("preventDefault") })
	listen(document, "dragover", func(event js.Value) {
		transfer := event.Get("dataTransfer")
		if transfer.IsNull() || !transfer.Get("types").Call("includes", "Files").Bool() {
			return
		}
		event.Call("preventDefault")
		target := dropTarget()
		valid := a.active != nil && !a.busy && !node("media-composer").Get("hidden").Bool() &&
			target.Call("contains", event.Get("target")).Bool()
		target.Call("toggleAttribute", "data-dragging", valid)
		effect := "none"
		if valid {
			effect = "copy"
		}
		transfer.Set("dropEffect", effect)
	})
	listen(zone, "dragleave", func(js.Value) { zone.Call("removeAttribute", "data-dragging") })
	listen(selection, "dragleave", func(event js.Value) {
		if !selection.Call("contains", event.Get("relatedTarget")).Bool() {
			selection.Call("removeAttribute", "data-dragging")
		}
	})
	listen(document, "drop", func(event js.Value) {
		target := dropTarget()
		target.Call("removeAttribute", "data-dragging")
		transfer := event.Get("dataTransfer")
		if transfer.IsNull() || !transfer.Get("types").Call("includes", "Files").Bool() {
			return
		}
		event.Call("preventDefault")
		if !a.busy && target.Call("contains", event.Get("target")).Bool() {
			a.touch()
			a.chooseFiles(transfer.Get("files"))
		}
	})
	onClick("clear-file", func() {
		a.setFiles(nil)
		zone.Call("focus", map[string]any{"preventScroll": true})
	})
	listen(node("selected-files"), "click", func(event js.Value) {
		if a.busy {
			return
		}
		button := event.Get("target").Call("closest", "button[data-index]")
		if button.IsNull() {
			return
		}
		index, err := strconv.Atoi(button.Get("dataset").Get("index").String())
		if err != nil || index < 0 || index >= len(a.selectedFiles) {
			return
		}
		a.setFiles(slices.Delete(a.selectedFiles, index, index+1))
		if len(a.selectedFiles) < 2 {
			node("add-files").Call("focus", map[string]any{"preventScroll": true})
		} else {
			node("selected-files").Get("children").Index(min(index, len(a.selectedFiles)-1)).Call("querySelector", "button").Call("focus")
		}
	})
	dialog := node("large-upload-dialog")
	bindDialog(dialog, nil, nil)
	onClick("upload-file", func() {
		if a.active == nil || a.busy || len(a.selectedFiles) == 0 {
			return
		}
		if selectedFileSize(a.selectedFiles) > int64(platform.Get("largeUploadBytes").Float()) {
			showDialog(dialog)
			node("cancel-large-upload").Call("focus")
			return
		}
		a.uploadSelectedFile()
	})
	onClick("confirm-large-upload", func() {
		if dialog.Get("open").Bool() {
			dialog.Call("close")
			a.uploadSelectedFile()
		}
	})
}

func (a *app) pasteText(text string) {
	box := field(node("snippet-form"), "text")
	draft := box.Get("value").String()
	if draft != "" {
		draft += "\n\n"
	}
	draft += text
	limit := box.Get("maxLength").Int()
	length := 0
	for _, r := range draft {
		length += utf16.RuneLen(r)
		if length > limit {
			message("composer-message", "Text is too long to paste into this draft.", true)
			return
		}
	}
	showMediaComposer(false)
	box.Set("value", draft)
	box.Call("setSelectionRange", length, length)
	box.Call("focus", map[string]any{"preventScroll": true})
	message("composer-message", "", false)
	a.paintTextButton()
}

func (a *app) handlePaste(event js.Value) {
	target := event.Get("target")
	native := node("native-paste").Call("contains", target).Bool()
	if native {
		event.Call("preventDefault")
	}
	if a.active == nil || a.busy || !document.Call("querySelector", "dialog[open]").IsNull() {
		return
	}
	if !native && (target.Get("isContentEditable").Truthy() ||
		target.Get("tagName").String() == "INPUT" || target.Get("tagName").String() == "TEXTAREA") {
		return
	}
	transfer := event.Get("clipboardData")
	if transfer.IsNull() || transfer.IsUndefined() {
		return
	}
	files := transfer.Get("files")
	if !files.Truthy() || files.Length() == 0 {
		files = browser.Get("Array").New()
		items := transfer.Get("items")
		for i := 0; items.Truthy() && i < items.Length(); i++ {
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
		a.chooseFiles(files)
		return
	}
	if !native && node("media-composer").Get("hidden").Bool() {
		return
	}
	if text := transfer.Call("getData", "text/plain").String(); strings.TrimSpace(text) != "" {
		event.Call("preventDefault")
		a.touch()
		a.pasteText(text)
	} else if native {
		message("composer-message", "The browser didn’t provide a file or text. Try Choose files.", true)
	}
}

func (a *app) uploadSelectedFile() {
	s, files := a.active, a.selectedFiles
	if s == nil || len(files) == 0 {
		return
	}
	compress := !node("compress-option").Get("hidden").Bool() && node("compress-upload").Get("checked").Bool()
	a.run("composer-message", func() error {
		file := files[0]
		entry := newItem("file", file.Get("name").String(), node("expiry").Get("value").String())
		if len(files) > 1 {
			message("composer-message", "Preparing attachments…", false)
			var err error
			file, err = packBundle(bundleFiles(files))
			if err != nil || s != a.active {
				return err
			}
			entry.Title = fmt.Sprintf("%s + %d", entry.Title, len(files)-1)
		}
		entry.Size = int64(file.Get("size").Float())
		entry.MIME = file.Get("type").String()
		if len(files) > 1 {
			entry.MIME = bundleMIME
		}
		if entry.Size > int64(platform.Get("maxAttachmentBytes").Float()) {
			return errors.New("Upload limit: 256 MiB total.")
		}
		if compress {
			message("composer-message", "Compressing…", false)
			progress := a.transferProgress(s, "composer-message", "Compressing")
			result, err := await(asset.Call("compressedBlob", file, progress))
			progress.Release()
			if err != nil || s != a.active {
				return err
			}
			if size := int64(result.Get("size").Float()); size < entry.Size {
				entry.OriginalSize, entry.Size = entry.Size, size
				file = result
			}
		}
		saved, err := a.saveItem(s, entry, file)
		if saved {
			a.setFiles(nil)
			toastMessage("composer-message", "Uploaded.", false)
		}
		return err
	})
}
