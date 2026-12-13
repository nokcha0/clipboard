//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"syscall/js"
	"time"
)

type session struct {
	key            js.Value
	salt           string
	items          []item
	legacyExcerpts map[string]string
}

type composerDraft struct {
	salt, title, text, tier string
	files                   []js.Value
	media, compress         bool
}

type app struct {
	pendingDraft   composerDraft
	deviceProfile  string
	pin            string
	busy           bool
	active         *session
	generation     uint64
	lockAt         time.Time
	idleTimer      *time.Timer
	expiryTimer    *time.Timer
	itemListeners  []js.Func
	selectedFiles  []js.Value
	previewURL     string
	previewPDF     *pdfPreview
	previewGallery *mediaGallery
	previewEntry   item
	expiryEntry    item
	deleteEntry    item
	previewText    string
	previewFile    string
	previewFormat  string
	storageRead    uint64
	activityRead   uint64
}

func main() {
	bindToast()
	if !node("share-view").IsNull() {
		go showShared()
		select {}
	}
	a := &app{}
	a.bind()
	a.paintPIN()
	select {}
}

func stop(timer *time.Timer) {
	if timer != nil {
		timer.Stop()
	}
}

func (a *app) paintPIN() {
	node("keypad").Set("disabled", a.busy)
	node("continue").Set("disabled", a.busy || a.pin == "")
}

func forNodes(selector string, visit func(js.Value)) {
	nodes := document.Call("querySelectorAll", selector)
	for i := 0; i < nodes.Length(); i++ {
		visit(nodes.Index(i))
	}
}

func (a *app) setBusy(busy bool) {
	a.busy = busy
	forNodes("[data-busy], #items button, #refresh, #share-preview, #download-preview, #change-expiry-preview, #delete-preview", func(value js.Value) {
		value.Set("disabled", busy)
	})
	a.paintFileButtons()
	a.paintTextButton()
	a.paintPIN()
}

func (a *app) run(status string, action func() error) {
	if a.busy {
		return
	}
	message(status, "", false)
	a.setBusy(true)
	generation := a.generation
	go func() {
		if err := action(); err != nil && generation == a.generation {
			if isError(err, "SessionExpired") {
				if a.active != nil {
					a.keepComposerDraft()
				}
				a.goToPIN("Unlock again to continue.")
			} else {
				message(status, err.Error(), true)
			}
		}
		a.setBusy(false)
	}()
}

func (a *app) goToPIN(text string) {
	clearToast()
	a.generation++
	a.active = nil
	a.pin = ""
	a.lockAt = time.Time{}
	stop(a.idleTimer)
	stop(a.expiryTimer)
	store.Call("lock")
	forNodes("#vault-view dialog[open]", func(dialog js.Value) {
		dialog.Call("close")
	})
	clearShare()
	a.clearPreview()
	a.expiryEntry = item{}
	a.clearDelete()
	a.resetComposer()
	message("vault-message", "", false)
	message("composer-message", "", false)
	a.clearItems()
	node("empty").Set("hidden", false)
	message("pin-message", text, false)
	node("vault-view").Set("hidden", true)
	node("session-actions").Set("hidden", true)
	node("pin-view").Set("hidden", false)
	node("pin-view").Call("focus")
	a.paintPIN()
}

func (a *app) continuePIN() {
	if node("continue").Get("disabled").Bool() {
		return
	}
	pin := a.pin
	a.pin = ""
	generation := a.generation
	a.run("pin-message", func() error {
		fingerprint, _ := await(platform.Call("browserFingerprint"))
		if generation != a.generation {
			return nil
		}
		secret, err := await(store.Call("unlock", pin, a.profileID(), fingerprint))
		if generation != a.generation {
			store.Call("lock")
			return nil
		}
		if err != nil {
			return err
		}
		seed, err := await(vault.Call("importVaultSecret", secret))
		if err == nil {
			err = a.open(seed, generation)
		}
		if err != nil {
			store.Call("lock")
		}
		return err
	})
}

func (a *app) open(seed js.Value, generation uint64) error {
	for range 3 {
		record, err := await(store.Call("load"))
		if err != nil || generation != a.generation {
			return err
		}
		if !record.IsNull() {
			salt := record.Get("payload").Get("salt").String()
			key, err := await(vault.Call("deriveVaultKey", seed, salt))
			if err != nil {
				return err
			}
			items, err := openItems(record, key)
			if err == nil && generation == a.generation {
				a.enter(&session{key: key, salt: salt, items: items})
			}
			return err
		}

		salt := vault.Call("createSalt").String()
		key, err := await(vault.Call("deriveVaultKey", seed, salt))
		if err != nil {
			return err
		}
		items := []item{}
		payload, err := await(vault.Call("sealVault", jsJSON(items), key, salt, 1))
		if err != nil || generation != a.generation {
			return err
		}
		_, err = await(store.Call("save", 0, payload))
		if isError(err, "ConflictError") {
			continue
		}
		if err == nil && generation == a.generation {
			a.enter(&session{key: key, salt: salt, items: items})
		}
		return err
	}
	return errors.New("could not open the clipboard; try again")
}

func (a *app) setPIN(pin string) {
	if node("keypad").Get("disabled").Bool() {
		return
	}
	a.pin = pin[:min(32, len(pin))]
	message("pin-message", "", false)
	a.paintPIN()
}

func (a *app) erase() { a.setPIN(a.pin[:max(0, len(a.pin)-1)]) }

func (a *app) keyboard(event js.Value) {
	if a.active != nil || event.Get("ctrlKey").Bool() || event.Get("metaKey").Bool() ||
		event.Get("altKey").Bool() || event.Get("isComposing").Bool() {
		return
	}
	key := event.Get("key").String()
	switch {
	case len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		a.setPIN(a.pin + key)
	case key == "Backspace":
		a.erase()
	case key == "Escape":
		a.setPIN("")
	case key == "Enter" && event.Get("target").Get("tagName").String() != "BUTTON":
		a.continuePIN()
	default:
		return
	}
	event.Call("preventDefault")
}

func formSubmit(id string, submit func(form js.Value)) {
	form := node(id)
	listen(form, "submit", func(event js.Value) {
		event.Call("preventDefault")
		submit(form)
	})
}

func onClick(id string, click func()) {
	listen(node(id), "click", func(js.Value) { click() })
}

func (a *app) bind() {
	forNodes("[data-digit]", func(button js.Value) {
		digit := button.Get("dataset").Get("digit").String()
		listen(button, "click", func(js.Value) { a.setPIN(a.pin + digit) })
	})
	onClick("clear", func() { a.setPIN("") })
	onClick("erase", a.erase)
	onClick("continue", a.continuePIN)
	listen(document, "keydown", a.keyboard)
	listen(browser, "pagehide", func(js.Value) {
		a.pendingDraft = composerDraft{}
		if a.active != nil || a.busy || a.pin != "" {
			a.goToPIN("")
		}
	})
	a.bindWorkspace()
	a.bindIdleTimer()
}

func openItems(record, key js.Value) ([]item, error) {
	decoded, err := await(vault.Call("openVault", record, key))
	if err != nil {
		return nil, err
	}
	items := []item{}
	err = json.Unmarshal([]byte(browser.Get("JSON").Call("stringify", decoded).String()), &items)
	if err != nil {
		return nil, err
	}
	expiries := record.Get("expiries")
	if !expiries.IsUndefined() {
		for i := range items {
			entry := &items[i]
			expiry := expiries.Get(entry.storageKey())
			if !expiry.IsUndefined() {
				entry.Expires = int64(expiry.Get("expires").Float())
				entry.ExpiryTier = expiry.Get("tier").String()
			}
		}
	}
	return items, nil
}

func (a *app) enter(s *session) {
	s.legacyExcerpts = make(map[string]string)
	a.active = s
	a.restoreComposerDraft(s)
	node("pin-view").Set("hidden", true)
	node("vault-view").Set("hidden", false)
	node("session-actions").Set("hidden", false)
	node("storage-left").Set("textContent", storageUnavailable)
	a.refreshStorage(a.active, false)
	node("composer-region").Call("focus", map[string]any{"preventScroll": true})
	a.render()
	a.touch()
	if err := a.cleanupExpiryUploads(s); err != nil && s == a.active {
		message("vault-message", "Could not finish an expiry change. Refresh to retry storage cleanup.", true)
	}
}

func (a *app) touch() {
	if a.active == nil || a.checkIdle() {
		return
	}
	a.lockAt = time.Now().Add(idleTime)
	stop(a.idleTimer)
	a.idleTimer = time.AfterFunc(idleTime, func() { a.checkIdle() })
}

func (a *app) checkIdle() bool {
	if a.active == nil || a.lockAt.IsZero() || time.Now().Before(a.lockAt) {
		return false
	}
	a.goToPIN("")
	return true
}

func (a *app) bindIdleTimer() {
	for _, name := range []string{"pointerdown", "keydown", "input"} {
		listen(document, name, func(js.Value) { a.touch() })
	}
	listen(document, "visibilitychange", func(js.Value) {
		if a.active != nil && !a.checkIdle() {
			now := time.Now().UnixMilli()
			for _, entry := range a.active.items {
				if entry.expired(now) {
					a.render()
					break
				}
			}
		}
	})
}
