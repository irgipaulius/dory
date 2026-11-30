// Package detect identifies the source language in pure Go.
package detect

import (
	"strings"
	"unicode"

	"github.com/pemistahl/lingua-go"
)

// Result is one detection.
type Result struct {
	Language      string
	Confidence    float64
	AlreadyTarget bool
}

// Detector is safe for concurrent use.
type Detector struct {
	inner lingua.LanguageDetector
}

// New builds a detector limited to the languages Dory ships models for.
func New() *Detector {
	langs := []lingua.Language{
		lingua.English,
		lingua.German,
		lingua.French,
		lingua.Spanish,
		lingua.Italian,
		lingua.Dutch,
		lingua.Portuguese,
		lingua.Polish,
	}
	return &Detector{
		inner: lingua.NewLanguageDetectorBuilder().
			FromLanguages(langs...).
			Build(),
	}
}

// Detect returns the ISO 639-1 code, confidence, and whether the text is already in target.
func (d *Detector) Detect(text, target string) Result {
	target = strings.ToLower(strings.TrimSpace(target))
	if target == "" {
		target = "en"
	}
	text = strings.TrimSpace(text)
	if text == "" || !hasLetter(text) {
		return Result{Language: target, Confidence: 0, AlreadyTarget: true}
	}
	lang, ok := d.inner.DetectLanguageOf(text)
	if !ok {
		return Result{Language: "und", Confidence: 0, AlreadyTarget: false}
	}
	code := strings.ToLower(lang.IsoCode639_1().String())
	conf := d.inner.ComputeLanguageConfidence(text, lang)
	return Result{
		Language:      code,
		Confidence:    conf,
		AlreadyTarget: code == target,
	}
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
