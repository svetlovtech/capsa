package service

import "testing"

// BenchmarkPasswordHash is the wall of one password hash at 600,000
// iterations on the host it runs on: `-benchtime=1x` is one wall, the
// figure P3e's report carries.
func BenchmarkPasswordHash(b *testing.B) {
	for b.Loop() {
		if _, err := hashPassword(testPassword); err != nil {
			b.Fatal(err)
		}
	}
}
