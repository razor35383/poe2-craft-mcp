package data

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Game identifies which game the data belongs to. Only PoE2 is supported, but
// the field is kept in the model so a PoE1 source can be added later.
const Game = "poe2"

const repoeBase = "https://repoe-fork.github.io/poe2/"

// TagWeight is one entry of a mod's spawn_weights list.
type TagWeight struct {
	Tag    string `json:"tag"`
	Weight int    `json:"weight"`
}

// Mod is an affix as described by RePoE.
type Mod struct {
	ID          string
	Name        string
	Domain      string
	GenType     string // prefix | suffix | ...
	Groups      []string
	Type        string
	Level       int
	Text        string
	Spawn       []TagWeight
	EssenceOnly bool
}

// Base is an item base type.
type Base struct {
	ID        string
	Name      string
	Class     string
	Tags      []string
	DropLevel int
}

// Store holds everything loaded from RePoE.
type Store struct {
	Game      string
	Version   string    // PoE2 patch the data was extracted from, when known
	FetchedAt time.Time // when the cached copy was downloaded
	Mods      map[string]*Mod
	ItemMods  []*Mod // domain item, prefix or suffix, not essence-only
	Bases     []*Base
	// EssenceItems are the released essence currency items, sorted by name.
	EssenceItems []*EssenceItem
}

// EssenceItem is an essence currency item as base_items.json describes it.
// Its description tells what it does (magic -> rare, or remove and add on a
// rare); the modifier it adds per item class comes from the essence table.
type EssenceItem struct {
	ID          string
	Name        string
	Description string // markup stripped, e.g. "Upgrades a Magic item to a Rare item, ..."
}

type rawMod struct {
	Domain        string      `json:"domain"`
	GenType       string      `json:"generation_type"`
	Groups        []string    `json:"groups"`
	Type          string      `json:"type"`
	Name          string      `json:"name"`
	Level         int         `json:"required_level"`
	Text          *string     `json:"text"`
	Spawn         []TagWeight `json:"spawn_weights"`
	IsEssenceOnly bool        `json:"is_essence_only"`
}

type rawBase struct {
	Name         string   `json:"name"`
	Class        string   `json:"item_class"`
	Tags         []string `json:"tags"`
	DropLevel    int      `json:"drop_level"`
	Domain       string   `json:"domain"`
	ReleaseState string   `json:"release_state"`
	Properties   struct {
		Description string `json:"description"`
	} `json:"properties"`
}

// markup matches client text markup such as [ItemRarity|Magic].
var markup = regexp.MustCompile(`\[(?:[^|\]]*\|)?([^\]]*)\]`)

// essenceItem returns the essence described by r, or nil when r is not a
// released essence currency item.
func essenceItem(id string, r rawBase) *EssenceItem {
	if r.ReleaseState != "released" || !strings.Contains(r.Class, "Currency") ||
		!strings.HasPrefix(id, "Metadata/Items/Currency/Currency") || !strings.Contains(r.Name, "Essence") {
		return nil
	}
	d := markup.ReplaceAllString(r.Properties.Description, "$1")
	if d == "" {
		return nil
	}
	return &EssenceItem{ID: id, Name: r.Name, Description: d}
}

const dataTTL = 24 * time.Hour

// Load downloads (or reads from cache) mods and base items.
func Load(ctx context.Context) (*Store, error) {
	dir, err := CacheDir()
	if err != nil {
		return nil, err
	}
	get := func(name string) ([]byte, time.Time, error) {
		return FetchCached(ctx, repoeBase+name, filepath.Join(dir, "repoe2_"+name), dataTTL)
	}
	modsRaw, fetched, err := get("mods.min.json")
	if err != nil {
		return nil, fmt.Errorf("loading mods.json: %w", err)
	}
	basesRaw, _, err := get("base_items.min.json")
	if err != nil {
		return nil, fmt.Errorf("loading base_items.json: %w", err)
	}
	s, err := Parse(modsRaw, basesRaw)
	if err != nil {
		return nil, err
	}
	s.FetchedAt = fetched
	if idx, _, err := FetchCached(ctx, repoeBase, filepath.Join(dir, "repoe2_index.html"), dataTTL); err == nil {
		if m := regexp.MustCompile(`PoE2 version ([0-9.]+)`).FindSubmatch(idx); m != nil {
			s.Version = string(m[1])
		}
	}
	return s, nil
}

// Parse builds a Store from raw mods.json and base_items.json bodies.
func Parse(modsJSON, basesJSON []byte) (*Store, error) {
	var rm map[string]rawMod
	if err := json.Unmarshal(modsJSON, &rm); err != nil {
		return nil, fmt.Errorf("parse mods.json: %w", err)
	}
	var rb map[string]rawBase
	if err := json.Unmarshal(basesJSON, &rb); err != nil {
		return nil, fmt.Errorf("parse base_items.json: %w", err)
	}
	s := &Store{Game: Game, Mods: make(map[string]*Mod, len(rm))}
	for id, r := range rm {
		m := &Mod{
			ID: id, Name: r.Name, Domain: r.Domain, GenType: r.GenType, Groups: r.Groups,
			Type: r.Type, Level: r.Level, Spawn: r.Spawn, EssenceOnly: r.IsEssenceOnly,
		}
		if r.Text != nil {
			m.Text = strings.ReplaceAll(*r.Text, "\n", " / ")
		}
		if m.Type == "" && len(m.Groups) > 0 {
			m.Type = m.Groups[0]
		}
		s.Mods[id] = m
		if m.Domain == "item" && (m.GenType == "prefix" || m.GenType == "suffix") && !m.EssenceOnly {
			s.ItemMods = append(s.ItemMods, m)
		}
	}
	sort.Slice(s.ItemMods, func(i, j int) bool { return s.ItemMods[i].ID < s.ItemMods[j].ID })
	for id, r := range rb {
		if e := essenceItem(id, r); e != nil {
			s.EssenceItems = append(s.EssenceItems, e)
			continue
		}
		if r.Domain != "item" || r.ReleaseState != "released" || r.Name == "" {
			continue
		}
		if strings.Contains(r.Class, "Currency") || strings.Contains(r.Class, "Gem") {
			continue
		}
		s.Bases = append(s.Bases, &Base{ID: id, Name: r.Name, Class: r.Class, Tags: r.Tags, DropLevel: r.DropLevel})
	}
	sort.Slice(s.Bases, func(i, j int) bool { return s.Bases[i].ID < s.Bases[j].ID })
	sort.Slice(s.EssenceItems, func(i, j int) bool { return s.EssenceItems[i].Name < s.EssenceItems[j].Name })
	return s, nil
}

// SpawnWeight returns the raw data weight of m on a base with tags: the first
// spawn_weights entry whose tag the base has.
func SpawnWeight(m *Mod, tags []string) int {
	for _, tw := range m.Spawn {
		for _, t := range tags {
			if t == tw.Tag {
				return tw.Weight
			}
		}
	}
	return 0
}

// FindBases returns bases whose name matches q: exact (case-insensitive)
// matches first, otherwise substring matches.
func (s *Store) FindBases(q string) []*Base {
	q = strings.ToLower(strings.TrimSpace(q))
	var exact, sub []*Base
	for _, b := range s.Bases {
		n := strings.ToLower(b.Name)
		switch {
		case n == q:
			exact = append(exact, b)
		case strings.Contains(n, q):
			sub = append(sub, b)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	sort.Slice(sub, func(i, j int) bool { return sub[i].Name < sub[j].Name })
	return sub
}
