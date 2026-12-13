package main

import (
	"strings"
	"testing"
)

func TestShareFragmentKeepsLegacyStorageIdentity(t *testing.T) {
	id := "12345678-1234-1234-1234-123456789abc"
	fragment := "#7d." + id + "." + strings.Repeat("_", 42) + "8"
	entry, err := parseShareLink(fragment)
	if err != nil || entry.Tier != "7d" || entry.ID != id {
		t.Fatalf("failed to parse legacy share: %+v, %v", entry, err)
	}
	entry.ExpiryTier = "never"
	got, err := entry.shareFragment()
	if err != nil || "#"+got != fragment {
		t.Fatalf("expiry edit changed fragment: %s, %v", got, err)
	}
	for _, invalid := range []string{fragment[1:], strings.Replace(fragment, "7d", "8d", 1), fragment + "="} {
		if _, err := parseShareLink(invalid); err == nil {
			t.Errorf("accepted invalid share %q", invalid)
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
