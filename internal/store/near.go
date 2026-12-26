package store

// NearPage is how many waiting concepts a pass takes at most.
const NearPage = 256

// NearEdge is one near edge as a read answers it: the neighbour's path and
// title, and its score — the cosine between the concept's mean vector and the
// neighbour's nearest chunk. No text is here.
type NearEdge struct {
	Path  string  `json:"path"`
	Title string  `json:"title"`
	Score float32 `json:"score"`
}

// NearPairsLimit is how many pairs one page of a base's duplicates answers at most.
const NearPairsLimit = 100

// NearPairsCursor is where a page of a base's duplicates stopped: the last row's place under the page's order —
// its score as the server prints it, and its two paths. The score travels as printed: cast back, it is the real
// the row holds, and a page behind the cursor neither skips a row nor repeats one where rows share a score.
type NearPairsCursor struct {
	Score string `json:"score"`
	A     string `json:"a"`
	B     string `json:"b"`
}

// NearPairsQuery is one page of a base's duplicates asked of the store. BundleID is the base's id and Model the
// identity that made the edges. After is where the page before stopped — nil for the first page; Limit is
// brought to NearPairsLimit under one or above it.
type NearPairsQuery struct {
	BundleID string
	Model    string
	After    *NearPairsCursor
	Limit    int
}

// NearPair is one pair of near documents: their two paths in path order, the better of the edge's two weights —
// the cosine between one document's mean vector and the other's nearest chunk, 1 the nearest: a figure, never a
// verdict —, Both where the edge stands each way, and each document's version and status. Identifiers and figures
// alone: no title, no description and no line of a body. ScoreText is the score as the server printed it: a page's
// cursor carries it, and no answer does.
type NearPair struct {
	A         string  `json:"a"`
	B         string  `json:"b"`
	Score     float32 `json:"score"`
	Both      bool    `json:"both"`
	VersionA  int     `json:"a_version"`
	StatusA   string  `json:"a_status"`
	VersionB  int     `json:"b_version"`
	StatusB   string  `json:"b_status"`
	ScoreText string  `json:"-"`
}

// NearPairsPage is one page of a base's duplicates: how many pairs stand, how many both ways, the page's rows in
// the page's order — the heaviest first —, and Next where the next page starts, nil on the last page. The rows are
// never a nil list.
type NearPairsPage struct {
	Total  int64            `json:"total"`
	Mutual int64            `json:"mutual"`
	Pairs  []NearPair       `json:"pairs"`
	Next   *NearPairsCursor `json:"-"`
}
