package worker

import (
	"testing"

	"github.com/frankxiong/sc-search/internal/router"
)

func TestNativeToolNamesValidatePlaybooks(t *testing.T) {
	names := NativeToolNames()
	if len(names) == 0 {
		t.Fatal("NativeToolNames returned no tools")
	}
	if !names["sc_resolve_name"] {
		t.Fatal("NativeToolNames must include sc_resolve_name")
	}
	if err := router.ValidatePlaybooks(names); err != nil {
		t.Fatalf("intent_tools.json validation failed: %v", err)
	}
}
