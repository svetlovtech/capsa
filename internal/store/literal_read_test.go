package store

// lines is a page as a test reads it: each line's path and number.
func lines(page *LiteralPage) [][2]any {
	if len(page.Matches) == 0 {
		return nil
	}
	out := make([][2]any, len(page.Matches))
	for i := range page.Matches {
		out[i] = [2]any{page.Matches[i].Path, page.Matches[i].Line}
	}
	return out
}
