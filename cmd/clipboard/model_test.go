package main

import "testing"

func TestExpiryKeepsLegacyItemsAndHidesExpiredItemsAtDeadline(t *testing.T) {
	items := []item{{ID: "old"}, {ID: "expired", Expires: 100}, {ID: "live", Expires: 101}}
	live := liveItems(items, 100)
	if len(live) != 2 || live[0].ID != "old" || live[1].ID != "live" {
		t.Fatalf("unexpected live items at expiry: %v", live)
	}
}
