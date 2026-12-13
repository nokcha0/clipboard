//go:build js && wasm

package main

import (
	"syscall/js"
	"time"
)

var toastSource string
var toastTimer *time.Timer
var toastDeadline time.Time
var toastRemaining time.Duration
var toastHovered, toastFocused bool
var toastReturnFocus js.Value

func bindToast() {
	toast := node("toast")
	listen(toast, "pointerenter", func(event js.Value) {
		if event.Get("pointerType").String() != "touch" {
			toastHovered = true
			pauseToast()
		}
	})
	listen(toast, "pointerleave", func(js.Value) {
		toastHovered = false
		resumeToast()
	})
	listen(toast, "focusin", func(js.Value) {
		toastFocused = true
		pauseToast()
	})
	listen(toast, "focusout", func(event js.Value) {
		if toast.Call("contains", event.Get("relatedTarget")).Bool() {
			return
		}
		toastFocused = false
		resumeToast()
	})
	listen(toast, "keydown", func(event js.Value) {
		if event.Get("key").String() == "Escape" {
			event.Call("preventDefault")
			event.Call("stopPropagation")
			clearToast()
		}
	})
	onClick("dismiss-toast", clearToast)
}

func message(id, text string, issue bool) {
	if id == toastSource {
		clearToast()
	}
	setFeedback(node(id), text, issue)
}

func setFeedback(target js.Value, text string, issue bool) {
	target.Set("textContent", text)
	target.Get("classList").Call("toggle", "error", issue)
}

func clearToast() {
	if toastSource == "" {
		return
	}
	stop(toastTimer)
	toastTimer = nil
	source := node(toastSource)
	toastSource = ""
	toast := node("toast")
	returnFocus := toastReturnFocus
	restoreFocus := toast.Call("contains", document.Get("activeElement")).Bool()
	toastHovered, toastFocused = false, false
	toastReturnFocus = undefined
	if toast.Get("hidePopover").Type() == js.TypeFunction && toast.Call("matches", ":popover-open").Bool() {
		toast.Call("hidePopover")
	}
	if restoreFocus && returnFocus.Truthy() && returnFocus.Get("isConnected").Bool() {
		returnFocus.Call("focus", map[string]any{"preventScroll": true})
	}
	node("toast-text").Set("textContent", "")
	source.Get("classList").Call("remove", "toast-announcement")
	setFeedback(source, "", false)
}

func toastMessage(id, text string, issue bool) {
	clearToast()
	source := node(id)
	modal := source.Call("closest", "dialog[open]")
	if modal.IsNull() {
		modal = document.Call("querySelector", "dialog[open]")
		if !modal.IsNull() {
			if status := modal.Call("querySelector", "[role='status'][id]"); !status.IsNull() {
				source = status
				id = source.Get("id").String()
			}
		}
	}
	toast := node("toast")
	overlay := modal.IsNull() && toast.Get("showPopover").Type() == js.TypeFunction
	setFeedback(source, text, issue)
	if !overlay && issue {
		return
	}
	toastSource = id
	toastRemaining = 3 * time.Second
	if overlay {
		source.Get("classList").Call("add", "toast-announcement")
		node("toast-text").Set("textContent", text)
		toast.Get("classList").Call("toggle", "error", issue)
		if issue {
			toastRemaining = -1
		}
		toastReturnFocus = document.Get("activeElement")
		toast.Call("showPopover")
		toastHovered = browser.Call("matchMedia", "(any-hover: hover)").Get("matches").Bool() &&
			toast.Call("matches", ":hover").Bool()
	}
	resumeToast()
}

func pauseToast() {
	if toastTimer != nil {
		toastRemaining = max(0, time.Until(toastDeadline))
		stop(toastTimer)
		toastTimer = nil
	}
}

func resumeToast() {
	if toastSource == "" || toastRemaining < 0 || toastTimer != nil || toastHovered || toastFocused {
		return
	}
	if toastRemaining == 0 {
		clearToast()
		return
	}
	toastDeadline = time.Now().Add(toastRemaining)
	var timer *time.Timer
	timer = time.AfterFunc(toastRemaining, func() {
		if timer == toastTimer {
			clearToast()
		}
	})
	toastTimer = timer
}
