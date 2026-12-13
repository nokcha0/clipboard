package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

var clipboardIDPattern = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var invalidShare = errors.New("Invalid share link.")

// The prefix encodes the storage tier; the payload is the 16-byte ID and full 32-byte key.
const sharePrefixes = "abcd"

var shareTiers = [...]string{"1d", "7d", "30d", "never"}

func parseShareLink(fragment string) (item, error) {
	token, found := strings.CutPrefix(fragment, "#")
	if !found {
		return item{}, invalidShare
	}
	if len(token) == 1+base64.RawURLEncoding.EncodedLen(48) {
		tier := strings.IndexByte(sharePrefixes, token[0])
		payload, err := base64.RawURLEncoding.DecodeString(token[1:])
		if tier < 0 || err != nil || len(payload) != 48 {
			return item{}, invalidShare
		}
		id := hex.EncodeToString(payload[:16])
		id = id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
		return item{Tier: shareTiers[tier], ID: id, AssetKey: base64.StdEncoding.EncodeToString(payload[16:])}, nil
	}

	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 || !slices.Contains(shareTiers[:], parts[0]) || !clipboardIDPattern.MatchString(parts[1]) {
		return item{}, invalidShare
	}
	key, err := base64.RawURLEncoding.DecodeString(parts[2])
	if len(parts[2]) != 43 || err != nil || len(key) != 32 {
		return item{}, invalidShare
	}
	return item{Tier: parts[0], ID: parts[1], AssetKey: base64.StdEncoding.EncodeToString(key)}, nil
}

func (i item) shareFragment() (string, error) {
	tier := slices.Index(shareTiers[:], i.Tier)
	if tier < 0 || !clipboardIDPattern.MatchString(i.ID) {
		return "", invalidShare
	}
	id, err := hex.DecodeString(strings.ReplaceAll(i.ID, "-", ""))
	if err != nil {
		return "", invalidShare
	}
	key, err := base64.StdEncoding.DecodeString(i.AssetKey)
	if err != nil || len(key) != 32 {
		return "", invalidShare
	}
	return string(sharePrefixes[tier]) + base64.RawURLEncoding.EncodeToString(append(id, key...)), nil
}

func parseShareMetadata(data string, maxSize int64) (item, error) {
	var fields struct {
		Title        *string
		Type         string
		Size         *int64
		MIME         json.RawMessage
		OriginalSize json.RawMessage
	}
	if err := json.Unmarshal([]byte(data), &fields); err != nil || fields.Title == nil ||
		(fields.Type != "text" && fields.Type != "file") || fields.Size == nil ||
		*fields.Size < 0 || *fields.Size > maxSize {
		return item{}, invalidShare
	}
	result := item{Title: *fields.Title, Type: fields.Type, Size: *fields.Size}
	if len(fields.MIME) != 0 {
		var mime *string
		if err := json.Unmarshal(fields.MIME, &mime); err != nil || mime == nil {
			return item{}, invalidShare
		}
		result.MIME = *mime
	}
	if len(fields.OriginalSize) != 0 {
		if err := json.Unmarshal(fields.OriginalSize, &result.OriginalSize); err != nil ||
			result.OriginalSize <= result.Size || result.OriginalSize > maxSize {
			return item{}, invalidShare
		}
	}
	return result, nil
}
