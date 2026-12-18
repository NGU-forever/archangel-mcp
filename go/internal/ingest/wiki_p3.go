package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

const (
	patchNotesSource      = "patch_notes"
	patchNotesGameVersion = "patch-notes-live"
)

// wikiGameplay4xTitles lists curated 4.x gameplay, Pyro/Nyx, faction, and
// industrial overview pages on starcitizen.tools fetched alongside ship pages.
var wikiGameplay4xTitles = []string{
	"Pyro system", "Contested Zones", "PYAM-EXHANG-0-1",
	"PYAM-SUPVISR-3-4", "PYAM-SUPVISR-3-5",
	"Nyx system", "Levski", "Ruin Station", "Checkmate Station", "Orbituary",
	"Headhunters", "Citizens for Prosperity", "Rough and Ready",
	"Crafting", "Base building", "Engineering", "Server meshing",
	"Jump point", "Distribution centers", "Freight elevator",
	"Mining", "Refining", "Salvage", "Quantainium", "Long Term Persistence",
}

var alphaVerRe = regexp.MustCompile(`Alpha\s+(\d+)\.(\d+)(?:\.(\d+))?`)

type patchCandidate struct {
	title string
	major int
	minor int
	patch int
}

func parsePatchVersion(title string) (patchCandidate, bool) {
	m := alphaVerRe.FindStringSubmatch(title)
	if len(m) < 3 {
		return patchCandidate{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return patchCandidate{}, false
	}
	pat := 0
	if len(m) >= 4 && m[3] != "" {
		pat, _ = strconv.Atoi(m[3])
	}
	return patchCandidate{title: title, major: maj, minor: min, patch: pat}, true
}

func discoverRecentPatchTitles(client *http.Client) ([]string, error) {
	q := url.Values{}
	q.Set("action", "query")
	q.Set("list", "search")
	q.Set("srsearch", `intitle:"Star Citizen Alpha"`)
	q.Set("srnamespace", "*")
	q.Set("srlimit", "50")
	q.Set("format", "json")
	req, err := http.NewRequest(http.MethodGet, wikiAPI+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", wikiUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("patch notes search HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Query struct {
			Search []struct {
				Title string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	var cands []patchCandidate
	for _, s := range payload.Query.Search {
		if !strings.HasPrefix(s.Title, "Update:Star Citizen Alpha ") {
			continue
		}
		if pc, ok := parsePatchVersion(s.Title); ok && pc.major >= 4 {
			cands = append(cands, pc)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].major != cands[j].major {
			return cands[i].major > cands[j].major
		}
		if cands[i].minor != cands[j].minor {
			return cands[i].minor > cands[j].minor
		}
		return cands[i].patch > cands[j].patch
	})
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.title)
	}
	return out, nil
}

func fetchSingleWikiPageExtract(client *http.Client, title string, maxChars int) (WikiDoc, bool, error) {
	q := url.Values{}
	q.Set("action", "query")
	q.Set("format", "json")
	q.Set("prop", "extracts|info")
	q.Set("explaintext", "1")
	q.Set("exchars", strconv.Itoa(maxChars))
	q.Set("inprop", "url")
	q.Set("redirects", "1")
	q.Set("titles", title)
	req, err := http.NewRequest(http.MethodGet, wikiAPI+"?"+q.Encode(), nil)
	if err != nil {
		return WikiDoc{}, false, err
	}
	req.Header.Set("User-Agent", wikiUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return WikiDoc{}, false, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return WikiDoc{}, false, err
	}
	if resp.StatusCode >= 400 {
		return WikiDoc{}, false, fmt.Errorf("wiki HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Query struct {
			Pages map[string]json.RawMessage `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return WikiDoc{}, false, err
	}
	for _, raw := range payload.Query.Pages {
		var page map[string]any
		if err := json.Unmarshal(raw, &page); err != nil {
			continue
		}
		if _, missing := page["missing"]; missing {
			continue
		}
		extract := strings.TrimSpace(anyx.String(page["extract"]))
		if len(extract) < 80 {
			continue
		}
		t := anyx.String(page["title"])
		u := anyx.String(page["fullurl"])
		if u == "" {
			u = "https://starcitizen.tools/" + strings.ReplaceAll(t, " ", "_")
		}
		return WikiDoc{Title: t, Body: extract, URL: u}, true, nil
	}
	return WikiDoc{}, false, nil
}

// SyncPatchNotes writes pre-fetched patch notes (offline/tests) or fetches the
// latest 8 Alpha 4.x patch notes summaries from starcitizen.tools.
func SyncPatchNotes(conn *sql.DB, docs []WikiDoc, client *http.Client) (int, error) {
	runID, err := StartRun(conn, patchNotesSource, patchNotesGameVersion)
	if err != nil {
		return 0, err
	}
	if docs == nil {
		if client == nil {
			client = &http.Client{Timeout: 45 * time.Second}
		}
		titles, err := discoverRecentPatchTitles(client)
		if err != nil {
			_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
			return 0, err
		}
		for _, title := range titles {
			if len(docs) >= 8 {
				break
			}
			doc, ok, fetchErr := fetchSingleWikiPageExtract(client, title, 3500)
			if fetchErr != nil {
				continue
			}
			if ok {
				docs = append(docs, doc)
			}
			time.Sleep(60 * time.Millisecond)
		}
	}
	count, err := applyInTx(conn, func(tx *sql.Tx) (int, error) {
		if err := ClearStagedSource(tx, patchNotesSource); err != nil {
			return 0, err
		}
		if err := ClearSourceDocuments(tx, patchNotesSource, patchNotesGameVersion); err != nil {
			return 0, err
		}
		n := 0
		for _, doc := range docs {
			docVer := extractPatchNoteVersion(doc.Title)
			if docVer == "" {
				docVer = patchNotesGameVersion
			}
			if _, err := InsertDocument(tx, doc.Title, doc.Body, patchNotesSource, docVer, runID, doc.EntityID, doc.URL); err != nil {
				return n, err
			}
			n++
		}
		return n, nil
	})
	if err != nil {
		_ = FinishRun(conn, runID, "failed", nil, err.Error(), "")
		return 0, err
	}
	rc := count
	if err := FinishRun(conn, runID, "ok", &rc, "", patchNotesGameVersion); err != nil {
		return count, err
	}
	return count, nil
}
