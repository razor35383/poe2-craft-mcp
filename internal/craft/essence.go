package craft

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"

	"github.com/razor35383/poe2-craft-mcp/internal/data"
)

// ErrNoEssenceMod means the essence table gives no modifier for an essence on
// the item class of the base.
var ErrNoEssenceMod = errors.New("the essence table has no modifier for this essence and item class")

// ErrEssenceGroupInPool means the essence table gives, for an item class,
// only mods outside the pool of the base while the pool has a mod of the
// same group: the entry is probably wrong for this base.
var ErrEssenceGroupInPool = errors.New("the essence table entry is probably wrong for this base")

// SourceEssence is the PoolMod.Source of essence-only mods outside the pool.
const SourceEssence = "essence"

// Essence descriptions in base_items.json; they decide what an essence does.
const (
	descEssence        = "Upgrades a Magic item to a Rare item"
	descPerfectEssence = "Removes a random modifier and augments a Rare item"
)

// EssenceCatalog is the set of essences known from the game data.
type EssenceCatalog struct {
	list    []*Currency
	byShort map[string]*Currency
}

// NewEssenceCatalog builds the catalog from the released essence items of s.
// The kind of each essence comes from its in-game description.
func NewEssenceCatalog(s *data.Store) *EssenceCatalog {
	cat := &EssenceCatalog{byShort: map[string]*Currency{}}
	for _, it := range s.EssenceItems {
		var k kind
		switch {
		case strings.Contains(it.Description, descPerfectEssence):
			k = kPerfectEssence
		case strings.Contains(it.Description, descEssence):
			k = kEssence
		default:
			continue
		}
		c := &Currency{Key: snake(it.Name), Name: it.Name, kind: k}
		short := shortEssence(c.Key)
		if _, dup := cat.byShort[short]; dup {
			continue
		}
		cat.byShort[short] = c
		cat.list = append(cat.list, c)
	}
	sort.Slice(cat.list, func(i, j int) bool { return cat.list[i].Key < cat.list[j].Key })
	return cat
}

// snake turns a name into a lower-case key with underscores.
func snake(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("'", "", "-", " ", "_", " ").Replace(s)
	return strings.Join(strings.Fields(s), "_")
}

// shortEssence drops the words essence, of and the from a snake key:
// greater_essence_of_the_body -> greater_body.
func shortEssence(key string) string {
	var out []string
	for _, w := range strings.Split(key, "_") {
		switch w {
		case "essence", "of", "the":
			continue
		}
		out = append(out, w)
	}
	return strings.Join(out, "_")
}

// Lookup finds an essence by in-game name (any case), snake key
// (greater_essence_of_the_body) or short form (greater body, hysteria).
func (cat *EssenceCatalog) Lookup(s string) (*Currency, bool) {
	if cat == nil {
		return nil, false
	}
	c, ok := cat.byShort[shortEssence(snake(s))]
	return c, ok
}

// All returns the essences, sorted by key.
func (cat *EssenceCatalog) All() []*Currency {
	if cat == nil {
		return nil
	}
	return cat.list
}

// EssenceKeys lists the essence keys, sorted.
func (cat *EssenceCatalog) EssenceKeys() []string {
	out := make([]string, 0, len(cat.All()))
	for _, c := range cat.All() {
		out = append(out, c.Key)
	}
	return out
}

// Resolve finds an essence of cat (checked first) or an orb.
func Resolve(cat *EssenceCatalog, s string) (*Currency, error) {
	if c, ok := cat.Lookup(s); ok {
		return c, nil
	}
	c, err := LookupCurrency(s)
	if err == nil {
		return c, nil
	}
	if cat != nil && strings.Contains(strings.ToLower(s), "essence") {
		return nil, fmt.Errorf("unknown essence %q; use the in-game name, e.g. Greater Essence of the Body, or a key from data_info", s)
	}
	return nil, err
}

// essencePath is where an override for the essence table goes.
func essencePath(e *data.Essences) string {
	if e.Path != "" {
		return e.Path
	}
	return data.EssencesPath()
}

// EssenceMod returns the mod essence c adds on the pool's base and a note on
// how it was chosen. The first candidate that can roll on the base is used;
// when none can, the first candidate known to the game data is used as a mod
// outside the pool (Perfect essences add such essence-only mods).
func (p *Pool) EssenceMod(s *data.Store, e *data.Essences, c *Currency) (*PoolMod, string, error) {
	class := p.Base.Class
	if !e.Has(c.Name) {
		return nil, "", fmt.Errorf("%s is not supported yet: %w; add it to %s as {\"essences\":{\"%s\":{\"mods\":{\"%s\":[\"<mod id>\"]}}}}",
			c.Name, ErrNoEssenceMod, essencePath(e), c.Name, class)
	}
	ids, ok := e.ModsFor(c.Name, class)
	if !ok {
		return nil, "", fmt.Errorf("%s on %s: %w; add it to %s as {\"essences\":{\"%s\":{\"mods\":{\"%s\":[\"<mod id>\"]}}}}",
			c.Name, class, ErrNoEssenceMod, essencePath(e), c.Name, class)
	}
	if len(ids) == 0 {
		return nil, "", fmt.Errorf("%s cannot be used on %s: %w (the list for this class is empty in %s)",
			c.Name, class, ErrNoEssenceMod, essencePath(e))
	}
	var inPool []*PoolMod
	for _, id := range ids {
		if pm, ok := p.ByID[id]; ok {
			inPool = append(inPool, pm)
		}
	}
	if len(inPool) > 0 {
		note := ""
		if len(inPool) > 1 {
			var names []string
			for _, pm := range inPool {
				names = append(names, pm.Mod.ID)
			}
			note = fmt.Sprintf("several candidate mods can roll on %s (%s); using %s", class, strings.Join(names, ", "), inPool[0].Mod.ID)
		}
		return inPool[0], note, nil
	}
	if err := p.groupInPool(s, e, c, ids); err != nil {
		return nil, "", err
	}
	for _, id := range ids {
		if m, ok := s.Mods[id]; ok {
			return p.extraMod(m), fmt.Sprintf("%s is not in the random pool of %s; added by the essence only", m.ID, class), nil
		}
	}
	return nil, "", fmt.Errorf("essence table (version %s) lists %s for %s on %s, but game data %s has none of them; fix the entry in %s",
		e.Version, strings.Join(ids, ", "), c.Name, class, s.Version, essencePath(e))
}

// groupInPool returns ErrEssenceGroupInPool when one of the candidate ids
// (none of them in the pool of this base) is a random mod of other bases: an
// essence gives a mod the base can roll, so the table then most likely lacks
// the variant for this base (e.g. Enhancement on a base without a defence
// type). When the candidate shares a group with a pool mod, the error names it.
// Mods that never roll on any base (e.g. EssenceIncreasedLifePercent1,
// EssenceAttackSkillLevel1H1 of Perfect essences) are true essence mods and pass.
func (p *Pool) groupInPool(s *data.Store, e *data.Essences, c *Currency, ids []string) error {
	for _, id := range ids {
		m, ok := s.Mods[id]
		if !ok || !rollsSomewhere(m) {
			continue
		}
		for _, pm := range p.All {
			for _, g := range m.Groups {
				if slices.Contains(pm.Mod.Groups, g) {
					return fmt.Errorf("%w: %s on %s (%s) lists %s, none of them in the random pool, but %s of the same group %s is; fix the entry in %s",
						ErrEssenceGroupInPool, c.Name, p.Base.Class, p.Base.Name, strings.Join(ids, ", "), pm.Mod.ID, g, essencePath(e))
				}
			}
		}
		return fmt.Errorf("%w: %s on %s (%s) lists %s, none of them in the random pool of this base, though %s rolls on other bases; fix the entry in %s",
			ErrEssenceGroupInPool, c.Name, p.Base.Class, p.Base.Name, strings.Join(ids, ", "), m.ID, essencePath(e))
	}
	return nil
}

// rollsSomewhere reports whether m has a positive spawn weight on some tag,
// i.e. it is a random mod of at least one kind of base.
func rollsSomewhere(m *data.Mod) bool {
	for _, tw := range m.Spawn {
		if tw.Weight > 0 {
			return true
		}
	}
	return false
}

// extraMod registers m as a mod outside the random pool: it never rolls, but
// an essence can add it. Its groups get indices so conflict checks see it.
func (p *Pool) extraMod(m *data.Mod) *PoolMod {
	if pm, ok := p.extra[m.ID]; ok {
		return pm
	}
	pm := &PoolMod{Mod: m, Prefix: m.GenType == "prefix", Source: SourceEssence, Eligible: true}
	for _, g := range m.Groups {
		id, ok := p.groups[g]
		if !ok {
			id = len(p.groups)
			p.groups[g] = id
		}
		pm.gids = append(pm.gids, id)
	}
	if p.extra == nil {
		p.extra = map[string]*PoolMod{}
	}
	p.extra[m.ID] = pm
	return pm
}

// BindEssences returns steps with every essence replaced by a copy bound to
// the mod it adds on this base. Orbs are returned as they are. Call it before
// Chance or Simulate.
func (p *Pool) BindEssences(s *data.Store, e *data.Essences, steps []*Currency) ([]*Currency, error) {
	out := make([]*Currency, len(steps))
	for i, c := range steps {
		if !c.IsEssence() {
			out[i] = c
			continue
		}
		pm, note, err := p.EssenceMod(s, e, c)
		if err != nil {
			return nil, err
		}
		b := *c
		b.guaranteed, b.Note = pm, note
		if p.bound == nil {
			p.bound = map[string]bool{}
		}
		p.bound[pm.Mod.ID] = true
		out[i] = &b
	}
	return out, nil
}

// guaranteedOf returns the mod a bound essence adds.
func guaranteedOf(c *Currency) (*PoolMod, error) {
	if c.guaranteed == nil {
		return nil, fmt.Errorf("%s is not bound to a mod of this base (internal error: BindEssences was not called)", c.Name)
	}
	return c.guaranteed, nil
}

// conflict returns the index into g.Mod.Groups of a group of g that is
// already on it, or -1. It compares the dense group indices (gids), not the
// group names, because it runs once per essence in the Monte Carlo loop.
func (p *Pool) conflict(it Item, g *PoolMod) int {
	used := make([]bool, len(p.groups))
	for _, m := range it.Mods {
		for _, id := range m.gids {
			used[id] = true
		}
	}
	for k, id := range g.gids {
		if used[id] {
			return k
		}
	}
	return -1
}

// blockingGroup names the group that stopped essence c on the stuck item it.
func (p *Pool) blockingGroup(it Item, c *Currency) string {
	if c.guaranteed == nil {
		return "?"
	}
	if k := p.conflict(it, c.guaranteed); k >= 0 {
		return c.guaranteed.Mod.Groups[k]
	}
	return ""
}

// removable lists the indices of mods a Perfect essence may remove so that
// its mod g fits: any mod when g's affix kind has room, otherwise only mods
// of g's kind.
func (p *Pool) removable(it Item, g *PoolMod) []int {
	np, ns := it.counts()
	mp, ms := p.limits(Rare)
	full := g.Prefix && np >= mp || !g.Prefix && ns >= ms
	var out []int
	for i, m := range it.Mods {
		if !full || m.Prefix == g.Prefix {
			out = append(out, i)
		}
	}
	return out
}

// essenceStart checks the item and returns the mod c adds, or a stuck copy of
// the item when that mod's group is already on it (blocked is then true).
func (p *Pool) essenceStart(c *Currency, it Item) (g *PoolMod, stuck Item, blocked bool, err error) {
	if _, _, err := precheck(c, p, it); err != nil {
		return nil, it, false, err
	}
	if g, err = guaranteedOf(c); err != nil {
		return nil, it, false, err
	}
	if p.conflict(it, g) >= 0 {
		n := it.clone()
		n.stuck = true
		return g, n, true, nil
	}
	return g, it, false, nil
}

// withEssence returns it as a rare without mod drop (-1 = none) plus g.
func withEssence(it Item, drop int, g *PoolMod) Item {
	n := it.clone()
	if drop >= 0 {
		n.Mods = append(n.Mods[:drop], n.Mods[drop+1:]...)
	}
	n.Rarity = Rare
	n.Mods = append(n.Mods, g)
	return n
}

// essenceExact returns every outcome of essence c on it. A normal essence
// has one outcome; a Perfect one removes each removable mod with equal
// chance. Neither draws a random mod from the pool.
func (p *Pool) essenceExact(c *Currency, it Item) ([]outcome, error) {
	g, stuck, blocked, err := p.essenceStart(c, it)
	if err != nil {
		return nil, err
	}
	if blocked {
		return []outcome{{1, stuck}}, nil
	}
	if c.kind != kPerfectEssence {
		return []outcome{{1, withEssence(it, -1, g)}}, nil
	}
	rem := p.removable(it, g)
	if len(rem) == 0 {
		return []outcome{{1, withEssence(it, -1, g)}}, nil
	}
	out := make([]outcome, 0, len(rem))
	for _, i := range rem {
		out = append(out, outcome{1 / float64(len(rem)), withEssence(it, i, g)})
	}
	return out, nil
}

// essenceSample uses essence c on it once. A normal essence draws nothing
// from rng; a Perfect one draws exactly one index when it removes a mod.
func (p *Pool) essenceSample(c *Currency, it Item, rng *rand.Rand) (Item, error) {
	g, stuck, blocked, err := p.essenceStart(c, it)
	if err != nil {
		return it, err
	}
	if blocked {
		return stuck, nil
	}
	if c.kind != kPerfectEssence {
		return withEssence(it, -1, g), nil
	}
	rem := p.removable(it, g)
	if len(rem) == 0 {
		return withEssence(it, -1, g), nil
	}
	return withEssence(it, rem[rng.IntN(len(rem))], g), nil
}
