// Package region reports the region the user's system is set to and the units
// it measures in: what a program needs to pick a paper size or units without
// being asked.
package region

// Units is a system of measurement.
type Units uint8

const (
	// Metric measures in metres and grams.
	Metric Units = iota
	// US measures in United States customary units.
	US
	// UK is metric with miles and pints.
	UK
)

// String returns the system's name.
func (u Units) String() string {
	switch u {
	case US:
		return "US"
	case UK:
		return "UK"
	}
	return "Metric"
}

// Settings are the user's regional settings.
type Settings struct {
	// Territory is the region's ISO 3166-1 code, such as "SE"; empty when the
	// system names none.
	Territory string
	// Units is the system of measurement; [Metric] when nothing says.
	Units Units
}

// Current reads the settings: on macOS and Windows those of the user's region
// settings, elsewhere the locale of the environment (LC_ALL, then
// LC_MEASUREMENT, then LANG). It reads them on every call and may be called
// from any goroutine.
func Current() Settings { return current() }
