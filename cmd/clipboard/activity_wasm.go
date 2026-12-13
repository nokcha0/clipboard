//go:build js && wasm

package main

import (
	"fmt"
	"strings"
	"syscall/js"
)

const deviceSetting = "clipboard:device-id"

type activityGroup struct {
	list, count js.Value
	attempts    int
}

func (a *app) profileID() string {
	if a.deviceProfile != "" {
		return a.deviceProfile
	}
	id := platform.Call("readSetting", deviceSetting).String()
	if !clipboardIDPattern.MatchString(id) {
		id = browser.Get("crypto").Call("randomUUID").String()
		if !platform.Call("writeSetting", deviceSetting, id).Bool() {
			return ""
		}
	}
	a.deviceProfile = id
	return id
}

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
		profile := ""
		if linkID == "" {
			profile = a.profileID()
		}
		events, err := await(store.Call("activity", linkID, profile))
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
		groups := make(map[string]activityGroup)
		known := knownFingerprintProfiles(events)
		count := 0
		for i := 0; i < events.Length(); i++ {
			event := events.Index(i)
			if linkID != "" {
				if event.Get("item").String() != linkID {
					continue
				}
				rows.Call("append", activityRow("", event))
			} else {
				if event.Get("outcome").Type() != js.TypeString {
					continue
				}
				outcome := event.Get("outcome").String()
				outcomeLabel := loginActivityLabel(outcome)
				attempts := 1
				if repeats := event.Get("repeats"); repeats.Type() == js.TypeNumber && repeats.Int() > 1 {
					attempts = repeats.Int()
					outcomeLabel += fmt.Sprintf(" × %d", attempts)
				}
				row := activityRow(outcomeLabel, event)
				row.Get("dataset").Set("outcome", outcome)
				key, label := loginDeviceGroup(event, known)
				group, exists := groups[key]
				if !exists {
					group = activityGroup{list: element("ol", "activity-list", ""), count: element("span", "activity-group-count", "")}
					group.list.Call("setAttribute", "aria-label", label)
					summary := element("summary", "", "")
					title := element("span", "activity-group-title", "")
					latest := append(activityDetails(event, "browser", "os", "deviceType"), loginActivityLabel(outcome))
					title.Call("append", element("strong", "", label), element("span", "activity-group-latest", strings.Join(latest, " · ")))
					summary.Call("append", title, group.count)
					disclosure := element("details", "", "")
					disclosure.Call("append", summary, group.list)
					section := element("li", "", "")
					section.Call("append", disclosure)
					rows.Call("append", section)
				}
				group.list.Call("append", row)
				group.attempts += attempts
				groups[key] = group
			}
			count++
		}
		for _, group := range groups {
			label := "1 attempt"
			if group.attempts != 1 {
				label = fmt.Sprintf("%d attempts", group.attempts)
			}
			group.count.Set("textContent", label)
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

func activityAlias(event js.Value, field string) string {
	if value := event.Get(field); value.Type() == js.TypeString && len(value.String()) == 12 {
		return value.String()
	}
	return ""
}

func knownFingerprintProfiles(events js.Value) map[string]string {
	profiles := make(map[string]string)
	for i := 0; i < events.Length(); i++ {
		event := events.Index(i)
		fingerprint, profile := activityAlias(event, "fingerprintGroup"), activityAlias(event, "deviceGroup")
		if fingerprint == "" || profile == "" {
			continue
		}
		if current := event.Get("thisDevice"); current.Type() == js.TypeBoolean && current.Bool() {
			profile = "current"
		}
		if previous, exists := profiles[fingerprint]; exists && previous != profile {
			profile = "" // A shared fingerprint can't identify which profile was used.
		}
		profiles[fingerprint] = profile
	}
	return profiles
}

func loginDeviceGroup(event js.Value, known map[string]string) (string, string) {
	if current := event.Get("thisDevice"); current.Type() == js.TypeBoolean && current.Bool() {
		return "current", "This device"
	}
	if key := activityAlias(event, "deviceGroup"); key != "" {
		return key, "Other device · " + strings.ToUpper(key[:8])
	}
	if fingerprint := activityAlias(event, "fingerprintGroup"); fingerprint != "" {
		if key := known[fingerprint]; key != "" && key != "current" {
			return key, "Other device · " + strings.ToUpper(key[:8])
		}
		return "browser:" + fingerprint, "Unrecognized browser · " + strings.ToUpper(fingerprint[:8])
	}
	return "unknown", "Device unknown"
}

func activityRow(title string, event js.Value) js.Value {
	row := element("li", "", "")
	heading := element("div", "activity-event-heading", "")
	date := platform.Call("formatDate", event.Get("time")).String()
	if title == "" {
		heading.Call("append", element("strong", "", date))
	} else {
		heading.Call("append", element("strong", "", title), element("span", "", date))
	}
	details := element("p", "", "")
	values := activityDetails(event, "ip", "browser", "os", "deviceType", "location")
	if len(values) == 0 {
		values = append(values, "Visitor details unavailable")
	}
	details.Set("textContent", strings.Join(values, " · "))
	row.Call("append", heading, details)
	return row
}

func activityDetails(event js.Value, keys ...string) []string {
	var values []string
	for _, key := range keys {
		if value := event.Get(key); value.Type() == js.TypeString && value.String() != "" {
			values = append(values, value.String())
		}
	}
	return values
}
