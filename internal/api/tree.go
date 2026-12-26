package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// treeView is the tree as the route answers it: the bundle, the prefix and the depth asked — the screen's filter,
// read back — and the store's rows: a folder's path, its level, the documents under it and their bytes.
// Identifiers and numbers alone; a content is never here.
type treeView struct {
	Bundle string `json:"bundle"`
	Prefix string `json:"prefix"`
	Depth  int    `json:"depth"`
	*store.Tree
}

// bundleTree answers the tree of a bundle: the folder prefix asked and the levels under it, down to the depth
// asked, each with the count of the documents under it and their bytes — one read, the first page of at most
// 500 rows with its cursor. The depth is 1 when it is not asked; one that is not a number from 1 to 8, and a
// prefix outside the path's grammar, are refused before anything is read. The token's restriction holds as on
// every read: a bundle it was not given answers as an unknown one.
func (h *Handler) bundleTree(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	q := store.TreeQuery{Prefix: r.URL.Query().Get("prefix"), After: r.URL.Query().Get("after"), Depth: 1}
	if asked := r.URL.Query().Get("depth"); asked != "" {
		depth, err := strconv.Atoi(asked)
		if err != nil {
			respond(w, nil, fmt.Errorf("%w: %q is not a number", service.ErrInvalidDepth, asked))
			return
		}
		q.Depth = depth
	}
	tree, err := h.svc.BundleTree(r.Context(), adminToken(r), slug, q)
	if err != nil {
		respond(w, nil, err)
		return
	}
	prefix := strings.Trim(q.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	respond(w, treeView{Bundle: slug, Prefix: prefix, Depth: q.Depth, Tree: tree}, nil)
}
