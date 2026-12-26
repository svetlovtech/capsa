package embed

import (
	"errors"
	"net/url"
	"strings"
)

// The endpoint's rules are four sentinels. A door that names its setting — the composition root does — chooses its
// own sentence by errors.Is; the constructor wraps them under the package's name. None names a setting or quotes
// an address.
var (
	// ErrBaseURLRequired: the address is empty once trimmed.
	ErrBaseURLRequired = errors.New("embeddings base URL is required")
	// ErrBaseURLShape: the address as written is not an http or https URL with a host.
	ErrBaseURLShape = errors.New("not an http(s) URL")
	// ErrModelRequired: the model is empty once trimmed.
	ErrModelRequired = errors.New("embeddings model is required")
	// ErrDataCollection: the data collection is neither empty nor DenyDataCollection.
	ErrDataCollection = errors.New(`embeddings data collection must be "deny" or empty`)
)

// requireBaseURL refuses an address that is empty once trimmed: the space around it and the slash at its end.
func requireBaseURL(raw string) error {
	if strings.TrimSuffix(strings.TrimSpace(raw), "/") == "" {
		return ErrBaseURLRequired
	}
	return nil
}

// httpURL says whether a string is an http or https URL with a host.
func httpURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ErrBaseURLShape
	}
	return nil
}

// requireModel refuses a model that is empty once trimmed.
func requireModel(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return ErrModelRequired
	}
	return nil
}

// requireDataCollection refuses a data collection that is neither empty nor the one value.
func requireDataCollection(value string) error {
	if value != "" && value != DenyDataCollection {
		return ErrDataCollection
	}
	return nil
}

// Validate refuses a configuration the endpoint cannot be asked: the address's presence; then, for an address that
// is written, in order, its form and its model; the data collection always. It answers every refusal it finds, each
// a sentinel of the package, and mutates nothing: an address of space alone is both, absent once trimmed and not a
// URL as written. The form is judged as the address is written — a door's rule, the constructor's alone excepted.
func (cfg *OpenAIConfig) Validate() error {
	var errs []error
	if err := requireBaseURL(cfg.BaseURL); err != nil {
		errs = append(errs, err)
	}
	if cfg.BaseURL != "" {
		if err := httpURL(cfg.BaseURL); err != nil {
			errs = append(errs, err)
		}
		if err := requireModel(cfg.Model); err != nil {
			errs = append(errs, err)
		}
	}
	if err := requireDataCollection(cfg.DataCollection); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
