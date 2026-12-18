package overlay

import (
	"strings"
	"testing"
)

func TestDecodeDBManifestMinSchemaCompat(t *testing.T) {
	sha := strings.Repeat("a", 64)
	// Forward-compatible: schema_version=2, min_schema_version=1 passes client supporting 1.
	raw := `{"schema_version":2,"min_schema_version":1,"raw_sha256":"` + sha + `","gzip_sha256":"` + sha + `","url":"https://example.com/db.gz"}`
	if _, err := DecodeDBManifest([]byte(raw)); err != nil {
		t.Fatalf("expected compatible manifest, got err=%v", err)
	}
	// Breaking: min_schema_version=2 rejected with upgrade hint.
	rawBreak := `{"schema_version":3,"min_schema_version":2,"raw_sha256":"` + sha + `","gzip_sha256":"` + sha + `","url":"https://example.com/db.gz"}`
	if _, err := DecodeDBManifest([]byte(rawBreak)); err == nil || !strings.Contains(err.Error(), "upgrade") {
		t.Fatalf("expected upgrade error, got err=%v", err)
	}
	// Legacy manifest without min_schema_version still enforces exact match.
	rawLegacy := `{"schema_version":2,"raw_sha256":"` + sha + `","gzip_sha256":"` + sha + `","url":"https://example.com/db.gz"}`
	if _, err := DecodeDBManifest([]byte(rawLegacy)); err == nil {
		t.Fatalf("expected legacy schema_version mismatch error")
	}
}
