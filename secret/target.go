package secret

import (
	"fmt"
	"strings"
	"unicode"
)

// targetName is the Credential Manager name of a secret,
// "OnePlatform:<service>/<account>". Credential Manager ignores case and has
// one string for both names, so what would make two secrets one is escaped:
// capitals and other letters that compare equal, "%", and "/" in a service.
func targetName(service, account string) string {
	var b strings.Builder
	b.WriteString("OnePlatform:")
	escape := func(s string, slash bool) {
		for _, r := range s {
			if r == '%' || slash && r == '/' || unicode.ToLower(r) != r || unicode.ToLower(unicode.ToUpper(r)) != r {
				fmt.Fprintf(&b, "%%%X;", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	escape(service, true)
	b.WriteByte('/')
	escape(account, false)
	return b.String()
}
