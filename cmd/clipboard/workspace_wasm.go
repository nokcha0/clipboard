//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall/js"
	"time"
)

func readItems(s *session, record js.Value) ([]item, error) {
	if record.IsNull() {
		return nil, errors.New("the saved vault could not be found")
	}
	if record.Get("payload").Get("salt").String() != s.salt {
		return nil, errors.New("lock and unlock to reopen the clipboard")
	}
	return openItems(record, s.key)
}

func (a *app) update(s *session, transform func([]item) ([]item, error)) (bool, error) {
	if s == nil || s != a.active {
		return false, nil
	}
	for range 3 {
		// Keep entries that were live when this snapshot read began.
		now := time.Now().UnixMilli()
		record, err := await(store.Call("load"))
		if err != nil || s != a.active {
			return false, err
		}
		items, err := readItems(s, record)
		if err != nil {
			return false, err
		}
		items = slices.DeleteFunc(items, func(entry item) bool {
			return entry.CleanupAfter == 0 && entry.expired(now)
		})
		items, err = transform(items)
		if err != nil {
			return false, err
		}
		revision := record.Get("revision").Int()
		payload, err := await(vault.Call("sealVault", jsJSON(items), s.key, s.salt, revision+1))
		if err != nil || s != a.active {
			return false, err
		}
		_, err = await(store.Call("save", revision, payload))
		if isError(err, "ConflictError") {
			continue
		}
		if err != nil || s != a.active {
			return false, err
		}
		s.items = items
		a.render()
		return true, nil
	}
	return false, errors.New("the clipboard is being updated elsewhere; try again")
}

func newItem(kind, title, tier string) item {
	var expires int64
	if days := daysIn(tier); days > 0 {
		expires = time.Now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	return item{
		ID:      browser.Get("crypto").Call("randomUUID").String(),
		Type:    kind,
		Title:   title,
		Tier:    tier,
		Expires: expires,
	}
}

func (a *app) saveItem(s *session, entry item, blob js.Value) (bool, error) {
	if entry.Type == "file" {
		return a.saveFile(s, entry, blob)
	}
	entry, err := a.uploadItem(s, entry, blob, "composer-message")
	if err != nil || s != a.active {
		return false, err
	}
	return a.update(s, func(items []item) ([]item, error) {
		return append([]item{entry}, items...), nil
	})
}

func (a *app) saveFile(s *session, entry item, blob js.Value) (bool, error) {
	reserved := uploadReservation(entry)
	staged, err := a.update(s, func(items []item) ([]item, error) {
		return append(items, reserved), nil
	})
	if !staged {
		return false, err
	}
	entry, err = a.uploadItem(s, entry, blob, "composer-message")
	if err == nil && s == a.active {
		var saved bool
		saved, err = a.update(s, func(items []item) ([]item, error) {
			index := slices.Index(items, reserved)
			if index < 0 || time.Now().UnixMilli() >= reserved.CleanupAfter {
				return nil, errors.New("the upload reservation expired; try again")
			}
			items = slices.Delete(items, index, index+1)
			return append([]item{entry}, items...), nil
		})
		if saved {
			return true, nil
		}
	}
	a.discardReservation(s, reserved, err)
	return false, err
}

func (a *app) uploadItem(s *session, entry item, blob js.Value, status string) (item, error) {
	message(status, "Encrypting…", false)
	sealed, err := await(asset.Call("prepareAttachment", blob, entry.ID))
	if err != nil || s != a.active {
		return item{}, err
	}
	entry.AssetKey = sealed.Get("key").String()
	progress := a.transferProgress(s, status, "Uploading")
	defer progress.Release()
	size := asset.Call("encryptedSize", float64(entry.Size))
	_, err = await(store.Call("putAttachment", entry.ID, entry.Tier, sealed.Get("parts"), size, float64(entry.Expires), progress))
	if err != nil && s == a.active && !isError(err, "SessionExpired") {
		_, _ = await(store.Call("deleteAttachment", entry.ID, entry.Tier))
	}
	return entry, err
}

func (a *app) transferProgress(s *session, status, action string) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		if s == a.active {
			a.touch()
			if s == a.active {
				message(status, fmt.Sprintf("%s… %d%%", action, args[0].Int()), false)
			}
		}
		return nil
	})
}

func (a *app) loadAttachment(s *session, entry item) (js.Value, error) {
	if s != a.active || entry.expired(time.Now().UnixMilli()) {
		return undefined, errors.New("this attachment has expired or the vault is locked")
	}
	onPart := js.FuncOf(func(js.Value, []js.Value) any {
		if s == a.active {
			a.touch()
		}
		return nil
	})
	defer onPart.Release()
	decoded, err := await(store.Call("getAttachment", entry.Tier, jsJSON(entry), onPart))
	if s != a.active || entry.expired(time.Now().UnixMilli()) {
		return undefined, errors.New("this attachment has expired or the vault is locked")
	}
	return decoded, err
}

func (a *app) bindWorkspace() {
	onClick("refresh", func() {
		s := a.active
		a.refreshStorage(s, false)
		a.run("vault-message", func() error {
			record, err := await(store.Call("load"))
			if err != nil || s != a.active {
				return err
			}
			items, err := readItems(s, record)
			if err != nil || s != a.active {
				return err
			}
			if !slices.Equal(s.items, items) {
				s.items = items
				a.render()
			}
			return a.cleanupExpiryUploads(s)
		})
	})

	a.bindComposer()
	a.bindFullView()
	a.bindShare()
	a.bindStorageStatus()
	a.bindActivity()
	a.bindExpiry()
	a.bindDelete()
}

func (a *app) clearItems() {
	node("items").Call("replaceChildren")
	for _, cb := range a.itemListeners {
		cb.Release()
	}
	a.itemListeners = nil
}

func (a *app) render() {
	stop(a.expiryTimer)
	a.clearItems()
	now := time.Now()
	items := liveItems(a.active.items, now.UnixMilli())
	node("empty").Set("hidden", len(items) != 0)
	var next int64
	previewExists := false
	s := a.active
	var legacy []legacyRow
	for _, entry := range items {
		previewExists = previewExists || entry.ID == a.previewEntry.ID
		if heading := a.renderItem(entry); !heading.IsUndefined() {
			legacy = append(legacy, legacyRow{entry: entry, heading: heading})
		}
		if entry.Expires > 0 && (next == 0 || entry.Expires < next) {
			next = entry.Expires
		}
	}
	if !previewExists && node("preview-dialog").Get("open").Bool() {
		node("preview-dialog").Call("close")
		a.clearPreview()
	}
	if next != 0 {
		a.expiryTimer = time.AfterFunc(time.Until(time.UnixMilli(next)), func() {
			if a.active != nil {
				a.render()
			}
		})
	}
	if len(legacy) > 0 {
		go a.fillLegacyExcerpts(s, legacy)
	}
}

type legacyRow struct {
	entry   item
	heading js.Value
}

func (a *app) fillLegacyExcerpts(s *session, rows []legacyRow) {
	for _, row := range rows {
		if s != a.active || !row.heading.Get("isConnected").Bool() {
			return
		}
		blob, err := a.loadAttachment(s, row.entry)
		if isError(err, "SessionExpired") {
			return
		}
		excerpt := ""
		if err == nil {
			text, err := await(blob.Call("text"))
			if err == nil {
				excerpt = textExcerpt(text.String())
			}
		}
		if s != a.active || !row.heading.Get("isConnected").Bool() {
			return
		}
		if excerpt == "" {
			row.heading.Set("textContent", "Preview unavailable")
			continue
		}
		s.legacyExcerpts[row.entry.ID] = excerpt
		row.heading.Set("textContent", excerpt)
	}
}

func iconButton(label, icon string) js.Value {
	button := element("button", "icon-button", "")
	const namespace = "http://www.w3.org/2000/svg"
	svg := document.Call("createElementNS", namespace, "svg")
	svg.Call("setAttribute", "aria-hidden", "true")
	use := document.Call("createElementNS", namespace, "use")
	use.Call("setAttribute", "href", "#i-"+icon)
	svg.Call("append", use)
	button.Call("append", svg)
	button.Set("type", "button")
	button.Set("title", label)
	button.Call("setAttribute", "aria-label", label)
	return button
}

func (a *app) itemButton(label, icon, title string, click func()) js.Value {
	button := iconButton(label, icon)
	button.Set("disabled", a.busy)
	button.Call("setAttribute", "aria-label", label+" "+title)
	button.Get("classList").Call("toggle", "delete-button", icon == "delete")
	a.itemListeners = append(a.itemListeners, listen(button, "click", func(js.Value) { click() }))
	return button
}

func formatSize(size int64) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%d B", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(size)/1024)
	case size < 1024*1024*1024:
		return fmt.Sprintf("%.1f MiB", float64(size)/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GiB", float64(size)/(1024*1024*1024))
	}
}

func expiryLabel(expires int64) string {
	if expires == 0 {
		return "Never expires"
	}
	return "Expires " + platform.Call("formatDate", float64(expires)).String()
}

func previewTag(mime string) string {
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/avif":
		return "img"
	case "video/mp4", "video/webm", "video/ogg":
		return "video"
	case "audio/mpeg", "audio/mp4", "audio/ogg", "audio/wav", "audio/webm", "audio/flac":
		return "audio"
	default:
		return ""
	}
}

func isPDF(name, mime string) bool {
	return mime == "application/pdf" || strings.HasSuffix(strings.ToLower(name), ".pdf")
}

func (a *app) renderItem(entry item) js.Value {
	s := a.active
	title := entry.Title
	untitled := entry.Type == "text" && title == ""
	open := element("button", "item-open", title)
	open.Set("type", "button")
	open.Set("title", "Full view")
	open.Set("disabled", a.busy)
	legacy := undefined
	if untitled {
		title = "snippet"
		excerpt := entry.Excerpt
		if excerpt == "" {
			excerpt = s.legacyExcerpts[entry.ID]
		}
		if excerpt == "" {
			excerpt = "…"
			legacy = open
		}
		open.Get("classList").Call("add", "item-excerpt")
		open.Set("textContent", excerpt)
	}
	a.itemListeners = append(a.itemListeners, listen(open, "click", func(js.Value) {
		a.preview(s, entry)
	}))
	row := element("li", "panel item", "")
	heading := element("h2", "item-title", "")
	heading.Call("append", open)
	row.Call("append", heading)

	description := expiryLabel(entry.Expires)
	if entry.Type == "file" {
		description = formatSize(entry.Size) + " · " + description
	}
	row.Call("append", element("p", "file-meta", description))

	actions := element("div", "item-actions", "")
	if entry.Type == "file" {
		label := "Download"
		if entry.MIME == bundleMIME {
			label = "Download ZIP"
		}
		actions.Call("append", a.itemButton(label, "download", title, func() { a.download(s, entry, "vault-message") }))
	} else {
		actions.Call("append", a.itemButton("Copy", "copy", title, func() { a.copyItem(s, entry) }))
	}
	actions.Call("append", a.itemButton("Share", "share", title, func() { a.share(s, entry) }))
	actions.Call("append", a.itemButton("Change expiry", "clock", title, func() { a.editExpiry(entry) }))
	actions.Call("append", a.itemButton("Delete", "delete", title, func() { a.confirmDelete(s, entry, open.Get("textContent").String()) }))
	row.Call("append", actions)
	node("items").Call("append", row)
	return legacy
}

func (a *app) copyItem(s *session, entry item) {
	a.run("vault-message", func() error {
		if entry.expired(time.Now().UnixMilli()) || s != a.active {
			return errors.New("this snippet has expired or the vault is locked")
		}
		pending := platform.Call("copyAttachment", promise(func() (js.Value, error) { return a.loadAttachment(s, entry) }))
		_, err := await(pending)
		if err == nil && s == a.active {
			message("vault-message", "Copied.", false)
		}
		return err
	})
}

func (a *app) download(s *session, entry item, status string) {
	a.run(status, func() error {
		message(status, "Downloading…", false)
		blob, err := a.loadAttachment(s, entry)
		if err != nil || s != a.active {
			return err
		}
		downloadBlob(blob, entry.Title, entry.Type, entry.MIME)
		message(status, "", false)
		return nil
	})
}

func (a *app) clearPreview() {
	target := node("preview-content")
	if a.previewGallery != nil {
		a.previewGallery.close()
		a.previewGallery = nil
	}
	if !a.previewPDF.IsUndefined() {
		a.previewPDF.Call("close")
		a.previewPDF = undefined
	}
	target.Call("replaceChildren")
	target.Call("removeAttribute", "data-format")
	heading := node("preview-heading")
	heading.Set("textContent", "Full view")
	heading.Call("removeAttribute", "title")
	node("text-format").Set("value", "auto")
	node("auto-format").Set("textContent", "Auto")
	node("text-format").Set("hidden", true)
	node("text-format").Set("disabled", true)
	node("download-preview").Set("hidden", true)
	node("download-preview").Set("disabled", true)
	node("copy-preview").Set("hidden", true)
	node("copy-preview").Set("disabled", true)
	a.previewText = ""
	a.previewFile = ""
	a.previewFormat = ""
	message("preview-message", "", false)
	if a.previewURL != "" {
		browser.Get("URL").Call("revokeObjectURL", a.previewURL)
		a.previewURL = ""
	}
	a.previewEntry = item{}
}

func (a *app) preview(s *session, entry item) {
	dialog := node("preview-dialog")
	target := node("preview-content")
	a.clearPreview()
	a.previewEntry = entry
	group := entry.Type == "file" && entry.MIME == bundleMIME
	downloadLabel := "Download"
	if group {
		downloadLabel = "Download ZIP"
	}
	node("download-preview").Set("title", downloadLabel)
	node("download-preview").Call("setAttribute", "aria-label", downloadLabel)
	node("download-preview").Set("hidden", entry.Type != "file")
	node("download-preview").Set("disabled", false)
	title := entry.Title
	if title == "" {
		title = "Full view"
	}
	heading := node("preview-heading")
	heading.Set("textContent", title)
	heading.Set("title", title)
	if entry.contentSize() > int64(platform.Get("maxPreviewBytes").Float()) {
		showDialog(dialog)
		target.Call("append", element("p", "file-view-note", formatSize(entry.contentSize())+" · Download to open"))
		return
	}
	tag := ""
	format := "plain"
	pdf := entry.Type == "file" && isPDF(entry.Title, entry.MIME)
	if entry.Type == "file" {
		tag = previewTag(entry.MIME)
		format = ""
		if !group && !pdf && tag == "" && entry.contentSize() <= textViewLimit {
			format = fileTextFormat(entry.Title, entry.MIME)
			a.previewFile = entry.Title
		}
	}
	if format != "" {
		node("text-format").Set("hidden", false)
		node("copy-preview").Set("hidden", false)
	}
	showDialog(dialog)
	if !group && !pdf && format == "" && tag == "" {
		target.Call("append", element("p", "file-view-note", formatSize(entry.contentSize())+" · Download to open"))
		return
	}
	a.run("preview-message", func() error {
		message("preview-message", "Loading…", false)
		blob, err := a.loadAttachment(s, entry)
		if err != nil || s != a.active || !dialog.Get("open").Bool() {
			return err
		}
		if group {
			files, err := readBundle(blob)
			if err != nil || s != a.active || !dialog.Get("open").Bool() {
				return err
			}
			a.previewGallery = newGallery(files, target)
			message("preview-message", "", false)
			return nil
		}
		if pdf {
			viewer, err := await(platform.Call("openPDF", blob, target))
			if err != nil {
				return err
			}
			if s != a.active || !dialog.Get("open").Bool() {
				viewer.Call("close")
				return nil
			}
			a.previewPDF = viewer
			target.Call("append", viewer.Get("element"))
			message("preview-message", "", false)
			return nil
		}
		if format != "" {
			text, err := await(blob.Call("text"))
			if err == nil && s == a.active && dialog.Get("open").Bool() {
				a.previewText = text.String()
				if format == "plain" {
					format = detectTextFormat(a.previewText)
				}
				a.previewFormat = format
				node("auto-format").Set("textContent", "Auto ("+textFormatLabel(format)+")")
				a.renderFullText()
				node("text-format").Set("disabled", false)
				node("copy-preview").Set("disabled", false)
				message("preview-message", "", false)
			}
			return err
		}
		media, url := viewMedia(tag, entry.Title, entry.MIME, blob)
		a.previewURL = url
		target.Call("append", media)
		message("preview-message", "", false)
		return nil
	})
}

func viewMedia(tag, title, mime string, blob js.Value) (js.Value, string) {
	media := element(tag, "attachment-preview", "")
	if tag == "img" {
		media.Set("alt", title)
	} else {
		media.Set("controls", true)
		media.Set("playsInline", true)
	}
	url := browser.Get("URL").Call("createObjectURL", platform.Call("typedBlob", blob, mime)).String()
	media.Set("src", url)
	return media, url
}
