//go:build darwin && !ios && (amd64 || arm64)

package region

import ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"

func current() (s Settings) {
	if ns.Load() != nil {
		return s
	}
	ns.Pool(func() {
		locale := ns.Send(ns.Class("NSLocale"), "currentLocale")
		value := func(key string) string {
			v, _ := ns.GoString(ns.Send(locale, "objectForKey:", ns.Constant(key)), 64)
			return v
		}
		s.Territory = value("NSLocaleCountryCode")
		switch value("NSLocaleMeasurementSystem") {
		case "U.S.":
			s.Units = US
		case "U.K.":
			s.Units = UK
		}
	})
	return s
}
