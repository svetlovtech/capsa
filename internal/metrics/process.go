package metrics

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// residentPages is how many pages of this process are in the memory now, as Linux's /proc says it; zero where
// there is no such file.
func residentPages() int64 {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || pages <= 0 {
		return 0
	}
	return pages
}

// maxrssUnit is what the OS counts ru_maxrss in: darwin says bytes, the others kilobytes. Linux never reaches
// this: its resident pages are read from /proc.
func maxrssUnit() float64 {
	if runtime.GOOS == "darwin" {
		return 1
	}
	return 1024
}
