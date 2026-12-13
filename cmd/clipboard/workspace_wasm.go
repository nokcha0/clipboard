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

func (a *app) update(s *session, transform func([]item) []item) (bool, error) {
	if s == nil || s != a.active {
		return false, nil
	}
	for range 3 {
		record, err := await(store.Call("load"))
		if err != nil || s != a.active {
			return false, err
		}
		items, err := readItems(s, record)
		if err != nil {
			return false, err
		}
		items = transform(liveItems(items, time.Now().UnixMilli()))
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
	message("vault-message", "Encrypting…", false)
	sealed, err := await(asset.Call("sealAttachment", blob, entry.ID))
	if err != nil || s != a.active {
		return false, err
	}
	entry.AssetKey = sealed.Get("key").String()
	progress := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if s == a.active {
			message("vault-message", fmt.Sprintf("Uploading… %d%%", args[0].Int()), false)
		}
		return nil
	})
	defer progress.Release()
	_, err = await(store.Call("putAttachment", entry.ID, entry.Tier, sealed.Get("blob"), float64(entry.Expires), progress))
	if err != nil && s == a.active && !isError(err, "SessionExpired") {
		_, _ = await(store.Call("deleteAttachment", entry.ID, entry.Tier))
	}
	if err != nil || s != a.active {
		return false, err
	}
	return a.update(s, func(items []item) []item { return append([]item{entry}, items...) })
}

func (a *app) loadAttachment(s *session, entry item) (js.Value, error) {
	if s != a.active || entry.expired(time.Now().UnixMilli()) {
		return undefined, errors.New("this attachment has expired or the vault is locked")
	}
	size := asset.Call("encryptedSize", entry.Size)
	blob, err := await(store.Call("getAttachment", entry.ID, entry.Tier, size))
	if err != nil {
		return undefined, err
	}
	decoded, err := await(asset.Call("openAttachment", blob, jsJSON(entry)))
	if s != a.active || entry.expired(time.Now().UnixMilli()) {
		return undefined, errors.New("this attachment has expired or the vault is locked")
	}
	return decoded, err
}

func (a *app) bindWorkspace() {
	onClick("refresh", func() {
		s := a.active
		a.run("vault-message", func() error {
			record, err := await(store.Call("load"))
			if err != nil || s != a.active {
				return err
			}
			items, err := readItems(s, record)
			if err != nil || s != a.active {
				return err
			}
			items = liveItems(items, time.Now().UnixMilli())
			if !slices.Equal(s.items, items) {
				s.items = items
				a.render()
			}
			a.refreshStorage(s)
			return nil
		})
	})

	formSubmit("snippet-form", func(form js.Value) {
		s := a.active
		a.run("vault-message", func() error {
			text := field(form, "text").Get("value").String()
			if strings.TrimSpace(text) == "" {
				return errors.New("enter some text to save")
			}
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
	a.bindFullView()
	a.bindShare()
}

func (a *app) paintFileButtons() {
	disabled := a.busy || a.selectedFile.IsUndefined()
	node("upload-file").Set("disabled", disabled)
	node("clear-file").Set("disabled", disabled)
}

func (a *app) setFile(file js.Value) {
	a.selectedFile = file
	name := ""
	size := "No file selected"
	if !file.IsUndefined() {
		name = file.Get("name").String()
		storedBytes := asset.Call("encryptedSize", file.Get("size")).Int()
		size = formatSize(int64(storedBytes)) + " encrypted"
	}
	node("file-name").Set("textContent", name)
	node("file-name").Set("title", name)
	node("file-size").Set("textContent", size)
	a.paintFileButtons()
}

func (a *app) bindUpload() {
	input := node("file")
	zone := node("choose-file")
	choose := func(files js.Value) {
		if a.active == nil || a.busy || files.Length() == 0 {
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
	onClick("choose-file", func() { input.Call("click") })
	listen(input, "change", func(js.Value) {
		choose(input.Get("files"))
		input.Set("value", "")
	})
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
		if zone.Call("contains", event.Get("target")).Bool() {
			a.touch()
			choose(transfer.Get("files"))
		}
	})
	onClick("clear-file", func() { a.setFile(undefined) })
	onClick("upload-file", func() {
		s := a.active
		file := a.selectedFile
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
	})
}

func (a *app) refreshStorage(s *session) {
	a.storageRead++
	read := a.storageRead
	go func() {
		status, err := await(store.Call("storageAllowance"))
		if s != a.active || read != a.storageRead {
			return
		}
		if err != nil || status.IsNull() {
			setStorageMeter("— GB-mo left", "R2 storage allowance unavailable")
			return
		}
		remaining := status.Get("remainingGBMonths").Int()
		start, _ := time.Parse(time.RFC3339, status.Get("periodStart").String())
		end, _ := time.Parse(time.RFC3339, status.Get("reportedThrough").String())
		text := fmt.Sprintf("%d GB-mo left", remaining)
		details := fmt.Sprintf("%d of 10 GB-months left for Standard R2 storage. Cycle began %s; metered before %s UTC. Updated daily.",
			remaining, start.Format("Jan 2"), end.Format("Jan 2"))
		setStorageMeter(text, details)
	}()
}

func setStorageMeter(text, details string) {
	meter := node("storage-meter")
	meter.Set("textContent", text)
	meter.Set("title", details)
	meter.Call("setAttribute", "aria-label", details)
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
	a.active.items = liveItems(a.active.items, now.UnixMilli())
	node("empty").Set("hidden", len(a.active.items) != 0)
	var next int64
	previewExists := false
	s := a.active
	var legacy []legacyRow
	for _, entry := range s.items {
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

func (a *app) itemButton(label, icon, title string, click func()) js.Value {
	button := element("button", "icon-button", "")
	const namespace = "http://www.w3.org/2000/svg"
	svg := document.Call("createElementNS", namespace, "svg")
	svg.Call("setAttribute", "aria-hidden", "true")
	use := document.Call("createElementNS", namespace, "use")
	use.Call("setAttribute", "href", "#i-"+icon)
	svg.Call("append", use)
	button.Call("append", svg)
	button.Set("type", "button")
	button.Set("disabled", a.busy)
	button.Set("title", label)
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
		description = formatSize(int64(entry.Size)) + " · " + description
	}
	row.Call("append", element("p", "file-meta", description))

	actions := element("div", "item-actions", "")
	if entry.Type == "file" {
		actions.Call("append", a.itemButton("Download", "download", title, func() { a.download(s, entry) }))
	} else {
		actions.Call("append", a.itemButton("Copy", "copy", title, func() { a.copyItem(s, entry) }))
	}
	actions.Call("append", a.itemButton("Share", "share", title, func() { a.share(s, entry) }))
	actions.Call("append", a.itemButton("Delete", "delete", title, func() { a.deleteItem(s, entry, open.Get("textContent").String()) }))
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
			a.notify("Copied.", false)
		}
		return err
	})
}

func (a *app) download(s *session, entry item) {
	a.run("vault-message", func() error {
		blob, err := a.loadAttachment(s, entry)
		if err != nil || s != a.active {
			return err
		}
		downloadBlob(blob, entry.Title, entry.Type)
		a.notify("Download started.", false)
		return nil
	})
}

func (a *app) clearPreview() {
	target := node("preview-content")
	target.Call("replaceChildren")
	target.Call("removeAttribute", "data-format")
	node("preview-heading").Set("textContent", "Full view")
	node("text-format").Set("value", "auto")
	node("auto-format").Set("textContent", "Auto")
	node("text-format").Set("hidden", true)
	node("text-format").Set("disabled", true)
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
	title := entry.Title
	if title == "" {
		title = "Full view"
	}
	node("preview-heading").Set("textContent", title)
	tag := ""
	format := "plain"
	if entry.Type == "file" {
		tag = previewTag(entry.MIME)
		format = ""
		if tag == "" && entry.Size <= textViewLimit {
			format = fileTextFormat(entry.Title, entry.MIME)
			a.previewFile = entry.Title
		}
	}
	if format != "" {
		node("text-format").Set("hidden", false)
		node("copy-preview").Set("hidden", false)
	}
	dialog.Call("showModal")
	if format == "" && tag == "" {
		target.Call("append", element("p", "file-view-note", formatSize(int64(entry.Size))+" · Download to open"))
		return
	}
	a.run("preview-message", func() error {
		message("preview-message", "Loading…", false)
		blob, err := a.loadAttachment(s, entry)
		if err != nil || s != a.active || !dialog.Get("open").Bool() {
			return err
		}
		if format != "" {
			text, err := await(blob.Call("text"))
			if err == nil && s == a.active && dialog.Get("open").Bool() {
				a.previewText = text.String()
				if format == "plain" {
					format = detectTextFormat(a.previewText)
				}
				a.previewFormat = format
				node("auto-format").Set("textContent", "Auto("+textFormatLabel(format)+")")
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

func downloadBlob(blob js.Value, title, kind string) {
	link := element("a", "", "")
	url := browser.Get("URL").Call("createObjectURL", platform.Call("typedBlob", blob, "application/octet-stream"))
	link.Set("href", url)
	name := strings.NewReplacer("/", "_", "\\", "_").Replace(title)
	if kind == "text" {
		if name == "" {
			name = "clipboard"
		}
		if !strings.HasSuffix(strings.ToLower(name), ".txt") {
			name += ".txt"
		}
	}
	if name == "" {
		name = "clipboard-download"
	}
	link.Set("download", name)
	link.Call("click")
	time.AfterFunc(time.Second, func() { browser.Get("URL").Call("revokeObjectURL", url) })
}

func (a *app) deleteItem(s *session, entry item, title string) {
	if !browser.Call("confirm", "Delete “"+title+"” from your clipboard?").Bool() {
		return
	}
	a.run("vault-message", func() error {
		saved, err := a.update(s, func(items []item) []item {
			kept := make([]item, 0, len(items))
			for _, current := range items {
				if current.ID != entry.ID {
					kept = append(kept, current)
				}
			}
			return kept
		})
		if !saved {
			return err
		}
		if _, err := await(store.Call("deleteAttachment", entry.ID, entry.Tier)); err != nil {
			return errors.New("item removed, but storage cleanup failed")
		}
		if s == a.active {
			delete(s.legacyExcerpts, entry.ID)
			a.notify("Deleted.", false)
		}
		return nil
	})
}
