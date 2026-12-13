//go:build js && wasm

package main

import (
	"errors"
	"slices"
	"syscall/js"
	"time"
)

const retiredUpload = 1

func uploadReservation(entry item) item {
	// Wait until the upload session has expired before collecting an abandoned reservation.
	return item{ID: entry.ID, Tier: entry.Tier, CleanupAfter: time.Now().Add(2 * time.Hour).UnixMilli()}
}

func (a *app) bindExpiry() {
	dialog := node("expiry-dialog")
	bindDialog(dialog, func() {
		a.expiryEntry = item{}
	}, func() bool {
		return !a.busy
	})
	formSubmit("expiry-form", func(form js.Value) {
		s, entry := a.active, a.expiryEntry
		tier := field(form, "tier").Get("value").String()
		if s == nil || entry.ID == "" || !dialog.Get("open").Bool() {
			return
		}
		a.run("expiry-message", func() error {
			if err := a.changeExpiry(s, entry, tier); err != nil || s != a.active {
				return err
			}
			dialog.Call("close")
			node("saved").Call("focus", map[string]any{"preventScroll": true})
			toastMessage("vault-message", "Expiry updated.", false)
			return nil
		})
	})
}

func (a *app) editExpiry(entry item) {
	a.expiryEntry = entry
	node("current-expiry").Set("textContent", expiryLabel(entry.Expires))
	tier := entry.ExpiryTier
	if tier == "" {
		tier = entry.Tier
	}
	field(node("expiry-form"), "tier").Set("value", tier)
	message("expiry-message", "", false)
	dialog := node("expiry-dialog")
	showDialog(dialog)
}

func (a *app) changeExpiry(s *session, entry item, tier string) error {
	message("expiry-message", "Saving…", false)
	expiry, err := await(store.Call("changeExpiry", entry.ID, entry.Tier, tier))
	if err != nil || s != a.active {
		return err
	}
	for i := range s.items {
		if s.items[i].ID == entry.ID && s.items[i].Tier == entry.Tier {
			s.items[i].Expires = int64(expiry.Get("expires").Float())
			s.items[i].ExpiryTier = expiry.Get("tier").String()
			if a.previewEntry.ID == entry.ID {
				a.previewEntry = s.items[i]
			}
			break
		}
	}
	a.render()
	return nil
}

func (a *app) discardReservation(s *session, reserved item, err error) {
	// Only retire the destination if it is still reserved. A successful save
	// whose response was lost has already replaced the reservation.
	if s == a.active && !isError(err, "SessionExpired") {
		if retired, _ := a.retireExpiryUpload(s, reserved); retired {
			_ = a.cleanupExpiryUploads(s)
		}
	}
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
