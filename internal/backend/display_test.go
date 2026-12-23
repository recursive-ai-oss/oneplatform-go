package backend

import "testing"

func TestNameDisplays(t *testing.T) {
	ds := []Display{{}, {Name: "HDMI-1"}, {}}
	NameDisplays(ds)
	if ds[0].Name != "Display 1" || ds[1].Name != "HDMI-1" || ds[2].Name != "Display 3" {
		t.Errorf("names %q, %q, %q", ds[0].Name, ds[1].Name, ds[2].Name)
	}
}
