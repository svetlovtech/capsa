//go:build !unix

package metrics

import "math"

// processUsage is NaN where no portable call says it: the server runs on Linux, and a scrape there reads it.
func processUsage() (cpu, resident float64) {
	return math.NaN(), math.NaN()
}
