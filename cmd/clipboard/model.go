package main

import (
	"errors"
	"slices"
	"strings"
	"time"
)

const idleTime = 5 * time.Minute

type item struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Title        string `json:"title"`
	Excerpt      string `json:"excerpt,omitempty"`
	Size         int64  `json:"size"`
	OriginalSize int64  `json:"originalSize,omitempty"`
	MIME         string `json:"mime,omitempty"`
	AssetKey     string `json:"assetKey"`
	Tier         string `json:"tier"`
	ExpiryTier   string `json:"-"`
	Expires      int64  `json:"expires"`
	// CleanupAfter marks a reserved or retired upload.
	CleanupAfter int64 `json:"cleanupAfter,omitempty"`
}

func (i item) contentSize() int64 {
	if i.OriginalSize > 0 {
		return i.OriginalSize
	}
	return i.Size
}

func textExcerpt(text string) string {
	const limit = 72
	line := strings.Join(strings.Fields(text), " ")
	length := 0
	for index := range line {
		if length == limit {
			return line[:index] + "…"
		}
		length++
	}
	return line
}

func (i item) expired(now int64) bool {
	return i.Expires != 0 && i.Expires <= now
}

func (i item) storageKey() string { return i.Tier + "/" + i.ID }

func expiredItemKeys(items []item, now int64) []string {
	var keys []string
	for _, entry := range items {
		if entry.CleanupAfter == 0 && entry.expired(now) {
			keys = append(keys, entry.storageKey())
		}
	}
	return keys
}

func pruneDeletedItems(items []item, purged map[string]bool) []item {
	return slices.DeleteFunc(items, func(entry item) bool {
		return entry.CleanupAfter == 0 && purged[entry.storageKey()]
	})
}

func completeUpload(items []item, reserved, entry item, now int64) ([]item, error) {
	index := slices.Index(items, reserved)
	if index < 0 || now >= reserved.CleanupAfter {
		return nil, errors.New("the upload reservation expired; try again")
	}
	items = slices.Delete(items, index, index+1)
	return append([]item{entry}, items...), nil
}

func liveItems(items []item, now int64) []item {
	live := make([]item, 0, len(items))
	for _, entry := range items {
		if entry.CleanupAfter == 0 && !entry.expired(now) {
			live = append(live, entry)
		}
	}
	return live
}

func daysIn(tier string) int {
	switch tier {
	case "1d":
		return 1
	case "30d":
		return 30
	case "never":
		return 0
	default:
		return 7
	}
}
