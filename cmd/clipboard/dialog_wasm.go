//go:build js && wasm

package main

import "syscall/js"

func showDialog(dialog js.Value) {
	dialog.Call("showModal")
	if active := document.Get("activeElement"); !active.IsNull() && !active.IsUndefined() {
		active.Call("blur")
	}
	dialog.Set("scrollTop", 0)
}

// bindDialog handles user dismissal and runs optional cleanup after closing.
// A dismissal guard does not prevent programmatic closes, such as on lock.
func bindDialog(dialog js.Value, onClose func(), canDismiss func() bool) {
	if onClose != nil {
		listen(dialog, "close", func(js.Value) {
			if !dialog.Get("open").Bool() {
				onClose()
			}
		})
	}
	if canDismiss != nil {
		listen(dialog, "cancel", func(event js.Value) {
			if !canDismiss() {
				event.Call("preventDefault")
			}
		})
	}

	outside := func(event js.Value) bool {
		if !event.Get("target").Equal(dialog) {
			return false
		}
		bounds := dialog.Call("getBoundingClientRect")
		x, y := event.Get("clientX").Float(), event.Get("clientY").Float()
		return x < bounds.Get("left").Float() || x >= bounds.Get("right").Float() ||
			y < bounds.Get("top").Float() || y >= bounds.Get("bottom").Float()
	}
	startedOutside := false
	listen(dialog, "pointerdown", func(event js.Value) { startedOutside = outside(event) })
	listen(dialog, "pointercancel", func(js.Value) { startedOutside = false })
	listen(dialog, "click", func(event js.Value) {
		dismiss := startedOutside && outside(event)
		startedOutside = false
		if dismiss && (canDismiss == nil || canDismiss()) {
			dialog.Call("close")
		}
	})
}
