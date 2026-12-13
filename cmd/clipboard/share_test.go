package main

import (
	"strings"
	"testing"
)

func TestShareFragmentKeepsLegacyStorageIdentity(t *testing.T) {
	id := "12345678-1234-1234-1234-123456789abc"
	for _, tier := range []string{"1d", "7d", "30d", "never"} {
		legacy := "#" + tier + "." + id + "." + strings.Repeat("_", 42) + "8"
		entry, err := parseShareLink(legacy)
		if err != nil || entry.Tier != tier || entry.ID != id {
			t.Fatalf("failed to parse legacy share: %+v, %v", entry, err)
		}
		compact, err := entry.shareFragment()
		if err != nil || len(compact) != 65 {
			t.Fatalf("expected a shorter share fragment: %q, %v", compact, err)
		}
		decoded, err := parseShareLink("#" + compact)
		if err != nil || decoded != entry {
			t.Fatalf("short link changed the storage identity: %+v, %v", decoded, err)
		}
		entry.ExpiryTier = "never"
		if edited, err := entry.shareFragment(); err != nil || edited != compact {
			t.Fatalf("expiry edit changed fragment: %s, %v", edited, err)
		}
		for _, invalid := range []string{legacy[1:], legacy + "=", compact, "#" + compact + "=", "#z" + compact[1:], "#" + compact[:64] + "!"} {
			if _, err := parseShareLink(invalid); err == nil {
				t.Errorf("accepted invalid share %q", invalid)
			}
		}
	}
}

func TestShareMetadataRejectsInvalidSizesBeforeDownload(t *testing.T) {
	const limit = 5_000_000_000
	for _, invalid := range []string{
		`{"title":"","type":"file"}`,
		`{"title":null,"type":"file","size":0}`,
		`{"title":"","type":"file","size":-1}`,
		`{"title":"","type":"file","size":1,"originalSize":1}`,
		`{"title":"","type":"file","size":0,"originalSize":null}`,
		`{"title":"","type":"file","size":0,"mime":null}`,
		`{"title":"","type":"file","size":1,"originalSize":5000000001}`,
	} {
		if _, err := parseShareMetadata(invalid, limit); err == nil {
			t.Errorf("accepted invalid metadata %s", invalid)
		}
	}
	legacy, err := parseShareMetadata(`{"title":"Large","type":"file","size":4294967296,"originalSize":5000000000}`, limit)
	if err != nil || legacy.contentSize() != limit {
		t.Fatalf("failed to preserve legacy size: %+v, %v", legacy, err)
	}
}
