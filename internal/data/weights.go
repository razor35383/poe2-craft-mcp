package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// The PoE2 client data does not carry real spawn weights: every item affix has
// weight 0 (cannot roll) or 1 (can roll). Probabilities therefore use
// estimated weights, which a local weights.json can override.

// Bracket assigns Weight to mods whose required level is at least MinLevel.
type Bracket struct {
	MinLevel int     `json:"min_level"`
	Weight   float64 `json:"weight"`
}

// Weights is the estimated-weight model plus user overrides.
type Weights struct {
	Brackets        []Bracket          `json:"level_brackets"`
	TypeMultipliers map[string]float64 `json:"type_multipliers"`
	Mods            map[string]float64 `json:"mods"`

	Path   string `json:"-"` // file the overrides came from, "" if none
	Loaded bool   `json:"-"`
}

// DefaultBrackets is the built-in guess: higher tiers (higher required level)
// are rarer. It is an assumption, not data.
var DefaultBrackets = []Bracket{
	{MinLevel: 0, Weight: 1000},
	{MinLevel: 45, Weight: 700},
	{MinLevel: 60, Weight: 400},
	{MinLevel: 75, Weight: 200},
	{MinLevel: 82, Weight: 100},
}

// WeightsPath returns POE2_CRAFT_WEIGHTS or <config dir>/poe2-craft-mcp/weights.json.
func WeightsPath() string {
	if p := os.Getenv("POE2_CRAFT_WEIGHTS"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "weights.json"
	}
	return filepath.Join(dir, "poe2-craft-mcp", "weights.json")
}

// LoadWeights reads the overrides file; a missing file gives the defaults.
func LoadWeights(path string) (*Weights, error) {
	w := &Weights{Brackets: DefaultBrackets, Path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		w.Path = ""
		return w, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read weights file: %w", err)
	}
	var f Weights
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("weights file %s: %w", path, err)
	}
	if len(f.Brackets) > 0 {
		w.Brackets = f.Brackets
	}
	w.TypeMultipliers = f.TypeMultipliers
	w.Mods = f.Mods
	w.Loaded = true
	sort.Slice(w.Brackets, func(i, j int) bool { return w.Brackets[i].MinLevel < w.Brackets[j].MinLevel })
	return w, nil
}

// Source values reported next to each weight.
const (
	SourceOverride  = "override"
	SourceEstimated = "estimated"
)

// For returns the weight of m on a base whose raw data weight is raw (0 or
// 1 in PoE2 data), and where the number came from.
func (w *Weights) For(m *Mod, raw int) (float64, string) {
	if raw <= 0 {
		return 0, ""
	}
	if v, ok := w.Mods[m.ID]; ok {
		return v, SourceOverride
	}
	est := 0.0
	for _, b := range w.Brackets {
		if m.Level >= b.MinLevel {
			est = b.Weight
		}
	}
	if mul, ok := w.TypeMultipliers[m.Type]; ok {
		est *= mul
	}
	return est, SourceEstimated
}
