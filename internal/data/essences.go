package data

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RePoE has no essence table for PoE2, so the modifier each essence adds per
// item class is a hand-collected table embedded in the binary. A local
// essences.json in the same format overrides it per (essence, item class).

//go:embed essences.json
var embeddedEssences []byte

// EssenceMods maps an exact item class (RePoE item_class, e.g. "Body Armour")
// to the candidate mod ids the essence adds there. An empty list means the
// essence cannot be used on that class.
type EssenceMods struct {
	Mods map[string][]string `json:"mods"`
}

// Essences is the essence table: embedded data plus local overrides.
type Essences struct {
	Version string                 `json:"version"`
	Source  string                 `json:"source"`
	ByName  map[string]EssenceMods `json:"essences"` // by in-game essence name

	Path      string `json:"-"` // override file, "" if none
	Overrides int    `json:"-"` // (essence, class) pairs taken from the override
}

// EssencesPath returns POE2_CRAFT_ESSENCES or <config dir>/poe2-craft-mcp/essences.json.
func EssencesPath() string {
	if p := os.Getenv("POE2_CRAFT_ESSENCES"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "essences.json"
	}
	return filepath.Join(dir, "poe2-craft-mcp", "essences.json")
}

// EmbeddedEssences parses the built-in table.
func EmbeddedEssences() (*Essences, error) {
	var e Essences
	if err := json.Unmarshal(embeddedEssences, &e); err != nil {
		return nil, fmt.Errorf("embedded essences.json: %w", err)
	}
	if e.ByName == nil {
		e.ByName = map[string]EssenceMods{}
	}
	return &e, nil
}

// LoadEssences returns the embedded table with the override file at path
// merged in, one (essence, item class) pair at a time. A missing file gives
// the embedded table alone.
func LoadEssences(path string) (*Essences, error) {
	e, err := EmbeddedEssences()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return e, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read essences file: %w", err)
	}
	var o Essences
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, fmt.Errorf("essences file %s: %w", path, err)
	}
	e.Path = path
	for name, om := range o.ByName {
		key := e.canonical(name)
		em, ok := e.ByName[key]
		if !ok {
			em = EssenceMods{}
		}
		mods := make(map[string][]string, len(em.Mods)+len(om.Mods))
		for class, ids := range em.Mods {
			mods[class] = ids
		}
		for class, ids := range om.Mods {
			if ids == nil {
				ids = []string{}
			}
			mods[class] = ids
			e.Overrides++
		}
		e.ByName[key] = EssenceMods{Mods: mods}
	}
	return e, nil
}

// canonical returns the table key matching name case-insensitively, or name
// itself when the table has no such essence.
func (e *Essences) canonical(name string) string {
	if _, ok := e.ByName[name]; ok {
		return name
	}
	for k := range e.ByName {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	return name
}

// Has reports whether the table has any entry for the essence.
func (e *Essences) Has(essence string) bool {
	_, ok := e.ByName[e.canonical(essence)]
	return ok
}

// ModsFor returns the candidate mod ids of essence on item class. ok is false
// when the table has no entry for the pair; an empty list with ok true means
// the essence is marked unusable on that class.
func (e *Essences) ModsFor(essence, class string) ([]string, bool) {
	em, ok := e.ByName[e.canonical(essence)]
	if !ok {
		return nil, false
	}
	ids, ok := em.Mods[class]
	return ids, ok
}
