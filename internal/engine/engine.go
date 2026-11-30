// Package engine talks to the Python CTranslate2 worker and supervises its install.
package engine

import "context"

// Item is one string to translate. Source is already resolved (not "auto").
type Item struct {
	Text   string
	Source string
	Target string
}

// Translation is one worker result.
type Translation struct {
	Text         string
	ModelVersion string
}

// Status is the process the API reports on /health. State is building, ready, or error.
type Status struct {
	State       string
	ModelsReady bool
	LastError   string
	Loaded      []string
}

// Translator is the machine-translation backend. A hit in the HTTP cache must
// not call Translate.
type Translator interface {
	Translate(ctx context.Context, items []Item) ([]Translation, error)
	ModelVersion(source, target string) (string, bool)
	Status() Status
}

// Reloader wakes a supervisor after an admin changes language pairs or threads.
type Reloader interface {
	Reload()
}
