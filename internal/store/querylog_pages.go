package store

// QueryLogHits is how many concepts a logged search keeps: the keys of the
// first hits of its answer, a concept once — the most a picture of the log
// lights for one search, and the most a row carries.
const QueryLogHits = 8

// QueryLogFoldPage is one page of the janitor's fold: a page costs its rows,
// not the label, at any depth of the log.
const QueryLogFoldPage = 1000

// QueryLogPrunePage is one page of the retention's delete: the oldest folded rows.
const QueryLogPrunePage = 1000
