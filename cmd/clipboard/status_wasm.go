//go:build js && wasm

package main

import (
	"fmt"
	"strings"
	"syscall/js"
	"time"
)

const storageUnavailable = "— GB-mo left"

func (a *app) bindStorageStatus() {
	dialog := node("status-dialog")
	bindDialog(dialog, nil, nil)
	onClick("storage-status", func() {
		s := a.active
		if s == nil || dialog.Get("open").Bool() {
			return
		}
		for _, id := range []string{"status-stored", "status-charges", "status-allowance"} {
			node(id).Set("textContent", "—")
			node(id).Call("removeAttribute", "title")
		}
		node("status-note").Set("textContent", "Checking storage and billing…")
		showDialog(dialog)
		a.refreshStorage(s, true)
	})
}

func (a *app) refreshStorage(s *session, details bool) {
	if s == nil {
		return
	}
	method := "storageBilling"
	if details {
		method = "storageStatus"
	}
	a.storageRead++
	read := a.storageRead
	go func() {
		status, err := await(store.Call(method))
		if s != a.active || read != a.storageRead {
			return
		}
		if isError(err, "SessionExpired") {
			a.goToPIN("Unlock again to continue.")
			return
		}
		text := storageUnavailable
		if err == nil && status.Get("kind").String() == "allowance" {
			start, parseErr := time.Parse(time.RFC3339, status.Get("periodStart").String())
			now := time.Now().UTC()
			if parseErr == nil && start.UTC().Year() == now.Year() && start.UTC().Month() == now.Month() {
				text = fmt.Sprintf("%d GB-mo left", status.Get("remainingGBMonths").Int())
			}
		}
		node("storage-left").Set("textContent", text)
		if details && node("status-dialog").Get("open").Bool() {
			if err != nil {
				node("status-note").Set("textContent", "Could not load storage status. Reopen to try again.")
			} else {
				paintStorageStatus(status)
			}
		}
	}()
}

func paintStorageStatus(status js.Value) {
	stored := node("status-stored")
	stored.Set("textContent", "Unavailable")
	if bytes := status.Get("storedBytes"); bytes.Type() == js.TypeNumber {
		stored.Set("textContent", formatStoredBytes(bytes.Float()))
		stored.Set("title", fmt.Sprintf("%.0f bytes currently stored", bytes.Float()))
	}
	charges, allowance := node("status-charges"), node("status-allowance")
	charges.Set("textContent", "Unavailable")
	allowance.Set("textContent", "Unavailable")

	note := ""
	if status.Get("kind").String() == "allowance" {
		allowance.Set("textContent", fmt.Sprintf("%d GB-months", status.Get("remainingGBMonths").Int()))
		note = "Storage " + billingWindow(status) + ". "
	} else {
		switch status.Get("billing").String() {
		case "not-configured":
			note = "Connect Cloudflare Billing Read. "
		case "invalid-account":
			note = "The Worker’s Cloudflare account ID is invalid. "
		case "access-denied":
			note = "Cloudflare rejected the Worker’s billing credentials. "
		case "timed-out":
			note = "Cloudflare billing did not respond in time. "
		case "invalid-response":
			note = "Cloudflare returned an unexpected billing response. "
		case "no-usage":
			note = "No Standard storage usage reported. "
		default:
			note = "Billing data unavailable. "
		}
	}
	if cost := status.Get("charges"); !cost.IsNull() && !cost.IsUndefined() {
		amount, currency := cost.Get("amount").Float(), cost.Get("currency").String()
		text := fmt.Sprintf("%.2f %s", amount, currency)
		if amount > 0 && amount < 0.01 {
			text = "<0.01 " + currency
		}
		charges.Set("textContent", text)
		note += "R2 charges " + billingWindow(cost) + "."
	}
	node("status-note").Set("textContent", strings.TrimSpace(note))
}

func billingWindow(value js.Value) string {
	start, _ := time.Parse(time.RFC3339, value.Get("periodStart").String())
	end, _ := time.Parse(time.RFC3339, value.Get("reportedThrough").String())
	return fmt.Sprintf("since %s, metered before %s UTC", start.UTC().Format("Jan 2"), end.UTC().Format("Jan 2"))
}

func formatStoredBytes(bytes float64) string {
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	unit := 0
	for bytes >= 1000 && unit < len(units)-1 {
		unit++
		bytes /= 1000
	}
	amount := strings.TrimSuffix(fmt.Sprintf("%.1f", bytes), ".0")
	return amount + " " + units[unit]
}
