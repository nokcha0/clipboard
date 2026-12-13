//go:build js && wasm

package main

import (
	"errors"
	"slices"
	"syscall/js"
	"time"
)

const retiredUpload = 1

func (a *app) bindExpiry() {
	dialog := node("expiry-dialog")
	onClick("cancel-expiry", func() { dialog.Call("close") })
	listen(dialog, "cancel", func(event js.Value) {
		if a.busy {
			event.Call("preventDefault")
		}
	})
	listen(dialog, "close", func(js.Value) {
		if !dialog.Get("open").Bool() {
			a.expiryEntry = item{}
		}
	})
	formSubmit("expiry-form", func(form js.Value) {
		s, entry := a.active, a.expiryEntry
		tier := field(form, "tier").Get("value").String()
		if s == nil || entry.ID == "" || !dialog.Get("open").Bool() {
			return
		}
		if entry.Expires == 0 && tier == "never" {
			dialog.Call("close")
			return
		}
		a.run("expiry-message", func() error {
			saved, err := a.changeExpiry(s, entry, tier)
			if !saved {
				return err
			}
			message("expiry-message", "Updating share access…", false)
			cleanupErr := a.cleanupExpiryUploads(s)
			if s != a.active {
				return cleanupErr
			}
			dialog.Call("close")
			node("saved").Call("focus", map[string]any{"preventScroll": true})
			if cleanupErr != nil {
				a.notify("Expiry saved. The old link may still work until storage cleanup finishes. Refresh to retry.", true)
				return nil
			}
			a.notify("Expiry updated.", false)
			return nil
		})
	})
}

func (a *app) editExpiry(entry item) {
	a.expiryEntry = entry
	node("current-expiry").Set("textContent", expiryLabel(entry.Expires))
	field(node("expiry-form"), "tier").Set("value", entry.Tier)
	message("expiry-message", "", false)
	node("expiry-dialog").Call("showModal")
}

func (a *app) changeExpiry(s *session, original item, tier string) (bool, error) {
	switch tier {
	case "1d", "7d", "30d", "never":
	default:
		return false, errors.New("choose a valid expiry")
	}
	message("expiry-message", "Opening item…", false)
	blob, err := a.loadAttachment(s, original)
	if err != nil || s != a.active {
		return false, err
	}

	replacement := newItem(original.Type, original.Title, tier)
	replacement.Excerpt, replacement.Size, replacement.MIME = original.Excerpt, original.Size, original.MIME
	// Reserve a unique destination before uploading. Abandoned reservations
	// become cleanable after the authenticated upload session has expired.
	reserved := item{ID: replacement.ID, Tier: tier, CleanupAfter: time.Now().Add(2 * time.Hour).UnixMilli()}
	itemChanged := errors.New("the item expired or changed elsewhere; refresh and try again")
	staged, err := a.update(s, func(items []item) ([]item, error) {
		if !slices.Contains(items, original) {
			return nil, itemChanged
		}
		return append(items, reserved), nil
	})
	if !staged {
		return false, err
	}

	replacement, err = a.uploadItem(s, replacement, blob, "expiry-message")
	if err == nil && s == a.active {
		var saved bool
		saved, err = a.update(s, func(items []item) ([]item, error) {
			previous, destination := slices.Index(items, original), slices.Index(items, reserved)
			if previous < 0 || destination < 0 || time.Now().UnixMilli() >= reserved.CleanupAfter {
				return nil, itemChanged
			}
			items[previous] = replacement
			items[destination] = item{ID: original.ID, Tier: original.Tier, CleanupAfter: retiredUpload}
			return items, nil
		})
		if saved {
			delete(s.legacyExcerpts, original.ID)
			return true, nil
		}
	}
	// Only retire the destination if it is still reserved. A successful save
	// whose response was lost has already replaced the reservation.
	if s == a.active && !isError(err, "SessionExpired") {
		if retired, _ := a.retireExpiryUpload(s, reserved); retired {
			_ = a.cleanupExpiryUploads(s)
		}
	}
	return false, err
}

func (a *app) retireExpiryUpload(s *session, upload item) (bool, error) {
	changed := errors.New("storage is no longer reserved")
	saved, err := a.update(s, func(items []item) ([]item, error) {
		index := slices.Index(items, upload)
		if index < 0 {
			return nil, changed
		}
		items[index].CleanupAfter = retiredUpload
		return items, nil
	})
	if err == changed {
		return false, nil
	}
	return saved, err
}

func (a *app) cleanupExpiryUploads(s *session) error {
	var deleted []string
	var failure error
	for _, upload := range s.items {
		if s != a.active || upload.CleanupAfter == 0 || upload.CleanupAfter > time.Now().UnixMilli() {
			continue
		}
		if upload.CleanupAfter != retiredUpload {
			retired, err := a.retireExpiryUpload(s, upload)
			if err != nil {
				failure = err
			}
			if !retired {
				continue
			}
		}
		if _, err := await(store.Call("deleteAttachment", upload.ID, upload.Tier)); err != nil {
			failure = err
			continue
		}
		deleted = append(deleted, upload.ID)
	}
	if len(deleted) > 0 {
		_, err := a.update(s, func(items []item) ([]item, error) {
			return slices.DeleteFunc(items, func(entry item) bool {
				return entry.CleanupAfter == retiredUpload && slices.Contains(deleted, entry.ID)
			}), nil
		})
		if err != nil {
			return err
		}
	}
	return failure
}
