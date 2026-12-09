// Package craft computes mod pools and crafting probabilities for PoE2.
package craft

import (
	"fmt"
	"sort"
	"strings"

	"github.com/razor35383/poe2-craft-mcp/internal/data"
)

// PoolMod is a mod that can roll on a given base, with its tier and weight.
type PoolMod struct {
	Mod       *data.Mod
	Prefix    bool
	Weight    float64
	Source    string // override | estimated
	Tier      int    // 1 = best tier of this type on this base
	TierCount int
	Eligible  bool // required level <= item level
	gids      []int
}

// Pool is every affix that can roll on one base at one item level.
type Pool struct {
	Base   *data.Base
	ILvl   int
	All    []*PoolMod            // every tier, any level
	ByID   map[string]*PoolMod   // All by mod id
	ByType map[string][]*PoolMod // tiers per type, best first
	MaxP   int                   // affix limits for rare items
	MaxS   int
	groups map[string]int // group name -> dense index, for fast conflict checks
	// extra holds mods outside the random pool that bound essences add
	// (essence-only mods). They are never candidates of an orb.
	extra map[string]*PoolMod
	// bound marks mods some bound essence adds; they count for targets even
	// above the item level, because the essence ignores it.
	bound map[string]bool
}

// BuildPool computes the pool for base b at ilvl.
func BuildPool(s *data.Store, w *data.Weights, b *data.Base, ilvl int) *Pool {
	p := &Pool{Base: b, ILvl: ilvl, ByID: map[string]*PoolMod{}, ByType: map[string][]*PoolMod{}, MaxP: 3, MaxS: 3, groups: map[string]int{}, extra: map[string]*PoolMod{}}
	if strings.Contains(b.Class, "Jewel") {
		p.MaxP, p.MaxS = 2, 2
	}
	for _, m := range s.ItemMods {
		raw := data.SpawnWeight(m, b.Tags)
		if raw <= 0 {
			continue
		}
		wt, src := w.For(m, raw)
		pm := &PoolMod{Mod: m, Prefix: m.GenType == "prefix", Weight: wt, Source: src, Eligible: m.Level <= ilvl}
		for _, g := range m.Groups {
			id, ok := p.groups[g]
			if !ok {
				id = len(p.groups)
				p.groups[g] = id
			}
			pm.gids = append(pm.gids, id)
		}
		p.All = append(p.All, pm)
		p.ByID[m.ID] = pm
		key := typeKey(pm)
		p.ByType[key] = append(p.ByType[key], pm)
	}
	for _, tiers := range p.ByType {
		sort.Slice(tiers, func(i, j int) bool {
			if tiers[i].Mod.Level != tiers[j].Mod.Level {
				return tiers[i].Mod.Level > tiers[j].Mod.Level
			}
			return tiers[i].Mod.ID < tiers[j].Mod.ID
		})
		for i, t := range tiers {
			t.Tier = i + 1
			t.TierCount = len(tiers)
		}
	}
	sort.Slice(p.All, func(i, j int) bool {
		a, c := p.All[i], p.All[j]
		if a.Prefix != c.Prefix {
			return a.Prefix
		}
		if a.Mod.Type != c.Mod.Type {
			return a.Mod.Type < c.Mod.Type
		}
		return a.Tier < c.Tier
	})
	return p
}

// typeKey keeps prefix and suffix variants of one type apart.
func typeKey(pm *PoolMod) string { return pm.Mod.GenType + ":" + pm.Mod.Type }

// TiersOf returns the tiers of a type (matched by type or group name,
// case-insensitive), best first.
func (p *Pool) TiersOf(name string) []*PoolMod {
	n := strings.ToLower(name)
	var out []*PoolMod
	for _, pm := range p.All {
		if strings.ToLower(pm.Mod.Type) == n {
			out = append(out, pm)
		}
	}
	if len(out) == 0 {
		for _, pm := range p.All {
			for _, g := range pm.Mod.Groups {
				if strings.ToLower(g) == n {
					out = append(out, pm)
					break
				}
			}
		}
	}
	return out
}

// extrasOf returns the essence-only mods of a type (matched like TiersOf).
func (p *Pool) extrasOf(name string) []*PoolMod {
	n := strings.ToLower(name)
	var out []*PoolMod
	for _, pm := range p.extra {
		match := strings.ToLower(pm.Mod.Type) == n
		for _, g := range pm.Mod.Groups {
			match = match || strings.ToLower(g) == n
		}
		if match {
			out = append(out, pm)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mod.ID < out[j].Mod.ID })
	return out
}

// mod returns a pool or essence-only mod by id.
func (p *Pool) mod(id string) *PoolMod {
	if pm, ok := p.ByID[id]; ok {
		return pm
	}
	return p.extra[id]
}

// Types lists the distinct types in the pool (and essence-only mods), for
// error messages.
func (p *Pool) Types() []string {
	seen := map[string]bool{}
	var out []string
	add := func(pm *PoolMod) {
		if !seen[pm.Mod.Type] {
			seen[pm.Mod.Type] = true
			out = append(out, pm.Mod.Type)
		}
	}
	for _, pm := range p.All {
		add(pm)
	}
	for _, pm := range p.extra {
		add(pm)
	}
	sort.Strings(out)
	return out
}

// Target is one wanted affix: a mod type (or group) at a minimum tier.
type Target struct {
	Type    string `json:"type" jsonschema:"mod type or group as mod_pool lists it, e.g. MovementVelocity"`
	MinTier int    `json:"min_tier,omitempty" jsonschema:"worst acceptable tier, 1 = best; 0 or omitted = any tier"`
}

// resolvedTarget is a target turned into the set of mod ids that satisfy it.
type resolvedTarget struct {
	Target
	ids map[string]bool
}

// resolveTargets validates targets against the pool at its item level.
func (p *Pool) resolveTargets(ts []Target) ([]resolvedTarget, error) {
	var out []resolvedTarget
	for _, t := range ts {
		tiers := p.TiersOf(t.Type)
		extras := p.extrasOf(t.Type)
		if len(tiers) == 0 && len(extras) == 0 {
			return nil, fmt.Errorf("mod type %q cannot roll on %s; types that can: %s",
				t.Type, p.Base.Name, strings.Join(p.Types(), ", "))
		}
		rt := resolvedTarget{Target: t, ids: map[string]bool{}}
		for _, pm := range tiers {
			if t.MinTier > 0 && pm.Tier > t.MinTier {
				continue
			}
			// A tier counts when it can roll at this item level or when a
			// bound essence adds it (essences ignore the item level).
			if (!pm.Eligible || pm.Weight <= 0) && !p.bound[pm.Mod.ID] {
				continue
			}
			rt.ids[pm.Mod.ID] = true
		}
		for _, pm := range extras {
			if extraMeetsTier(pm, tiers, t.MinTier) {
				rt.ids[pm.Mod.ID] = true
			}
		}
		if len(rt.ids) == 0 {
			need := 0
			for _, pm := range tiers {
				if t.MinTier == 0 || pm.Tier <= t.MinTier {
					if need == 0 || pm.Mod.Level < need {
						need = pm.Mod.Level
					}
				}
			}
			return nil, fmt.Errorf("%s tier %d or better needs item level %d, item level is %d",
				t.Type, t.MinTier, need, p.ILvl)
		}
		out = append(out, rt)
	}
	return out, nil
}

// extraMeetsTier reports whether an essence-only mod is as good as tier
// minTier of its type: its level is at least that tier's level. Tiers of the
// other affix kind are ignored; with no such tier any level counts.
func extraMeetsTier(pm *PoolMod, tiers []*PoolMod, minTier int) bool {
	if minTier <= 0 {
		return true
	}
	var same []*PoolMod
	for _, t := range tiers {
		if t.Prefix == pm.Prefix {
			same = append(same, t)
		}
	}
	if len(same) == 0 || minTier > len(same) {
		return true
	}
	return pm.Mod.Level >= same[minTier-1].Mod.Level
}
