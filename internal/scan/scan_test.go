package scan

import (
	"path/filepath"
	"testing"

	"github.com/saadrupai/breakwater/internal/detect"
)

func TestWithin(t *testing.T) {
	root := filepath.FromSlash("/ws")
	for rel, ok := range map[string]bool{"": true, ".": true, "svc/api": true, "a/../b": true, "..": false, "../x": false, "a/../../x": false, "/etc": false} {
		_, err := Within(root, rel)
		if (err == nil) != ok {
			t.Errorf("Within(%q): err=%v, want ok=%v", rel, err, ok)
		}
	}
}

func TestSelected(t *testing.T) {
	p := detect.Project{Name: "orders", Path: "services/orders"}
	for filter, want := range map[string]bool{"": true, "orders": true, "services/orders": true, "services/orders/": true, "web": false} {
		var f []string
		if filter != "" {
			f = []string{filter}
		}
		if Selected(p, f) != want {
			t.Errorf("Selected(%q) != %v", filter, want)
		}
	}
}

func TestDoRejectsMissingFolder(t *testing.T) {
	if _, err := Do(Options{Dir: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Error("missing folder should fail")
	}
}
