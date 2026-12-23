package shell

import "testing"

func FuzzSharedFiles(f *testing.F) {
	f.Add([]byte(`<xbel><bookmark href="file:///a"><info/></bookmark></xbel>`), "[Default Applications]\na/b=c.desktop;\n")
	f.Fuzz(func(t *testing.T, xbel []byte, list string) {
		if marks, err := parseBookmarks(xbel); err == nil {
			if _, err := parseBookmarks(formatBookmarks(marks)); err != nil && len(marks) == 0 {
				t.Fatalf("an empty list did not read back: %v", err)
			}
		}
		_ = rewriteDefaults(list, map[string]string{"a/b": "d.desktop"}, "c.desktop")
	})
}
