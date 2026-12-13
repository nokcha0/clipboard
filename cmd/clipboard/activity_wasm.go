//go:build js && wasm

package main

import (
	"fmt"
	"strings"
	"syscall/js"
)

func (a *app) bindActivity() {
	dialog := node("activity-dialog")
	bindDialog(dialog, func() {
		node("activity-list").Call("replaceChildren")
		message("activity-message", "", false)
	}, nil)
	onClick("activity", func() {
		if a.active != nil && !dialog.Get("open").Bool() {
			showDialog(dialog)
			a.loadActivity("")
		}
	})
}

func (a *app) loadActivity(linkID string) {
	s := a.active
	dialog := node("activity-dialog")
	prefix := "activity"
	if linkID != "" {
		dialog = node("share-dialog")
		prefix = "share-history"
	}
	if s == nil || !dialog.Get("open").Bool() {
		return
	}
	list := node(prefix + "-list")
	status := prefix + "-message"
	a.activityRead++
	read := a.activityRead
	list.Call("replaceChildren")
	message(status, "Loading…", false)
	go func() {
		events, err := await(store.Call("activity", linkID))
		if a.active != s || read != a.activityRead || !dialog.Get("open").Bool() {
			return
		}
		if isError(err, "SessionExpired") {
			a.goToPIN("Unlock again to continue.")
			return
		}
		if err != nil {
			message(status, "Could not load history. Reopen to try again.", true)
			return
		}
		rows := document.Call("createDocumentFragment")
		count := 0
		for i := 0; i < events.Length(); i++ {
			event := events.Index(i)
			if linkID != "" {
				if event.Get("item").String() != linkID {
					continue
				}
				rows.Call("append", activityRow("", event, ""))
			} else {
				if event.Get("outcome").Type() != js.TypeString {
					continue
				}
				outcome := event.Get("outcome").String()
				row := activityRow(loginActivityLabel(outcome), event, loginDeviceLabel(event.Get("thisDevice")))
				row.Get("dataset").Set("outcome", outcome)
				rows.Call("append", row)
			}
			count++
		}
		list.Call("append", rows)
		if linkID != "" {
			switch count {
			case 0:
				message(status, "No opens yet", false)
			case 1:
				message(status, "1 open", false)
			default:
				message(status, fmt.Sprintf("%d opens", count), false)
			}
		} else if count == 0 {
			message(status, "No activity recorded yet.", false)
		} else {
			message(status, "", false)
		}
	}()
}

func loginActivityLabel(outcome string) string {
	switch outcome {
	case "success":
		return "Unlocked"
	case "incorrect":
		return "Incorrect PIN"
	case "locked":
		return "Blocked by lockout"
	case "rate-limited":
		return "Site-wide rate limit"
	case "invalid":
		return "Invalid request"
	default:
		return "Sign-in error"
	}
}

func loginDeviceLabel(value js.Value) string {
	if value.Type() != js.TypeBoolean {
		return "Device unknown"
	}
	if value.Bool() {
		return "This device"
	}
	return "Other device"
}

func activityRow(title string, event js.Value, device string) js.Value {
	row := element("li", "", "")
	heading := element("div", "activity-event-heading", "")
	date := platform.Call("formatDate", event.Get("time")).String()
	if title == "" {
		heading.Call("append", element("strong", "", date))
	} else {
		heading.Call("append", element("strong", "", title), element("span", "", date))
	}
	details := element("p", "", "")
	values := []string{}
	if device != "" {
		values = append(values, device)
	}
	for _, key := range []string{"ip", "browser", "location"} {
		if value := event.Get(key).String(); value != "" {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		values = append(values, "Visitor details unavailable")
	}
	details.Set("textContent", strings.Join(values, " · "))
	row.Call("append", heading, details)
	return row
}
