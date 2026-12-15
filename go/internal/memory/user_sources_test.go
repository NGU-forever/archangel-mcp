package memory

import (
	"path/filepath"
	"testing"
)

func TestUserSourcesAppendAndHotReload(t *testing.T) {
	ResetUserSourcesCache()
	path := filepath.Join(t.TempDir(), "SOURCES.md")
	t.Setenv("SC_SEARCH_USER_SOURCES", path)

	if got := LoadUserSources(); len(got) != 0 {
		t.Fatalf("expected empty sources before file creation, got %+v", got)
	}

	added, err := AppendSource("SPViewer", "https://www.spviewer.eu/", "loadout", "喜欢用 SPViewer 看船参")
	if err != nil {
		t.Fatalf("AppendSource: %v", err)
	}
	if added.Domain != "loadout" || added.SiteName != "SPViewer" {
		t.Fatalf("unexpected added source: %+v", added)
	}

	loaded := LoadUserSources()
	if len(loaded) != 1 || loaded[0].URL != "https://www.spviewer.eu/" || loaded[0].Domain != "loadout" {
		t.Fatalf("LoadUserSources=%+v", loaded)
	}

	if _, err := AppendSource("Bad", "ftp://invalid.example", "trade", ""); err == nil {
		t.Fatalf("expected invalid scheme error")
	}
}
