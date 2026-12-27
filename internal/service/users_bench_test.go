package service

import "testing"

// BenchmarkPasswordHash is the wall of one password hash at 600,000
// iterations on the host it runs on: `-benchtime=1x` is one wall.
func BenchmarkPasswordHash(b *testing.B) {
	// The TestMain lowered the count for the tests: the wall measured is the production count's.
	b.Cleanup(lowerPasswordIterations(productionIterations))
	for b.Loop() {
		if _, err := hashPassword(testPassword); err != nil {
			b.Fatal(err)
		}
	}
}
