package store

import "time"

// TrashedConcept is a row of a base's trash: what the listing of the trash shows. Version is the version the
// concept was deleted at and DeletedAt the instant of its delete. Held says a live lease sits on the concept and
// LiveAgain that a live concept stands on its path in the base — a write took the path after the delete: the
// restore refuses the first and answers the write's conflict to the second.
type TrashedConcept struct {
	Path      string    `json:"path"`
	Type      string    `json:"type"`
	Title     string    `json:"title"`
	Version   int       `json:"version"`
	DeletedAt time.Time `json:"deleted_at"`
	Held      bool      `json:"-"`
	LiveAgain bool      `json:"-"`
}

// TrashCursor is where a listing of the trash stopped: the instant of its last row's delete and that row's id.
type TrashCursor struct {
	DeletedAt time.Time `json:"deleted_at"`
	ID        int64     `json:"id"`
}

// TrashPage is one page of a base's trash, the newest deletion first: Next is empty when no row stands after it.
type TrashPage struct {
	Rows []TrashedConcept
	Next TrashCursor
}

// TrashPurge is what one request of the purge answers: how many concepts went, how many a live lease keeps
// waiting, whether the page came back full — concepts may still stand to go —, and the hashes in the file store
// the gone concepts' assets cited and no row of the database cites any more. Another database may cite them: the
// service asks every one before the file store's Delete.
type TrashPurge struct {
	Gone  int64
	Held  int64
	More  bool
	Freed []string
}

// TrashPageLimit is a page of a base's trash when the caller names no limit.
const TrashPageLimit = 100

// TrashPurgePage bounds a pass of the purge: one request in a database takes at most this many concepts, and a
// page that comes back full goes on at the worker's next pass.
const TrashPurgePage = 500
