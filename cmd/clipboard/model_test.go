package main

import (
	"slices"
	"testing"
)

func TestExpiryKeepsLegacyItemsAndHidesExpiredItemsAtDeadline(t *testing.T) {
	items := []item{{ID: "old"}, {ID: "expired", Expires: 100}, {ID: "live", Expires: 101}}
	live := liveItems(items, 100)
	if len(live) != 2 || live[0].ID != "old" || live[1].ID != "live" {
		t.Fatalf("unexpected live items at expiry: %v", live)
	}
}

func TestVaultOnlyPrunesConfirmedDeletions(t *testing.T) {
	items := []item{
		{ID: "extended", Tier: "7d", Expires: 100},
		{ID: "purged", Tier: "7d", Expires: 100},
		{ID: "staged", Tier: "7d", Expires: 100, CleanupAfter: 1},
	}
	if keys := expiredItemKeys(items, 100); !slices.Equal(keys, []string{"7d/extended", "7d/purged"}) {
		t.Fatalf("unexpected cleanup candidates: %v", keys)
	}
	want := []item{items[0], items[2]}
	if got := pruneDeletedItems(items, map[string]bool{"7d/purged": true, "7d/staged": true}); !slices.Equal(got, want) {
		t.Fatalf("unexpected items after pruning: %v", got)
	}
}

func TestTextUploadOnlyCommitsAnActiveReservation(t *testing.T) {
	reserved := item{ID: "snippet", Tier: "never", CleanupAfter: 100}
	snippet := item{ID: "snippet", Tier: "never", Type: "text", AssetKey: "key"}
	if _, err := completeUpload([]item{reserved}, reserved, snippet, 100); err == nil {
		t.Fatal("expired reservation was published")
	}
	if _, err := completeUpload([]item{snippet}, reserved, snippet, 99); err == nil {
		t.Fatal("retry duplicated a snippet that was already saved")
	}
	got, err := completeUpload([]item{reserved}, reserved, snippet, 99)
	if err != nil || !slices.Equal(got, []item{snippet}) {
		t.Fatalf("failed to replace the reservation: %v, %v", got, err)
	}
}
