package api

// Route is one line of the routes' table as a plugin will bring it: the seam's row (v1.go), by
// alias. Its builders — adminOnly, both, consoleOnly, .of(group) — stay the package's own until
// the seam is cut; a plugin cannot build a line to-day.
type Route = route

// Routes is what a plugin gives of routes: the lines of its group, to be mounted by Register
// under the plugin's state. DECLARED only — no mount stands: the seam is cut with the door step,
// and until then a plugin's routes stay where they are, the tasks' seventeen among them. The
// contract names the shape so that a plugin written to it compiles: the lines are joined under
// the plugin's group, answer 404 naming the plugin while it is off, and return over what stood
// when it is on again (docs/plugins-contract.md §1.3).
type Routes interface{ Routes() []Route }
