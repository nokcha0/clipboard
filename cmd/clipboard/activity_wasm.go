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
		a.activityRead++
		node("activity-list").Call("replaceChildren")
		node("activity-item").Set("textContent", "")
		message("activity-message", "", false)
	}, nil)
	onClick("activity", func() { a.openActivity(item{}) })
	listen(node("activity-kind"), "change", func(js.Value) { a.loadActivity("") })
}

func (a *app) openActivity(entry item) {
	dialog, selector := node("activity-dialog"), node("activity-kind")
	if a.active == nil || dialog.Get("open").Bool() {
		return
	}
	filtered := entry.ID != ""
	node("activity-heading").Set("textContent", "Activity")
	node("activity-item").Set("hidden", !filtered)
	selector.Set("hidden", filtered)
	if filtered {
		node("activity-heading").Set("textContent", "Link history")
		node("activity-item").Set("textContent", activityItemLabel(entry))
		selector.Set("value", "shares")
	} else {
		selector.Set("value", "logins")
	}
	showDialog(dialog)
	a.loadActivity(entry.ID)
}

func (a *app) loadActivity(linkID string) {
	s := a.active
	dialog := node("activity-dialog")
	if s == nil || !dialog.Get("open").Bool() {
		return
	}
	list := node("activity-list")
	kind := node("activity-kind").Get("value").String()
	a.activityRead++
	read := a.activityRead
	list.Call("replaceChildren")
	message("activity-message", "Loading…", false)
	go func() {
		events, err := await(store.Call("activity", kind))
		if a.active != s || read != a.activityRead || !dialog.Get("open").Bool() {
			return
		}
		if isError(err, "SessionExpired") {
			a.goToPIN("Unlock again to continue.")
			return
		}
		if err != nil {
			message("activity-message", "Could not load activity. Reopen to try again.", true)
			return
		}
		titles := make(map[string]string)
		if kind == "shares" {
			for _, entry := range s.items {
				titles[entry.ID] = activityItemLabel(entry)
			}
		}
		rows := document.Call("createDocumentFragment")
		count := 0
		for i := 0; i < events.Length(); i++ {
			event := events.Index(i)
			title := ""
			if kind == "shares" {
				id := event.Get("item").String()
				if linkID != "" && linkID != id {
					continue
				}
				title = "Link opened"
				if linkID == "" {
					label := titles[id]
					if label == "" {
						label = "Link " + id
					}
					title = label
				}
			} else {
				title = loginActivityLabel(event.Get("outcome").String())
			}
			rows.Call("append", activityRow(title, event))
			count++
		}
		list.Call("append", rows)
		if count == 0 {
			message("activity-message", "No activity recorded yet.", false)
		} else if kind == "shares" {
			message("activity-message", fmt.Sprintf("Recorded opens: %d", count), false)
		} else {
			message("activity-message", "", false)
		}
	}()
}

func activityItemLabel(entry item) string {
	if strings.TrimSpace(entry.Title) != "" {
		return entry.Title
	}
	return "Link " + entry.ID
}

func loginActivityLabel(outcome string) string {
	switch outcome {
	case "success":
		return "Unlocked"
	case "incorrect":
		return "Incorrect PIN"
	case "locked":
		return "Blocked by lockout"
	case "invalid":
		return "Invalid request"
	default:
		return "Sign-in error"
	}
}

func activityRow(title string, event js.Value) js.Value {
	row := element("li", "", "")
	heading := element("div", "activity-event-heading", "")
	heading.Call("append", element("strong", "", title),
		element("span", "", platform.Call("formatDate", event.Get("time")).String()))
	details := element("p", "", "")
	values := []string{}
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
