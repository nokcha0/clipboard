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
}

func copyShareValue(value, status string, visible func() bool) {
	pending := platform.Call("copy", value)
	go func() {
		_, err := await(pending)
		if !visible() {
			return
		}
		if err != nil {
			message(status, "Could not copy.", true)
		} else {
			message(status, "Copied.", false)
		}
	}()
}

func (a *app) bindShare() {
	dialog := node("share-dialog")
	dismissOnBackdrop(dialog)
	listen(dialog, "close", func(js.Value) {
		if !dialog.Get("open").Bool() {
			clearShare()
		}
	})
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
	dialog.Call("showModal")
	a.run("share-message", func() error {
		message("share-message", "Creating link…", false)
		link, err := await(store.Call("createShare", jsJSON(entry)))
		if err == nil && s == a.active && dialog.Get("open").Bool() {
			node("share-url").Set("value", link.String())
			node("copy-share").Set("disabled", false)
			message("share-message", "Anyone with this link can open this item.", false)
		}
		return err
	})
}

func showShared() {
	location := browser.Get("location")
	listen(browser, "hashchange", func(js.Value) { location.Call("reload") })
	shared, err := await(platform.Call("readShare", location.Get("hash")))
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}

	title, kind, mime := shared.Get("title").String(), shared.Get("type").String(), shared.Get("mime").String()
	if title == "" {
		title = "Shared text"
	}
	node("shared-title").Set("textContent", title)
	expires := int64(shared.Get("expires").Float())
	node("shared-expiry").Set("textContent", expiryLabel(expires))

	content := node("shared-content")
	actions := node("shared-actions")
	active := true
	mediaURL := ""
	checkExpiry := func() bool {
		if active && expires != 0 && expires <= time.Now().UnixMilli() {
			active = false
			content.Call("replaceChildren")
			content.Set("hidden", true)
			actions.Set("hidden", true)
			node("shared-title").Set("textContent", "Shared item")
			node("shared-expiry").Set("textContent", "Expired")
			message("shared-message", "This link expired or is no longer available.", true)
			if mediaURL != "" {
				browser.Get("URL").Call("revokeObjectURL", mediaURL)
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
	onClick("shared-download", func() {
		if !checkExpiry() {
			return
		}
		download.Set("disabled", true)
		message("shared-message", "Downloading…", false)
		go func() {
			blob, err := await(shared.Call("load"))
			if !checkExpiry() {
				return
			}
			download.Set("disabled", false)
			if err != nil {
				message("shared-message", err.Error(), true)
				return
			}
			downloadBlob(blob, title, kind)
			message("shared-message", "", false)
		}()
	})
	onClick("shared-copy-link", func() {
		if checkExpiry() {
			copyShareValue(location.Get("href").String(), "shared-message", checkExpiry)
		}
	})

	tag := previewTag(mime)
	size := int64(shared.Get("size").Float())
	text := kind == "text" || (tag == "" && size <= textViewLimit && fileTextFormat(title, mime) != "")
	if !text && tag == "" {
		message("shared-message", formatSize(size), false)
		return
	}
	blob, err := await(shared.Call("load"))
	if !checkExpiry() {
		return
	}
	if err != nil {
		message("shared-message", err.Error(), true)
		return
	}
	if text {
		value, err := await(blob.Call("text"))
		if !checkExpiry() {
			return
		}
		if err != nil {
			message("shared-message", err.Error(), true)
			return
		}
		body := value.String()
		content.Call("append", element("pre", "snippet-text", body))
		node("shared-copy-text").Set("hidden", false)
		onClick("shared-copy-text", func() {
			if checkExpiry() {
				copyShareValue(body, "shared-message", checkExpiry)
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
