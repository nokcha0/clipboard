//go:build js && wasm

package main

import (
	"errors"
	"slices"
)

func (a *app) bindDelete() {
	dialog := node("delete-dialog")
	bindDialog(dialog, a.clearDelete, func() bool { return !a.busy })
	onClick("confirm-delete", func() {
		s, entry := a.active, a.deleteEntry
		if s == nil || entry.ID == "" || !dialog.Get("open").Bool() {
			return
		}
		a.run("delete-message", func() error {
			message("delete-message", "Deleting…", false)
			if _, err := await(store.Call("revokeShare", entry.ID, entry.Tier)); err != nil || s != a.active {
				return err
			}
			saved, err := a.update(s, func(items []item) ([]item, error) {
				index := slices.IndexFunc(items, func(saved item) bool {
					return saved.ID == entry.ID && saved.Tier == entry.Tier && saved.CleanupAfter == 0
				})
				if index < 0 {
					return nil, errors.New("the item expired or changed elsewhere; refresh and try again")
				}
				items[index] = item{ID: entry.ID, Tier: entry.Tier, CleanupAfter: retiredUpload}
				return items, nil
			})
			if !saved {
				return err
			}

			err = a.cleanupExpiryUploads(s)
			if s != a.active {
				return nil
			}
			delete(s.legacyExcerpts, entry.ID)
			dialog.Call("close")
			if err != nil {
				message("vault-message", "Share revoked. Refresh to retry storage cleanup.", true)
			} else {
				toastMessage("vault-message", "Deleted.", false)
			}
			return nil
		})
	})
}

func (a *app) confirmDelete(s *session, entry item, title string) {
	if s == nil || s != a.active || a.busy {
		return
	}
	a.deleteEntry = entry
	node("delete-item-name").Set("textContent", title)
	message("delete-message", "", false)
	showDialog(node("delete-dialog"))
	node("cancel-delete").Call("focus")
}

func (a *app) clearDelete() {
	a.deleteEntry = item{}
	node("delete-item-name").Set("textContent", "")
	message("delete-message", "", false)
}
