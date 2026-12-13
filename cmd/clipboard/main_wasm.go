//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"strconv"
	"syscall/js"
	"time"
)

const cooldownSetting = "web-clipboard:cooldown:v1"

type session struct {
	key            js.Value
	salt           string
	items          []item
	legacyExcerpts map[string]string
}

type app struct {
	pin           string
	busy          bool
	active        *session
	generation    uint64
	cooldownUntil time.Time
	lockAt        time.Time
	waitTimer     *time.Timer
	idleTimer     *time.Timer
	expiryTimer   *time.Timer
	toastTimer    *time.Timer
	itemListeners []js.Func
	selectedFile  js.Value
	previewURL    string
	previewPDF    js.Value
	previewEntry  item
	expiryEntry   item
	previewText   string
	previewFile   string
	previewFormat string
	storageRead   uint64
}

func main() {
	if !node("share-view").IsNull() {
		go showShared()
		select {}
	}
	until, _ := strconv.ParseInt(platform.Call("readSetting", cooldownSetting).String(), 10, 64)
	a := &app{cooldownUntil: time.UnixMilli(until)}
	a.bind()
	a.paintPIN()
	select {}
}

func message(id, text string, issue bool) {
	target := node(id)
	target.Set("textContent", text)
	target.Get("classList").Call("toggle", "error", issue)
}

func stop(timer *time.Timer) {
	if timer != nil {
		timer.Stop()
	}
}

func (a *app) paintPIN() {
	wait := time.Until(a.cooldownUntil)
	blocked := wait > 0
	node("keypad").Set("disabled", a.busy || blocked)
	node("continue").Set("disabled", a.busy || blocked || a.pin == "")
	stop(a.waitTimer)
	if blocked {
		message("pin-message", "Try again later.", true)
		a.waitTimer = time.AfterFunc(wait, a.paintPIN)
	} else if node("pin-message").Get("textContent").String() == "Try again later." {
		message("pin-message", "", false)
	}
}

func forNodes(selector string, visit func(js.Value)) {
	nodes := document.Call("querySelectorAll", selector)
	for i := 0; i < nodes.Length(); i++ {
		visit(nodes.Index(i))
	}
}

func (a *app) setBusy(busy bool) {
	a.busy = busy
	forNodes("[data-busy], #items button, #refresh, #share-preview", func(value js.Value) {
		value.Set("disabled", busy)
	})
	a.paintFileButtons()
	a.paintPIN()
}

func (a *app) notify(text string, issue bool) {
	stop(a.toastTimer)
	message("vault-message", text, issue)
	if text != "" {
		duration := 3 * time.Second
		if issue {
			duration = 7 * time.Second
		}
		a.toastTimer = time.AfterFunc(duration, func() { message("vault-message", "", false) })
	}
}

func (a *app) run(status string, action func() error) {
	if a.busy {
		return
	}
	if status == "vault-message" {
		a.notify("", false)
	} else {
		message(status, "", false)
	}
	a.setBusy(true)
	generation := a.generation
	go func() {
		if err := action(); err != nil && generation == a.generation {
			if isError(err, "SessionExpired") {
				a.goToPIN("Unlock again to continue.")
			} else if status == "vault-message" {
				a.notify(err.Error(), true)
			} else {
				message(status, err.Error(), true)
			}
		}
		a.setBusy(false)
	}()
}

func (a *app) goToPIN(text string) {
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
	a.setFile(undefined)
	node("expiry").Set("value", "7d")
	node("choose-file").Call("removeAttribute", "data-dragging")
	node("snippet-form").Call("reset")
	a.notify("", false)
	node("pin-guide").Set("textContent", "")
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
	node("pin-guide").Set("textContent", "")
	generation := a.generation
	a.run("pin-message", func() error {
		secret, err := await(store.Call("unlock", pin))
		if generation != a.generation {
			store.Call("lock")
			return nil
		}
		if isError(err, "Cooldown") {
			wait := err.(browserError).retryAfter
			a.cooldownUntil = time.Now().Add(time.Duration(wait) * time.Second)
			platform.Call("writeSetting", cooldownSetting, strconv.FormatInt(a.cooldownUntil.UnixMilli(), 10))
			return err
		}
		if err != nil {
			return err
		}
		platform.Call("writeSetting", cooldownSetting, "")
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
	node("pin-guide").Set("textContent", "PIN entry updated.")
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
	return items, err
}

func (a *app) enter(s *session) {
	s.legacyExcerpts = make(map[string]string)
	a.active = s
	node("pin-view").Set("hidden", true)
	node("vault-view").Set("hidden", false)
	node("session-actions").Set("hidden", false)
	node("saved").Call("focus", map[string]any{"preventScroll": true})
	a.render()
	a.touch()
	if err := a.cleanupExpiryUploads(s); err != nil && s == a.active {
		a.notify("Could not finish an expiry change. Refresh to retry storage cleanup.", true)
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
