package ingest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

const (
	sccraftBase      = "https://sc-craft.tools"
	sccraftUserAgent = "SC_Search-ingest/0.1"
	sccraftSource    = "sccraft"
)

var sccraftVerRe = regexp.MustCompile(`^(?i)(live|ptu)[-_ ]+(\d+\.\d+(?:\.\d+)?)(?:[-_ ](.+))?$`)

// NormalizeSccraftVersion turns sc-craft.tools version labels such as
// "LIVE-5.0.0-13468618" or "PTU-5.0.0-13238477" into semver-prefixed labels
// ("5.0.0-live.13468618") compatible with version_rank.go and scmdb.
func NormalizeSccraftVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if _, ok := parseSemverTuple(s); ok {
		return s
	}
	if m := sccraftVerRe.FindStringSubmatch(s); len(m) >= 3 {
		ch := strings.ToLower(m[1])
		ver := m[2]
		build := ""
		if len(m) >= 4 {
			build = strings.TrimSpace(m[3])
		}
		if build != "" {
			return fmt.Sprintf("%s-%s.%s", ver, ch, build)
		}
		return fmt.Sprintf("%s-%s", ver, ch)
	}
	return s
}

type sccraftVersionEntry struct {
	ID        int    `json:"id"`
	Version   string `json:"version"`
	Channel   string `json:"channel"`
	Active    int    `json:"active"`
	CreatedAt string `json:"created_at"`
}

func sccraftGetBytesRetry(client *http.Client, rawURL string) ([]byte, http.Header, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", sccraftUserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("sccraft HTTP %d", resp.StatusCode)
			wait := time.Duration(attempt+1) * 1200 * time.Millisecond
			if resp.StatusCode == 429 {
				wait = time.Duration(attempt+1) * 3 * time.Second
			}
			time.Sleep(wait)
			continue
		}
		if resp.StatusCode >= 400 {
			snip := string(body)
			if len(snip) > 200 {
				snip = snip[:200]
			}
			return nil, resp.Header, fmt.Errorf("sccraft HTTP %d: %s", resp.StatusCode, snip)
		}
		return body, resp.Header, nil
	}
	return nil, nil, lastErr
}

func resolveSccraftVersion(client *http.Client, base, channel, explicitVersion string) (sccraftVersionEntry, error) {
	body, _, err := sccraftGetBytesRetry(client, strings.TrimRight(base, "/")+"/api/versions")
	if err != nil {
		return sccraftVersionEntry{}, fmt.Errorf("fetch versions: %w", err)
	}
	var versions []sccraftVersionEntry
	if err := json.Unmarshal(body, &versions); err != nil {
		return sccraftVersionEntry{}, fmt.Errorf("parse versions: %w", err)
	}
	if len(versions) == 0 {
		return sccraftVersionEntry{}, fmt.Errorf("no sc-craft.tools versions available")
	}
	if v := strings.TrimSpace(explicitVersion); v != "" {
		needle := strings.ToLower(v)
		for _, item := range versions {
			if strings.EqualFold(item.Version, v) || strings.Contains(strings.ToLower(item.Version), needle) {
				return item, nil
			}
		}
		return sccraftVersionEntry{}, fmt.Errorf("sc-craft.tools version not found: %s", explicitVersion)
	}
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch == "" {
		ch = "live"
	}
	if ch == "latest" || ch == "any" || ch == "all" {
		for _, item := range versions {
			if item.Active == 1 {
				return item, nil
			}
		}
		return versions[0], nil
	}
	if ch != "live" && ch != "ptu" {
		return sccraftVersionEntry{}, fmt.Errorf("channel must be live, ptu, or latest")
	}
	for _, item := range versions {
		if strings.EqualFold(item.Channel, ch) && item.Active == 1 {
			return item, nil
		}
	}
	for _, item := range versions {
		if strings.EqualFold(item.Channel, ch) {
			return item, nil
		}
	}
	return versions[0], nil
}

func sccraftFetchBlueprints(client *http.Client, base, rawVersion string) ([]map[string]any, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	var out []map[string]any
	page := 1
	for {
		q := url.Values{}
		q.Set("page", strconv.Itoa(page))
		q.Set("limit", "100")
		if rawVersion != "" {
			q.Set("version", rawVersion)
		}
		endpoint := strings.TrimRight(base, "/") + "/api/blueprints?" + q.Encode()
		body, hdrs, err := sccraftGetBytesRetry(client, endpoint)
		if err != nil {
			return nil, fmt.Errorf("fetch blueprints page %d: %w", page, err)
		}
		var env map[string]any
		if err := json.Unmarshal(body, &env); err != nil {
			return nil, fmt.Errorf("parse blueprints page %d: %w", page, err)
		}
		items := anyx.Slice(env["items"])
		for _, raw := range items {
			if m := anyx.StringMap(raw); m != nil {
				out = append(out, m)
			}
		}
		totalPages := page
		if pag := anyx.StringMap(env["pagination"]); pag != nil {
			if n := maybeFloat(pag["pages"]); n != nil && int(*n) > 0 {
				totalPages = int(*n)
			}
		}
		if page >= totalPages || len(items) == 0 {
			break
		}
		page++
		if remStr := hdrs.Get("ratelimit-remaining"); remStr != "" {
			if rem, err := strconv.Atoi(strings.TrimSpace(remStr)); err == nil && rem < 5 {
				time.Sleep(2 * time.Second)
				continue
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return out, nil
}
