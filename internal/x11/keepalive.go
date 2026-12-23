package x11

import (
	"os"
	"runtime"
)

func keepAlive(files []*os.File) { runtime.KeepAlive(files) }
