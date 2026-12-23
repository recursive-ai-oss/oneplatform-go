package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalInstanceWithALongTemporaryFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no shared /tmp to fall back to")
	}
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 90))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", long)
	li, err := AcquireLocal(t.Context(), "org.example.LongPath", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer li.Close()
	if !li.Primary() || !strings.HasPrefix(li.path, "/tmp/oneplatform-") {
		t.Errorf("primary %v at %s", li.Primary(), li.path)
	}
}
