//go:build windows

package uia

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Diagnostics for tracing how UI Automation routes events to the provider.
// They are off unless the ONEPLATFORM_UIA_PROBE environment variable lists
// them, comma separated: "noadvise" (the root stops answering
// IRawElementProviderAdviseEvents), "opts=<n>" (the ProviderOptions value
// the elements report) and "log" (append QueryInterface and advise calls to
// the file named by ONEPLATFORM_UIA_PROBE_LOG).
var (
	probeOnce sync.Once
	probeSet  map[string]string
	probeMu   sync.Mutex
	probeFile *os.File
)

func probeInit() {
	probeSet = map[string]string{}
	for _, f := range strings.Split(os.Getenv("ONEPLATFORM_UIA_PROBE"), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
		if k != "" {
			probeSet[k] = v
		}
	}
	if _, ok := probeSet["log"]; ok {
		if p := os.Getenv("ONEPLATFORM_UIA_PROBE_LOG"); p != "" {
			probeFile, _ = os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		}
	}
}

func probeOn(name string) bool {
	probeOnce.Do(probeInit)
	_, ok := probeSet[name]
	return ok
}

func providerOptions() int32 {
	if probeOn("opts") {
		if v, err := strconv.ParseInt(probeSet["opts"], 0, 32); err == nil {
			return int32(v)
		}
	}
	// ProviderOptions_ServerSideProvider | ProviderOptions_UseComThreading
	// (https://learn.microsoft.com/windows/win32/api/uiautomationcore/ne-uiautomationcore-provideroptions).
	// Without ServerSideProvider the core treats the element as a client-side
	// one and drops the events raised for it.
	return 0x22
}

func probeLog(format string, args ...any) {
	probeOnce.Do(probeInit)
	if probeFile == nil {
		return
	}
	probeMu.Lock()
	fmt.Fprintf(probeFile, format+"\n", args...)
	probeMu.Unlock()
}
