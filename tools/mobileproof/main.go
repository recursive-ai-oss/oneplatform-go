// Command mobileproof is the smallest app that exercises the mobile loaders: it
// fills its window with a colour, changes it and logs a line on a touch,
// follows the lifecycle, and keeps thousands of goroutines and the garbage
// collector busy.
//
//	oneapp build --target android tools/mobileproof
//	oneapp build --target ios-simulator tools/mobileproof
package main

import (
	"fmt"
	"runtime"
	"sync"
	"time"
)

// churn runs rounds of goroutines that allocate, and a garbage collection, for
// ever; report receives a line about each round.
func churn(report func(string)) {
	const workers = 2000
	for round := 1; ; round++ {
		var wg sync.WaitGroup
		sums := make(chan int, workers)
		for w := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				keep := map[int][]byte{}
				for i := range 32 {
					keep[i] = make([]byte, 512+w%64)
					keep[i][0] = 1
				}
				runtime.Gosched()
				n := 0
				for _, b := range keep {
					n += int(b[0])
				}
				sums <- n
			}()
		}
		runtime.GC()
		wg.Wait()
		total := 0
		for range workers {
			total += <-sums
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		report(fmt.Sprintf("round %d: %d goroutines done, sum ok %v, gc cycles %d, %s",
			round, workers, total == workers*32, m.NumGC, recovered()))
		time.Sleep(2 * time.Second)
	}
}

// recovered faults on purpose: a nil dereference must still become a Go panic
// inside a process whose signal handlers belong to the platform.
func recovered() (msg string) {
	defer func() { msg = fmt.Sprintf("recovered %v", recover() != nil) }()
	var p *[1]int
	p[0]++
	return ""
}

func describe() string {
	return fmt.Sprintf("GOOS=%s GOARCH=%s cpus=%d", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
}
