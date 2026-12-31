package capsa

import "strings"

// Status is the outcome of one check of the doctor's report.
type Status string

const (
	// StatusOK: the check found what capsa needs.
	StatusOK Status = "ok"
	// StatusWarn: the server can be used, and the check says what to run.
	StatusWarn Status = "warn"
	// StatusFailed: a process of capsa cannot start against this server.
	StatusFailed Status = "failed"
)

// Check is one line of the doctor's report: its name, status, what it found and the fix.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Report is what `capsa doctor` answers. Ready is true when no check failed;
// IndexesBuilt names the indexes this run created, which the server cannot list.
type Report struct {
	URL          string   `json:"url"`
	Mode         string   `json:"mode,omitempty"`
	Storage      string   `json:"storage,omitempty"`
	IndexesBuilt []string `json:"indexes_built"`
	Checks       []Check  `json:"checks"`
	Ready        bool     `json:"ready"`
}

func (r *Report) setReady() {
	r.Ready = true
	for _, c := range r.Checks {
		if c.Status == StatusFailed {
			r.Ready = false
		}
	}
}

// DoctorOption changes what the doctor examines.
type DoctorOption func(*doctorConfig)

// doctorConfig is what the options set.
type doctorConfig struct {
	// identity is what a vector of the configured model, recipe and width is recorded with; "": no vectors check.
	identity string
	// width is the width the index of the vector search is built at; 0: no provider, no index and no check.
	width uint
	// half says the index of the vector search is over halfvec at that width (CAPSA_VECTOR_HALF).
	half bool
	// plugins is the list CAPSA_PLUGINS names, as its parse read it; nil: the variable is unset, the console's rows decide.
	plugins []string
}

// WithPlugins gives the `plugins` check the list CAPSA_PLUGINS was parsed into. The check stands
// without it, as an unset variable: nil is an unset CAPSA_PLUGINS, and the console's rows decide.
func WithPlugins(configured []string) DoctorOption {
	return func(c *doctorConfig) { c.plugins = configured }
}

// WithVectorIdentity adds the `vectors` check: the chunks whose stored vector
// the configured identity did not make are counted, and a warning names `capsa index`.
func WithVectorIdentity(identity string) DoctorOption {
	return func(c *doctorConfig) { c.identity = identity }
}

// WithVectorWidth adds the `index` check of the store on PostgreSQL: the index of the vector search is built
// at the width given, as at every start, and the check says whether it stands.
func WithVectorWidth(width uint) DoctorOption {
	return func(c *doctorConfig) { c.width = width }
}

// WithVectorHalf says the `index` check builds the index over halfvec, as a start does under CAPSA_VECTOR_HALF.
// It stands after WithVectorWidth; the form is asked with the width alone.
func WithVectorHalf(half bool) DoctorOption {
	return func(c *doctorConfig) { c.half = half }
}

func (r *Report) add(name string, status Status, detail, fix string) {
	r.Checks = append(r.Checks, Check{Name: name, Status: status, Detail: strings.TrimSpace(detail), Fix: strings.TrimSpace(fix)})
}

func firstLine(s string) string {
	if line, _, found := strings.Cut(s, "\n"); found {
		return line
	}
	return s
}
