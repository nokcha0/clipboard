//go:build js && wasm

package main

import (
	"syscall/js"
	"time"
)

func clearShare() {
	node("share-url").Set("value", "")
	node("copy-share").Set("disabled", true)
	node("share-expiry").Set("textContent", "")
	message("share-message", "", false)
	node("share-history-list").Call("replaceChildren")
	message("share-history-message", "", false)
}

func copyShareValue(value, status string, visible func() bool) {
	pending := platform.Call("copy", value)
	go func() {
		_, err := await(pending)
		if !visible() {
			return
		}
		if err != nil {
			toastMessage(status, "Could not copy.", true)
		} else {
			toastMessage(status, "Copied.", false)
		}
	}()
}

func (a *app) bindShare() {
	dialog := node("share-dialog")
	bindDialog(dialog, clearShare, nil)
	onClick("copy-share", func() {
		input := node("share-url")
		link := input.Get("value").String()
		copyShareValue(link, "share-message", func() bool {
			return dialog.Get("open").Bool() && input.Get("value").String() == link
		})
	})
}

func (a *app) share(s *session, entry item) {
	dialog := node("share-dialog")
	clearShare()
	node("share-expiry").Set("textContent", expiryLabel(entry.Expires))
	showDialog(dialog)
	a.loadActivity(entry.ID)
	a.run("share-message", func() error {
		message("share-message", "Creating link…", false)
		fragment, err := entry.shareFragment()
		if err != nil {
			return err
		}
		_, err = await(store.Call("createShare", jsJSON(entry)))
		if err == nil && s == a.active && dialog.Get("open").Bool() {
			link := browser.Get("URL").New("./share.html", browser.Get("location").Get("href"))
			link.Set("hash", fragment)
			node("share-url").Set("value", link.Get("href"))
			node("copy-share").Set("disabled", false)
			message("share-message", "", false)
		}
		return err
	})
}

func showShared() {
	location := browser.Get("location")
	bindSharedReaderFocus()
	listen(browser, "hashchange", func(js.Value) { location.Call("reload") })
	identity, err := parseShareLink(location.Get("hash").String())
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}
	shared, err := await(platform.Call("readShare", jsJSON(identity)))
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}

	entry, err := parseShareMetadata(shared.Get("metadata").String(), int64(platform.Get("maxReadAttachmentBytes").Float()))
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}
	originalSize := undefined
	if entry.OriginalSize != 0 {
		originalSize = js.ValueOf(float64(entry.OriginalSize))
	}
	load := func() (js.Value, error) { return await(shared.Call("load", float64(entry.Size), originalSize)) }
	title, kind, mime := entry.Title, entry.Type, entry.MIME
	if title != "" {
		node("shared-title").Set("textContent", title)
		node("shared-title").Set("title", title)
		node("shared-title").Set("hidden", false)
	}
	expires := int64(shared.Get("expires").Float())
	node("shared-expiry").Set("textContent", expiryLabel(expires))

	content := node("shared-content")
	actions := node("shared-actions")
	active := true
	mediaURL := ""
	var pdfViewer *pdfPreview
	var gallery *mediaGallery
	checkExpiry := func() bool {
		if active && expires != 0 && expires <= time.Now().UnixMilli() {
			active = false
			if gallery != nil {
				gallery.close()
				gallery = nil
			}
			content.Call("replaceChildren")
			content.Set("hidden", true)
			actions.Set("hidden", true)
			node("shared-title").Set("hidden", true)
			node("shared-expiry").Set("textContent", "Expired")
			message("shared-feedback", "", false)
			message("shared-message", "This link expired or is no longer available.", true)
			if mediaURL != "" {
				browser.Get("URL").Call("revokeObjectURL", mediaURL)
			}
			if pdfViewer != nil {
				pdfViewer.close()
				pdfViewer = nil
			}
		}
		return active
	}
	var checkLater func()
	checkLater = func() {
		if expires != 0 && checkExpiry() {
			time.AfterFunc(min(time.Hour, time.Until(time.UnixMilli(expires))), checkLater)
		}
	}
	checkLater()
	if !active {
		return
	}
	listen(document, "visibilitychange", func(js.Value) { checkExpiry() })
	actions.Set("hidden", false)

	download := node("shared-download")
	group := kind == "file" && mime == bundleMIME
	if group {
		node("shared-download-label").Set("textContent", "Download ZIP")
	}
	onClick("shared-download", func() {
		if !checkExpiry() {
			return
		}
		download.Set("disabled", true)
		message("shared-message", "Downloading…", false)
		go func() {
			blob, err := load()
			if !checkExpiry() {
				return
			}
			download.Set("disabled", false)
			if err != nil {
				message("shared-message", err.Error(), true)
				return
			}
			downloadBlob(blob, title, kind, mime)
			message("shared-message", "", false)
		}()
	})
	onClick("shared-copy-link", func() {
		if checkExpiry() {
			copyShareValue(location.Get("href").String(), "shared-feedback", checkExpiry)
		}
	})

	tag := previewTag(mime)
	pdf := kind == "file" && isPDF(title, mime)
	size := entry.contentSize()
	if size > int64(platform.Get("maxPreviewBytes").Float()) {
		message("shared-message", formatSize(size)+" · Download to open", false)
		return
	}
	format, filename := "", ""
	if kind == "text" {
		format = "plain"
	} else if !group && !pdf && tag == "" && size <= textViewLimit {
		filename = title
		format = fileTextFormat(filename, mime)
	}
	if !group && !pdf && format == "" && tag == "" {
		message("shared-message", formatSize(size), false)
		return
	}
	blob, err := load()
	if !checkExpiry() {
		return
	}
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}
	if group {
		files, err := readBundle(blob)
		if !checkExpiry() {
			return
		}
		if err != nil {
			message("shared-message", err.Error(), true)
			return
		}
		gallery = newGallery(files, content)
	} else if pdf {
		viewer, err := openPDF(blob, content)
		if !checkExpiry() {
			if err == nil {
				viewer.close()
			}
			return
		}
		if err != nil {
			message("shared-message", err.Error(), true)
			return
		}
		pdfViewer = viewer
		content.Set("tabIndex", 0)
		content.Call("setAttribute", "role", "region")
		content.Call("setAttribute", "aria-label", "PDF preview")
		content.Call("append", viewer.element)
	} else if format != "" {
		value, err := await(blob.Call("text"))
		if !checkExpiry() {
			return
		}
		if err != nil {
			message("shared-message", err.Error(), true)
			return
		}
		body := value.String()
		if format == "plain" {
			format = detectTextFormat(body)
		}
		selector := node("shared-text-format")
		node("shared-auto-format").Set("textContent", "Auto ("+textFormatLabel(format)+")")
		selector.Set("hidden", false)
		renderFormattedText(content, body, filename, format)
		listen(selector, "change", func(js.Value) {
			if checkExpiry() {
				selected := selector.Get("value").String()
				if selected == "auto" {
					selected = format
				}
				renderFormattedText(content, body, filename, selected)
			}
		})
		node("shared-copy-text").Set("hidden", false)
		onClick("shared-copy-text", func() {
			if checkExpiry() {
				copyShareValue(body, "shared-feedback", checkExpiry)
			}
		})
	} else {
		var media js.Value
		media, mediaURL = viewMedia(tag, title, mime, blob)
		content.Call("append", media)
	}
	content.Set("hidden", false)
	message("shared-message", "", false)
}

func bindSharedReaderFocus() {
	footer := document.Call("querySelector", ".shared-footer")
	listen(node("shared-content"), "focusin", func(event js.Value) {
		target := event.Get("target")
		if !target.InstanceOf(browser.Get("HTMLElement")) {
			return
		}
		var frame js.Func
		frame = js.FuncOf(func(js.Value, []js.Value) any {
			defer frame.Release()
			if !document.Get("activeElement").Equal(target) || browser.Call("getComputedStyle", footer).Get("position").String() != "sticky" {
				return nil
			}
			bottom := target.Call("getBoundingClientRect").Get("bottom").Float()
			top := footer.Call("getBoundingClientRect").Get("top").Float()
			if offset := bottom - top + 8; offset > 0 {
				browser.Call("scrollBy", 0, offset)
			}
			return nil
		})
		browser.Call("requestAnimationFrame", frame)
	})
}
