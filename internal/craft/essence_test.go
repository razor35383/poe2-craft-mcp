package craft

import (
	"context"
	"errors"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/razor35383/poe2-craft-mcp/internal/data"
)

// essTable builds an essence table: essence name -> item class -> mod ids.
func essTable(m map[string]map[string][]string) *data.Essences {
	e := &data.Essences{Version: "test", ByName: map[string]data.EssenceMods{}}
	for name, mods := range m {
		e.ByName[name] = data.EssenceMods{Mods: mods}
	}
	return e
}

// fixtureEssences maps the fixture essences to fixture mods on Boots.
func fixtureEssences() *data.Essences {
	return essTable(map[string]map[string][]string{
		"Essence of the Fen":       {"Boots": {"EF1"}},
		"Essence of Cold":          {"Boots": {"C1"}},
		"Lesser Essence of Glory":  {"Boots": {"EG1"}},
		"Perfect Essence of Glory": {"Boots": {"EG1"}},
		"Perfect Essence of Ash":   {"Boots": {"A2"}},
	})
}

// bind expands steps (orbs and essences) and binds the essences on p.
func bind(t *testing.T, p *Pool, s *data.Store, e *data.Essences, ss ...string) []*Currency {
	t.Helper()
	cs, err := ExpandStepsWith(NewEssenceCatalog(s), "", ss)
	if err != nil {
		t.Fatal(err)
	}
	cs, err = p.BindEssences(s, e, cs)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func chanceOf(t *testing.T, p *Pool, start Item, cs []*Currency, ts ...Target) *ChanceResult {
	t.Helper()
	r, err := p.Chance(start, cs, ts, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Method != "exact" {
		t.Fatalf("method %s, want exact", r.Method)
	}
	return r
}

func TestEssencePoolUnchanged(t *testing.T) {
	p, s := testPoolStore(t, 86)
	bind(t, p, s, fixtureEssences(), "transmute", "Essence of the Fen", "Perfect Essence of Glory")
	if len(p.All) != 4 {
		t.Errorf("binding essences changed the pool: %d mods", len(p.All))
	}
	if len(p.extra) != 2 || p.extra["EF1"] == nil || p.extra["EG1"] == nil {
		t.Errorf("extra mods %v, want EF1 and EG1", p.extra)
	}
	if pm := p.extra["EF1"]; pm.Weight != 0 || pm.Source != "essence" || !pm.Eligible || pm.Prefix {
		t.Errorf("EF1 extra mod %+v", pm)
	}
}

func TestEssenceAddsOutOfPoolMod(t *testing.T) {
	p, s := testPoolStore(t, 86)
	cs := bind(t, p, s, fixtureEssences(), "transmute", "Essence of the Fen")
	near(t, "P(F)", chanceOf(t, p, Item{}, cs, Target{Type: "F"}).Probability, 1, 1e-12)
	near(t, "P(A&F)", chanceOf(t, p, Item{}, cs, Target{Type: "A"}, Target{Type: "F"}).Probability, 0.4, 1e-12)
}

func TestEssenceBlockedByPoolMod(t *testing.T) {
	p, s := testPoolStore(t, 86)
	cs := bind(t, p, s, fixtureEssences(), "transmute", "Essence of Cold")
	r := chanceOf(t, p, Item{}, cs, Target{Type: "A"}, Target{Type: "C"})
	near(t, "blocked", r.EssenceBlocked, 0.2, 1e-12)
	near(t, "P(A&C)", r.Probability, 0.4, 1e-12)
}

func TestEssenceThenExalt(t *testing.T) {
	p, s := testPoolStore(t, 86)
	cs := bind(t, p, s, fixtureEssences(), "transmute", "Essence of the Fen", "exalt")
	ts := []Target{{Type: "B"}, {Type: "F"}}
	// A (0.4): exalt adds B with 200/300; B (0.4): done; C (0.2): B with 200/400.
	near(t, "P(B&F)", chanceOf(t, p, Item{}, cs, ts...).Probability, 23.0/30, 1e-12)
	sim, err := p.Simulate(Item{}, cs, nil, 0, ts, 200_000, 42)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "sim P(B&F)", sim.SuccessRate, 23.0/30, 0.005)
}

func TestPerfectEssenceRemovesAny(t *testing.T) {
	p, s := testPoolStore(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	cs := bind(t, p, s, fixtureEssences(), "Perfect Essence of Glory")
	r := chanceOf(t, p, start, cs, Target{Type: "A"}, Target{Type: "G"}, Target{Type: "C"})
	near(t, "P(A)", r.PerTarget[0].Probability, 0.5, 1e-12)
	near(t, "P(G)", r.PerTarget[1].Probability, 1, 1e-12)
	near(t, "P(C)", r.PerTarget[2].Probability, 0.5, 1e-12)
}

func TestPerfectEssenceFullSlot(t *testing.T) {
	p, s := testPoolStore(t, 86)
	p.MaxP = 2
	start, err := p.NewItem(Rare, []string{"A1", "B1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	cs := bind(t, p, s, fixtureEssences(), "Perfect Essence of Glory")
	r := chanceOf(t, p, start, cs, Target{Type: "C"}, Target{Type: "A"})
	near(t, "P(C)", r.PerTarget[0].Probability, 1, 1e-12)
	near(t, "P(A)", r.PerTarget[1].Probability, 0.5, 1e-12)
}

// TestPerfectEssenceFullSlotSampled checks the sampling path of the full-slot
// case. C1 is first on the item, so the removable prefixes A1 and B1 sit at
// indices 1 and 2: removing index i of the removable list instead of the
// item index it holds would drop C half of the time.
func TestPerfectEssenceFullSlotSampled(t *testing.T) {
	p, s := testPoolStore(t, 86)
	p.MaxP = 2
	start, err := p.NewItem(Rare, []string{"C1", "A1", "B1"})
	if err != nil {
		t.Fatal(err)
	}
	cs := bind(t, p, s, fixtureEssences(), "Perfect Essence of Glory")
	ts := []Target{{Type: "C"}, {Type: "A"}}
	exact := chanceOf(t, p, start, cs, ts...)
	near(t, "exact P(C)", exact.PerTarget[0].Probability, 1, 1e-12)
	near(t, "exact P(A)", exact.PerTarget[1].Probability, 0.5, 1e-12)

	rts, err := p.resolveTargets(ts)
	if err != nil {
		t.Fatal(err)
	}
	mc, err := p.monteCarloChance(start, cs, rts, 100_000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if mc.PerTarget[0].Probability != 1 {
		t.Errorf("monte carlo P(C) = %v, want exactly 1 (C is never removable)", mc.PerTarget[0].Probability)
	}
	near(t, "monte carlo P(A)", mc.PerTarget[1].Probability, 0.5, 0.01)

	sim, err := p.Simulate(start, cs, nil, 0, []Target{{Type: "C"}, {Type: "G"}}, 50_000, 9)
	if err != nil {
		t.Fatal(err)
	}
	if sim.SuccessRate != 1 {
		t.Errorf("simulate P(C&G) = %v, want exactly 1", sim.SuccessRate)
	}
}

// TestEssenceCostSkipsBlocked: transmute gives C1 with chance 0.2 and then
// Essence of Cold (C1) is blocked, so the essence is used in 0.8 of the
// attempts. Then Perfect Essence of Ash (A2) is blocked by A1/A2 (0.4).
func TestEssenceCostSkipsBlocked(t *testing.T) {
	p, s := testPoolStore(t, 86)
	cs := bind(t, p, s, fixtureEssences(), "transmute", "Essence of Cold")
	ts := []Target{{Type: "A"}, {Type: "C"}}
	r := chanceOf(t, p, Item{}, cs, ts...)
	near(t, "attempts", r.ExpectedAttempts, 2.5, 1e-12)
	near(t, "used transmute", r.StepUsed[0], 1, 0)
	near(t, "used essence", r.StepUsed[1], 0.8, 1e-12)
	per := r.PerSuccess(cs)
	near(t, "transmutes per success", per["transmute"], 2.5, 1e-12)
	near(t, "essences per success", per["essence_of_cold"], 2.0, 1e-12)

	cs = bind(t, p, s, fixtureEssences(), "transmute", "Essence of Cold", "Perfect Essence of Ash")
	r = chanceOf(t, p, Item{}, cs, Target{Type: "A"})
	// A: A1/A2 (0.4) block Ash but have A; B1 (0.4) gets A2; C1 (0.2) is stuck.
	near(t, "P(A)", r.Probability, 0.8, 1e-12)
	per = r.PerSuccess(cs)
	near(t, "transmutes", per["transmute"], 1.25, 1e-12)
	near(t, "cold", per["essence_of_cold"], 1.25*0.8, 1e-12)
	near(t, "ash", per["perfect_essence_of_ash"], 1.25*0.4, 1e-12)

	rts, err := p.resolveTargets([]Target{{Type: "A"}})
	if err != nil {
		t.Fatal(err)
	}
	mc, err := p.monteCarloChance(Item{}, cs, rts, 200_000, 11)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "mc used transmute", mc.StepUsed[0], 1, 0)
	near(t, "mc used cold", mc.StepUsed[1], 0.8, 0.005)
	near(t, "mc used ash", mc.StepUsed[2], 0.4, 0.005)
}

func TestPerfectEssenceEmptyRare(t *testing.T) {
	p, s := testPoolStore(t, 86)
	cs := bind(t, p, s, fixtureEssences(), "Perfect Essence of Glory")
	near(t, "P(G)", chanceOf(t, p, Item{Rarity: Rare}, cs, Target{Type: "G"}).Probability, 1, 1e-12)
}

func TestPerfectEssenceConflict(t *testing.T) {
	p, s := testPoolStore(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	cs := bind(t, p, s, fixtureEssences(), "Perfect Essence of Ash", "exalt")
	r := chanceOf(t, p, start, cs, Target{Type: "B"})
	near(t, "blocked", r.EssenceBlocked, 1, 1e-12)
	near(t, "P(B)", r.Probability, 0, 1e-12)
	sim, err := p.Simulate(start, cs, nil, 0, []Target{{Type: "B"}}, 1000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if sim.Failures["essence blocked: A already on item"] != 1000 || sim.AvgUsed["perfect_essence_of_ash"] != 0 || sim.AvgUsed["exalt"] != 0 {
		t.Errorf("blocked simulate: failures %v, used %v", sim.Failures, sim.AvgUsed)
	}
}

func TestEssenceErrors(t *testing.T) {
	p, s := testPoolStore(t, 86)
	e := fixtureEssences()
	cs := bind(t, p, s, e, "Essence of the Fen")
	if _, err := p.Chance(Item{}, cs, []Target{{Type: "F"}}, 0, 1); err == nil || !strings.Contains(err.Error(), "add a transmute step first") {
		t.Errorf("essence on normal: %v", err)
	}
	rare, _ := p.NewItem(Rare, []string{"C1"})
	cs = bind(t, p, s, e, "Lesser Essence of Glory")
	if _, err := p.Chance(rare, cs, []Target{{Type: "G"}}, 0, 1); err == nil || !strings.Contains(err.Error(), "needs a magic item") {
		t.Errorf("lesser essence on rare: %v", err)
	}

	cat := NewEssenceCatalog(s)
	bindErr := func(e *data.Essences, name string) error {
		c, ok := cat.Lookup(name)
		if !ok {
			t.Fatalf("%s not in catalog", name)
		}
		_, err := p.BindEssences(s, e, []*Currency{c})
		return err
	}
	noClass := essTable(map[string]map[string][]string{"Essence of the Fen": {"Gloves": {"EF1"}}})
	err := bindErr(noClass, "Essence of the Fen")
	if !errors.Is(err, ErrNoEssenceMod) || !strings.Contains(err.Error(), "essences.json") || !strings.Contains(err.Error(), `"Boots"`) {
		t.Errorf("no class entry: %v", err)
	}
	empty := essTable(map[string]map[string][]string{"Essence of the Fen": {"Boots": {}}})
	if err := bindErr(empty, "Essence of the Fen"); !errors.Is(err, ErrNoEssenceMod) || !strings.Contains(err.Error(), "cannot be used on Boots") {
		t.Errorf("empty list: %v", err)
	}
	unknown := essTable(map[string]map[string][]string{"Essence of the Fen": {"Boots": {"NoSuchMod"}}})
	if err := bindErr(unknown, "Essence of the Fen"); err == nil || !strings.Contains(err.Error(), "NoSuchMod") || !strings.Contains(err.Error(), "version test") {
		t.Errorf("unknown mod id: %v", err)
	}
	// AG1 is a random mod of gloves; group A is in the boots pool, so the
	// table entry is wrong for boots and must not become an out-of-pool mod.
	wrong := essTable(map[string]map[string][]string{"Essence of the Fen": {"Boots": {"AG1"}}})
	if err := bindErr(wrong, "Essence of the Fen"); !errors.Is(err, ErrEssenceGroupInPool) ||
		!strings.Contains(err.Error(), "AG1") || !strings.Contains(err.Error(), "A2 of the same group A") || !strings.Contains(err.Error(), "Boots") {
		t.Errorf("candidate of a pool group: %v", err)
	}
	if err := bindErr(e, "Greater Essence of the Infinite"); !errors.Is(err, ErrNoEssenceMod) || !strings.Contains(err.Error(), "not supported yet") {
		t.Errorf("unsupported essence: %v", err)
	}
}

func TestEssenceCandidates(t *testing.T) {
	p, s := testPoolStore(t, 86)
	e := essTable(map[string]map[string][]string{
		"Essence of the Fen": {"Boots": {"EF1", "C1", "B1"}},
		"Essence of Cold":    {"Boots": {"NoSuchMod", "EF1"}},
	})
	cs := bind(t, p, s, e, "transmute", "Essence of the Fen", "Essence of Cold")
	if g := cs[1].Guaranteed(); g.Mod.ID != "C1" || !strings.Contains(cs[1].Note, "C1, B1") {
		t.Errorf("first in-pool candidate: %s, note %q", g.Mod.ID, cs[1].Note)
	}
	if g := cs[2].Guaranteed(); g.Mod.ID != "EF1" || g.Weight != 0 {
		t.Errorf("first known out-of-pool candidate: %+v", g)
	}
}

func TestEssenceOnlyTargets(t *testing.T) {
	p, s := testPoolStore(t, 86)
	e := essTable(map[string]map[string][]string{"Essence of Cold": {"Boots": {"EB1"}}})
	if _, err := p.Chance(Item{}, steps(t, "transmute"), []Target{{Type: "G"}}, 0, 1); err == nil {
		t.Error("type G must be unknown before an essence adds it")
	}
	cs := bind(t, p, s, e, "transmute", "Essence of Cold")
	// B1 (0.4) blocks the essence but is tier 1 B itself; otherwise EB1
	// (level 60 >= level of B tier 1) is added.
	r := chanceOf(t, p, Item{}, cs, Target{Type: "B", MinTier: 1})
	near(t, "P(B T1)", r.Probability, 1, 1e-12)
	near(t, "blocked", r.EssenceBlocked, 0.4, 1e-12)

	low := &PoolMod{Mod: &data.Mod{ID: "X", Type: "A", Level: 10}, Prefix: true}
	if extraMeetsTier(low, p.TiersOf("A"), 1) {
		t.Error("level 10 mod must not count as A tier 1 (level 50)")
	}
	if !extraMeetsTier(low, p.TiersOf("A"), 2) {
		t.Error("level 10 mod counts as A tier 2 (level 1)")
	}
}

func TestEssenceIgnoresItemLevel(t *testing.T) {
	p, s := testPoolStore(t, 40)
	e := essTable(map[string]map[string][]string{"Perfect Essence of Ash": {"Boots": {"A2"}}})
	start, _ := p.NewItem(Rare, []string{"C1"})
	cs := bind(t, p, s, e, "Perfect Essence of Ash")
	// A2 needs level 50; the essence adds it at item level 40 anyway.
	r := chanceOf(t, p, start, cs, Target{Type: "A", MinTier: 1})
	near(t, "P(A T1)", r.Probability, 1, 1e-12)
}

func TestLookupEssence(t *testing.T) {
	_, s := testPoolStore(t, 86)
	cat := NewEssenceCatalog(s)
	for in, want := range map[string]string{
		"Essence of the Fen": "essence_of_the_fen", "essence_of_the_fen": "essence_of_the_fen", "fen": "essence_of_the_fen",
		"PERFECT ESSENCE OF GLORY": "perfect_essence_of_glory", "perfect glory": "perfect_essence_of_glory",
		"perfect_essence_of_glory": "perfect_essence_of_glory", "lesser glory": "lesser_essence_of_glory",
		"hysteria": "essence_of_hysteria", "Essence of Hysteria": "essence_of_hysteria",
		"aug": "augment", "Greater Exalted Orb": "greater_exalt", "perfect chaos": "perfect_chaos",
	} {
		c, err := Resolve(cat, in)
		if err != nil || c.Key != want {
			t.Errorf("Resolve(%q) = %v, %v; want %s", in, c, err, want)
		}
	}
	for in, want := range map[string]string{"fen": "essence", "perfect glory": "perfect_essence", "hysteria": "perfect_essence", "chaos": "orb"} {
		if c, _ := Resolve(cat, in); c.Kind() != want {
			t.Errorf("kind of %q = %s, want %s", in, c.Kind(), want)
		}
	}
	if _, err := Resolve(cat, "Essence of Nothing"); err == nil || !strings.Contains(err.Error(), "unknown essence") {
		t.Errorf("unknown essence: %v", err)
	}
	if _, err := Resolve(nil, "fen"); err == nil {
		t.Error("without a catalog essences are unknown")
	}
	if keys := cat.EssenceKeys(); len(keys) != 7 || keys[0] != "essence_of_cold" {
		t.Errorf("essence keys %v", keys)
	}
}

// defenceTags are the base tags of the defence types of armour bases.
var defenceTags = []string{"str_armour", "dex_armour", "int_armour", "str_dex_armour", "str_int_armour", "dex_int_armour", "str_dex_int_armour"}

// realTestBases returns, per item class, the first released base plus, for
// armour classes, the first base of each defence type.
func realTestBases(s *data.Store) map[string][]*data.Base {
	out := map[string][]*data.Base{}
	seen := map[*data.Base]bool{}
	add := func(b *data.Base) {
		if !seen[b] {
			seen[b] = true
			out[b.Class] = append(out[b.Class], b)
		}
	}
	for _, b := range s.Bases {
		if len(out[b.Class]) == 0 {
			add(b)
		}
	}
	firstOf := map[string]bool{}
	for _, b := range s.Bases {
		for _, tag := range defenceTags {
			k := b.Class + "|" + tag
			if slices.Contains(b.Tags, tag) && !firstOf[k] {
				firstOf[k] = true
				add(b)
			}
		}
	}
	return out
}

// hasDefenceTag reports whether b has a defence type tag (str_armour, ...).
func hasDefenceTag(b *data.Base) bool {
	for _, tag := range defenceTags {
		if slices.Contains(b.Tags, tag) {
			return true
		}
	}
	return false
}

// TestRealEssences binds every entry of the embedded essence table on the
// first base of its item class and, for armour, on a base of each defence
// type, using the cached RePoE data, when POE2_CRAFT_LIVE=1. A binding must
// not fall back to an out-of-pool mod that rolls randomly on other bases
// (ErrEssenceGroupInPool). The only accepted exception is a base without any
// defence type tag (e.g. Golden Plate): the table has no variant for it.
func TestRealEssences(t *testing.T) {
	if os.Getenv("POE2_CRAFT_LIVE") == "" {
		t.Skip("set POE2_CRAFT_LIVE=1 to test against real data")
	}
	s, err := data.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := data.LoadWeights("does-not-exist.json")
	e, err := data.EmbeddedEssences()
	if err != nil {
		t.Fatal(err)
	}
	cat := NewEssenceCatalog(s)
	if len(cat.All()) != len(s.EssenceItems) {
		t.Errorf("catalog has %d essences, data %d (short-name clash?)", len(cat.All()), len(s.EssenceItems))
	}
	bases := realTestBases(s)
	names := make([]string, 0, len(e.ByName))
	for name := range e.ByName {
		names = append(names, name)
	}
	sort.Strings(names)
	inPool, extra := 0, 0
	extraIDs := map[string]bool{}
	for _, name := range names {
		c, ok := cat.Lookup(name)
		if !ok {
			t.Errorf("%s not in the catalog", name)
			continue
		}
		classes := make([]string, 0, len(e.ByName[name].Mods))
		for class := range e.ByName[name].Mods {
			classes = append(classes, class)
		}
		sort.Strings(classes)
		for _, class := range classes {
			if len(bases[class]) == 0 {
				t.Errorf("%s: no base of class %q", name, class)
				continue
			}
			for _, b := range bases[class] {
				p := BuildPool(s, w, b, 82)
				cs, err := p.BindEssences(s, e, []*Currency{c})
				switch {
				case errors.Is(err, ErrEssenceGroupInPool) && !hasDefenceTag(b):
					t.Logf("accepted (base without defence type): %v", err)
					continue
				case err != nil:
					t.Errorf("%s on %s (%s): %v", name, class, b.Name, err)
					continue
				}
				if g := cs[0].Guaranteed(); g.Source == SourceEssence {
					extra++
					extraIDs[g.Mod.ID] = true
					if rollsSomewhere(g.Mod) {
						t.Errorf("out of pool but a random mod elsewhere: %s on %s %v -> %s", name, b.Name, b.Tags, g.Mod.ID)
					}
				} else {
					inPool++
				}
			}
		}
	}
	ids := make([]string, 0, len(extraIDs))
	for id := range extraIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	t.Logf("data %s: %d bindings in pool, %d out of pool (%d distinct mods: %s)", s.Version, inPool, extra, len(ids), strings.Join(ids, ", "))

	bs := s.FindBases("Rough Greaves")
	p := BuildPool(s, w, bs[0], 82)
	enh, ok := cat.Lookup("Essence of Enhancement")
	if !ok {
		t.Fatal("Essence of Enhancement not in the catalog")
	}
	bound, err := p.BindEssences(s, e, []*Currency{enh})
	if err != nil {
		t.Fatal(err)
	}
	if g := bound[0].Guaranteed(); g.Mod.ID != "LocalIncreasedPhysicalDamageReductionRatingPercent4" || g.Source == SourceEssence {
		t.Errorf("Essence of Enhancement on Rough Greaves: %s (source %s), want in-pool LocalIncreasedPhysicalDamageReductionRatingPercent4", g.Mod.ID, g.Source)
	}
	cs, err := ExpandStepsWith(cat, "", []string{"transmute", "greater body", "exalt"})
	if err != nil {
		t.Fatal(err)
	}
	if cs, err = p.BindEssences(s, e, cs); err != nil {
		t.Fatal(err)
	}
	r, err := p.Chance(Item{}, cs, []Target{{Type: "MovementVelocity"}, {Type: "IncreasedLife"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Rough Greaves transmute + Greater Body (%s) + exalt: P(MS & life) = %.4f (%s), blocked %.4f",
		cs[1].Guaranteed().Mod.ID, r.Probability, r.Method, r.EssenceBlocked)
}
