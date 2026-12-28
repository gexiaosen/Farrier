// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// JSONPaths are the dot paths used to read a generic JSON update feed.
type JSONPaths struct {
	Version, URL, SHA256, SHA512, Size, Notes, Signature string
}

// DefaultJSONPaths returns the conventional top-level field names used by
// most simple JSON update feeds.
func DefaultJSONPaths() JSONPaths {
	return JSONPaths{
		Version: "version", URL: "url", SHA256: "sha256", SHA512: "sha512",
		Size: "size", Notes: "notes", Signature: "signature",
	}
}

// JSONFeed is the normalized result of reading a generic JSON update feed
// with configurable dot paths.
type JSONFeed struct {
	Version   string
	URL       string
	SHA256    string
	SHA512    string
	Size      int64
	Notes     string
	Signature string
}

// FetchJSONFeed downloads a generic JSON document and extracts the update
// fields using paths such as "release.version" or "files[0].url". A relative
// download URL is resolved against the feed URL and must stay https.
func FetchJSONFeed(ctx context.Context, client *http.Client, feedURL string, paths JSONPaths) (*JSONFeed, error) {
	if client == nil {
		client = NewHTTPClient()
	}
	base, err := url.Parse(feedURL)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return nil, ErrInsecureURL
	}
	data, err := get(ctx, client, feedURL, maxAppcastBytes)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse JSON feed: %w", err)
	}
	lookup := func(path string) (any, bool) {
		path = strings.TrimSpace(path)
		if path == "" {
			return nil, false
		}
		return lookupJSONPath(doc, path)
	}
	feed := &JSONFeed{}
	if v, ok := lookup(paths.Version); ok {
		feed.Version = strings.TrimSpace(jsonScalarString(v))
	}
	if feed.Version == "" {
		return nil, fmt.Errorf("JSON feed %s has no version at %q", feedURL, paths.Version)
	}
	rawURL := ""
	if v, ok := lookup(paths.URL); ok {
		rawURL = strings.TrimSpace(jsonScalarString(v))
	}
	if rawURL == "" {
		return nil, fmt.Errorf("JSON feed %s has no download URL at %q", feedURL, paths.URL)
	}
	ref, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid download URL %q: %w", rawURL, err)
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "https" || resolved.Host == "" {
		return nil, ErrInsecureURL
	}
	feed.URL = resolved.String()
	if v, ok := lookup(paths.SHA256); ok {
		feed.SHA256 = strings.TrimSpace(jsonScalarString(v))
	}
	if v, ok := lookup(paths.SHA512); ok {
		feed.SHA512 = strings.TrimSpace(jsonScalarString(v))
	}
	if v, ok := lookup(paths.Size); ok {
		feed.Size = jsonScalarInt64(v)
	}
	if v, ok := lookup(paths.Notes); ok {
		feed.Notes = jsonNotes(v)
	}
	if v, ok := lookup(paths.Signature); ok {
		feed.Signature = strings.TrimSpace(jsonScalarString(v))
	}
	return feed, nil
}

func lookupJSONPath(root any, path string) (any, bool) {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	parts := strings.Split(p, ".")
	cur := root
	for _, part := range parts {
		if part == "" {
			continue
		}
		// Split "name[0][1]" into a field name and indexes.
		for part != "" {
			if part[0] == '[' {
				end := strings.IndexByte(part, ']')
				if end < 0 {
					return nil, false
				}
				idx, err := strconv.Atoi(part[1:end])
				if err != nil || idx < 0 {
					return nil, false
				}
				arr, ok := cur.([]any)
				if !ok || idx >= len(arr) {
					return nil, false
				}
				cur = arr[idx]
				part = part[end+1:]
				continue
			}
			end := strings.IndexByte(part, '[')
			key := part
			if end >= 0 {
				key, part = part[:end], part[end:]
			} else {
				part = ""
			}
			obj, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			next, ok := obj[key]
			if !ok {
				return nil, false
			}
			cur = next
		}
	}
	return cur, cur != nil
}

func jsonScalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return ""
	}
}

func jsonScalarInt64(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil {
			return int64(f)
		}
	case float64:
		return int64(x)
	case int64:
		return x
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n
		}
	}
	return 0
}

func jsonNotes(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s := strings.TrimSpace(jsonScalarString(item)); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}
