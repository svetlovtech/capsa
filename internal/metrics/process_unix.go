//go:build unix

package metrics

import (
	"math"
	"os"
	"syscall"
)

// processUsage is what the OS says of this process: the seconds of CPU it used, user and system, and the bytes
// of its resident memory — now where /proc keeps that number, else the most the process ever held. What the OS
// does not say is NaN.
func processUsage() (cpu, resident float64) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return math.NaN(), math.NaN()
	}
	cpu = float64(ru.Utime.Nano()+ru.Stime.Nano()) / 1e9
	if pages := residentPages(); pages > 0 {
		return cpu, float64(pages * int64(os.Getpagesize()))
	}
	return cpu, float64(ru.Maxrss) * maxrssUnit()
}
