package memory

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// UserSource is one user-curated external Star Citizen website from the private
// SOURCES.md file. It takes precedence over public verify_sources.
type UserSource struct {
	Domain    string `json:"domain"`
	SiteName  string `json:"site_name"`
	URL       string `json:"url"`
	UsageNote string `json:"usage_note,omitempty"`
	AddedAt   string `json:"added_at,omitempty"`
}

const (
	maxSourceNameRunes = 80
	maxSourceURLRunes  = 300
	maxSourceNoteRunes = 200
	userSourcesHeader  = "# 个人星际公民宝藏网站导航 (Private SOURCES.md)\n\n" +
		"| 网站名称 | 域名 / URL | 领域 | 记录时间 | 备注 |\n" +
		"| :--- | :--- | :--- | :--- | :--- |\n"
)

var sourceCache struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	loaded  bool
	entries []UserSource
}

// LoadUserSources returns the user's private SOURCES.md entries, hot-reloading
// on mtime/size changes. Missing or unreadable files return nil.
func LoadUserSources() []UserSource {
	sourceCache.mu.Lock()
	defer sourceCache.mu.Unlock()
	path := ResolveUserSourcesPath()
	if path == "" {
		resetSourceCacheLocked("")
		return nil
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		resetSourceCacheLocked(path)
		return nil
	}
	if sourceCache.loaded && path == sourceCache.path &&
		st.Size() == sourceCache.size && st.ModTime().Equal(sourceCache.modTime) {
		return append([]UserSource(nil), sourceCache.entries...)
	}
	raw, err := readFileLimited(path, maxPrivateFileBytes)
	if err != nil {
		resetSourceCacheLocked(path)
		return nil
	}
	entries := parseUserSources(string(raw))
	sourceCache.path = path
	sourceCache.modTime = st.ModTime()
	sourceCache.size = st.Size()
	sourceCache.entries = entries
	sourceCache.loaded = true
	return append([]UserSource(nil), entries...)
}

// ResetUserSourcesCache drops the in-memory cache (tests/explicit reloads).
func ResetUserSourcesCache() {
	sourceCache.mu.Lock()
	defer sourceCache.mu.Unlock()
	resetSourceCacheLocked("")
}

func resetSourceCacheLocked(path string) {
	sourceCache.path = path
	sourceCache.entries = nil
	sourceCache.loaded = false
	sourceCache.size = -1
}

// AppendSource validates and appends one trusted external site to the user's
// private SOURCES.md.
func AppendSource(siteName, rawURL, domain, note string) (UserSource, error) {
	siteName = sanitizeLine(siteName, maxSourceNameRunes)
	rawURL = sanitizeLine(rawURL, maxSourceURLRunes)
	domain = normalizeSourceDomain(domain)
	note = sanitizeLine(note, maxSourceNoteRunes)
	if siteName == "" {
		return UserSource{}, errors.New("memory: site_name is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return UserSource{}, errors.New("memory: url must be a valid http/https URL")
	}
	path := ResolveUserSourcesPath()
	if path == "" {
		return UserSource{}, errors.New("memory: cannot resolve private SOURCES.md path")
	}
	unlock, err := acquireLock(path)
	if err != nil {
		return UserSource{}, err
	}
	defer unlock()
	existing, err := readTipFile(path)
	if err != nil {
		return UserSource{}, err
	}
	if existing == "" {
		existing = userSourcesHeader
	} else if !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	today := time.Now().Format("2006-01-02")
	row := fmt.Sprintf("| %s | %s | %s | %s | %s |\n",
		escapeMDCell(siteName), escapeMDCell(rawURL), escapeMDCell(domain), today, escapeMDCell(note))
	updated := existing + row
	if len(updated) > maxPrivateFileBytes {
		return UserSource{}, fmt.Errorf("memory: private SOURCES.md exceeds %d bytes", maxPrivateFileBytes)
	}
	if err := atomicWriteFile(path, []byte(updated), 0o600); err != nil {
		return UserSource{}, err
	}
	ResetUserSourcesCache()
	return UserSource{
		Domain: domain, SiteName: siteName, URL: rawURL, UsageNote: note, AddedAt: today,
	}, nil
}

func parseUserSources(md string) []UserSource {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := []UserSource{}
	seen := map[string]bool{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := splitMDCells(line)
		if len(cells) < 2 || isSeparatorRow(cells) {
			continue
		}
		name := cleanMDCell(cells[0])
		rawURL := extractURLFromCell(cells[1])
		if name == "" || rawURL == "" || strings.EqualFold(name, "网站名称") {
			continue
		}
		domain := ""
		note := ""
		if len(cells) >= 3 {
			domain = normalizeSourceDomain(cleanMDCell(cells[2]))
		}
		if len(cells) >= 5 {
			note = cleanMDCell(cells[4])
		} else if len(cells) >= 4 {
			note = cleanMDCell(cells[3])
		}
		if domain == "" {
			domain = inferSourceDomain(name, rawURL, note)
		}
		key := domain + "\x00" + rawURL
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, UserSource{
			Domain: domain, SiteName: name, URL: rawURL, UsageNote: note,
		})
	}
	return out
}

func splitMDCells(line string) []string {
	trimmed := strings.Trim(strings.TrimSpace(line), "|")
	parts := strings.Split(trimmed, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isSeparatorRow(cells []string) bool {
	for _, c := range cells {
		c = strings.Trim(strings.TrimSpace(c), ":-")
		if c != "" {
			return false
		}
	}
	return true
}

func cleanMDCell(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func extractURLFromCell(s string) string {
	s = cleanMDCell(s)
	for _, field := range strings.Fields(s) {
		field = strings.Trim(field, "()[]<>.,;\"'")
		if idx := strings.Index(field, "http://"); idx >= 0 {
			return field[idx:]
		}
		if idx := strings.Index(field, "https://"); idx >= 0 {
			return field[idx:]
		}
	}
	return ""
}

func escapeMDCell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

func normalizeSourceDomain(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "trade", "trade_route", "prices", "commodity":
		return "trade"
	case "mission", "missions":
		return "mission"
	case "blueprint", "crafting":
		return "blueprint"
	case "loadout", "ship_loadout":
		return "loadout"
	case "mining":
		return "mining"
	case "ship", "ships":
		return "ship"
	case "wiki":
		return "wiki"
	case "general":
		return "general"
	default:
		return inferSourceDomain(s, "", s)
	}
}

func inferSourceDomain(name, rawURL, note string) string {
	hay := strings.ToLower(name + " " + rawURL + " " + note)
	switch {
	case strings.Contains(hay, "erkul") || strings.Contains(hay, "spviewer") || strings.Contains(hay, "改装") || strings.Contains(hay, "配装"):
		return "loadout"
	case strings.Contains(hay, "regolith") || strings.Contains(hay, "scminer") || strings.Contains(hay, "采矿") || strings.Contains(hay, "矿"):
		return "mining"
	case strings.Contains(hay, "uex") || strings.Contains(hay, "trade") || strings.Contains(hay, "跑商") || strings.Contains(hay, "贸易"):
		return "trade"
	case strings.Contains(hay, "scmdb") || strings.Contains(hay, "蓝图") || strings.Contains(hay, "制造") || strings.Contains(hay, "craft"):
		return "blueprint"
	case strings.Contains(hay, "mission") || strings.Contains(hay, "任务") || strings.Contains(hay, "声望"):
		return "mission"
	case strings.Contains(hay, "wiki") || strings.Contains(hay, "维基") || strings.Contains(hay, "汉化"):
		return "wiki"
	case strings.Contains(hay, "ship") || strings.Contains(hay, "飞船") || strings.Contains(hay, "fleetyards"):
		return "ship"
	default:
		return "general"
	}
}
