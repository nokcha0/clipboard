package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var clipboardIDPattern = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var invalidShare = errors.New("Invalid share link.")

func parseShareLink(fragment string) (item, error) {
	parts := strings.Split(strings.TrimPrefix(fragment, "#"), ".")
	if !strings.HasPrefix(fragment, "#") || len(parts) != 3 || !clipboardIDPattern.MatchString(parts[1]) {
		return item{}, invalidShare
	}
	switch parts[0] {
	case "1d", "7d", "30d", "never":
	default:
		return item{}, invalidShare
	}
	key, err := base64.RawURLEncoding.DecodeString(parts[2])
	if len(parts[2]) != 43 || err != nil || len(key) != 32 {
		return item{}, invalidShare
	}
	return item{Tier: parts[0], ID: parts[1], AssetKey: base64.StdEncoding.EncodeToString(key)}, nil
}

func (i item) shareFragment() (string, error) {
	key, err := base64.StdEncoding.DecodeString(i.AssetKey)
	if err != nil || len(key) != 32 {
		return "", invalidShare
	}
	return i.Tier + "." + i.ID + "." + base64.RawURLEncoding.EncodeToString(key), nil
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
