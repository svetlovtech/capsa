package service

// The queue's grouping by likeness: the clusters of an inbox page, their centroids and the cosine

import (
	"math"

	"github.com/svetlovtech/capsa/internal/store"
)

// clusterEpisodes groups the episodes by the likeness of their backlog
// vectors: greedy in id order — an episode joins the first cluster whose
// centroid is within tau of it (cosine), else starts one. An episode
// without a vector is a cluster of its own. Deterministic: the order is the
// ids', the centroid is the mean of the members' vectors, and nothing is
// random. Returns the groups as indexes into the episodes.
func clusterEpisodes(episodes []store.QueueEpisode, tau float32) [][]int {
	vectors := make([][]float32, len(episodes))
	for i := range episodes {
		vectors[i] = episodes[i].Vector
	}
	var clusters [][]int
	centroids := make([][]float64, 0, len(vectors))
	for i, v := range vectors {
		joined := -1
		if len(v) > 0 {
			for k, c := range centroids {
				if c != nil && cosine(v, c) >= float64(tau) {
					joined = k
					break
				}
			}
		}
		if joined < 0 {
			clusters = append(clusters, []int{i})
			centroids = append(centroids, nil)
			joined = len(clusters) - 1
		} else {
			clusters[joined] = append(clusters[joined], i)
		}
		if len(v) > 0 {
			centroids[joined] = meanOf(vectors, clusters[joined])
		}
	}
	return clusters
}

// centroidOf is the mean of a group's vectors, in the provider's width;
// nil when a member has none, or when the mean is the zero vector, which
// is no direction to search by.
func centroidOf(episodes []store.QueueEpisode, group []int) []float32 {
	vectors := make([][]float32, len(group))
	for k, i := range group {
		if len(episodes[i].Vector) == 0 {
			return nil
		}
		vectors[k] = episodes[i].Vector
	}
	mean := meanOf(vectors, nil)
	out := make([]float32, len(mean))
	norm := 0.0
	for i, x := range mean {
		out[i] = float32(x)
		norm += x * x
	}
	if norm == 0 {
		return nil
	}
	return out
}

// meanOf is the mean of the vectors at the group's indexes — all of them
// when group is nil.
func meanOf(vectors [][]float32, group []int) []float64 {
	if len(vectors) == 0 {
		return nil
	}
	out := make([]float64, len(vectors[0]))
	n := 0
	each := func(i int) {
		for k := range out {
			out[k] += float64(vectors[i][k])
		}
		n++
	}
	if group == nil {
		for i := range vectors {
			each(i)
		}
	} else {
		for _, i := range group {
			each(i)
		}
	}
	for k := range out {
		out[k] /= float64(n)
	}
	return out
}

// cosine is the cosine of two vectors, in double precision.
func cosine(a []float32, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), b[i]
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
