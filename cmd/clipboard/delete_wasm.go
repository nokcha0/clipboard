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
			saved, err := a.update(s, func(items []item) ([]item, error) {
				index := slices.Index(items, entry)
				if index < 0 {
					return nil, errors.New("the item expired or changed elsewhere; refresh and try again")
				}
				return slices.Delete(items, index, index+1), nil
			})
			if !saved {
				return err
			}

			_, err = await(store.Call("deleteAttachment", entry.ID, entry.Tier))
			if s != a.active {
				return nil
			}
			delete(s.legacyExcerpts, entry.ID)
			dialog.Call("close")
			if err != nil {
				a.notify("Item removed, but storage cleanup failed.", true)
			} else {
				a.notify("Deleted.", false)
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
}

func (a *app) clearDelete() {
	a.deleteEntry = item{}
	node("delete-item-name").Set("textContent", "")
	message("delete-message", "", false)
}
