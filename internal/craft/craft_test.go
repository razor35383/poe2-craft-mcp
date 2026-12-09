package craft

import (
	"context"
	"math"
	"os"
	"testing"

	"github.com/razor35383/poe2-craft-mcp/internal/data"
)

const testMods = `{
 "A1": {"domain":"item","generation_type":"prefix","groups":["A"],"type":"A","required_level":1,"text":"a low","spawn_weights":[{"tag":"boots","weight":1},{"tag":"default","weight":0}]},
 "A2": {"domain":"item","generation_type":"prefix","groups":["A"],"type":"A","required_level":50,"text":"a high","spawn_weights":[{"tag":"boots","weight":1},{"tag":"default","weight":0}]},
 "B1": {"domain":"item","generation_type":"prefix","groups":["B"],"type":"B","required_level":1,"text":"b","spawn_weights":[{"tag":"boots","weight":1}]},
 "C1": {"domain":"item","generation_type":"suffix","groups":["C"],"type":"C","required_level":1,"text":"c","spawn_weights":[{"tag":"default","weight":1}]},
 "D1": {"domain":"item","generation_type":"suffix","groups":["D"],"type":"D","required_level":1,"text":"gloves only","spawn_weights":[{"tag":"gloves","weight":1},{"tag":"default","weight":0}]},
 "E1": {"domain":"item","generation_type":"suffix","groups":["E"],"type":"E","required_level":1,"text":"essence","is_essence_only":true,"spawn_weights":[{"tag":"default","weight":1}]},
 "EF1": {"domain":"item","generation_type":"suffix","groups":["F"],"type":"F","required_level":1,"text":"essence f","spawn_weights":[{"tag":"default","weight":0}]},
 "EG1": {"domain":"item","generation_type":"prefix","groups":["G"],"type":"G","required_level":1,"text":"essence g","is_essence_only":true,"spawn_weights":[]},
 "EB1": {"domain":"item","generation_type":"prefix","groups":["B"],"type":"B","required_level":60,"text":"essence b","spawn_weights":[{"tag":"default","weight":0}]},
 "AG1": {"domain":"item","generation_type":"prefix","groups":["A"],"type":"A","required_level":1,"text":"a on gloves","spawn_weights":[{"tag":"gloves","weight":1},{"tag":"default","weight":0}]}
}`

const testBases = `{"Boots1":{"name":"Test Boots","item_class":"Boots","tags":["boots","default"],"domain":"item","release_state":"released"},
 "Metadata/Items/Currency/CurrencyEssenceFen":{"name":"Essence of the Fen","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Upgrades a [ItemRarity|Magic] item to a [ItemRarity|Rare] item, adding a guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyEssenceCold":{"name":"Essence of Cold","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Upgrades a [ItemRarity|Magic] item to a [ItemRarity|Rare] item, adding a guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyLesserEssenceGlory":{"name":"Lesser Essence of Glory","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Upgrades a [ItemRarity|Magic] item to a [ItemRarity|Rare] item, adding a guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyPerfectEssenceGlory":{"name":"Perfect Essence of Glory","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Removes a random modifier and augments a [ItemRarity|Rare] item with a new guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyPerfectEssenceAsh":{"name":"Perfect Essence of Ash","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Removes a random modifier and augments a [ItemRarity|Rare] item with a new guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyGreaterEssenceInfinite":{"name":"Greater Essence of the Infinite","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Upgrades a [ItemRarity|Magic] item to a [ItemRarity|Rare] item, adding a guaranteed modifier"}},
 "Metadata/Items/Currency/CurrencyCorruptedEssenceHysteria":{"name":"Essence of Hysteria","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Removes a random modifier and augments a [ItemRarity|Rare] item with a new guaranteed modifier"}}
}`

func testStore(t *testing.T) *data.Store {
	t.Helper()
	s, err := data.Parse([]byte(testMods), []byte(testBases))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testPool(t *testing.T, ilvl int) *Pool {
	t.Helper()
	p, _ := testPoolStore(t, ilvl)
	return p
}

func testPoolStore(t *testing.T, ilvl int) (*Pool, *data.Store) {
	t.Helper()
	s := testStore(t)
	w := &data.Weights{
		Brackets: []data.Bracket{{MinLevel: 0, Weight: 1}},
		Mods:     map[string]float64{"A1": 100, "A2": 100, "B1": 200, "C1": 100},
	}
	return BuildPool(s, w, s.FindBases("test boots")[0], ilvl), s
}

func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.5f, want %.5f", name, got, want)
	}
}

func steps(t *testing.T, ss ...string) []*Currency {
	t.Helper()
	cs, err := ExpandSteps("", ss)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func TestPoolFiltersAndTiers(t *testing.T) {
	p := testPool(t, 86)
	if len(p.All) != 4 {
		t.Fatalf("pool has %d mods, want 4 (gloves-only and essence-only excluded)", len(p.All))
	}
	if p.ByID["A2"].Tier != 1 || p.ByID["A1"].Tier != 2 {
		t.Errorf("tiers: A2=%d A1=%d, want 1 and 2", p.ByID["A2"].Tier, p.ByID["A1"].Tier)
	}
}

func TestTransmute(t *testing.T) {
	p := testPool(t, 86)
	r, err := p.Chance(Item{}, steps(t, "transmute"), []Target{{Type: "C"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(C)", r.Probability, 0.2, 1e-12)
	if r.Method != "exact" {
		t.Errorf("method %s", r.Method)
	}
}

func TestTransmuteAug(t *testing.T) {
	p := testPool(t, 86)
	r, err := p.Chance(Item{}, steps(t, "transmute", "aug"), []Target{{Type: "A"}, {Type: "C"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	// A first (0.4) then the only open slot is a suffix: C for sure.
	// C first (0.2) then A among prefixes: 200/400.
	near(t, "P(A&C)", r.Probability, 0.4+0.2*0.5, 1e-12)
	near(t, "attempts", r.ExpectedAttempts, 2, 1e-9)
}

func TestTierNeedsItemLevel(t *testing.T) {
	p := testPool(t, 40)
	if _, err := p.Chance(Item{}, steps(t, "transmute"), []Target{{Type: "A", MinTier: 1}}, 0, 1); err == nil {
		t.Fatal("expected an item level error for A tier 1 at ilvl 40")
	}
	if _, err := p.Chance(Item{}, steps(t, "transmute"), []Target{{Type: "D"}}, 0, 1); err == nil {
		t.Fatal("expected an error for a type that cannot roll on boots")
	}
}

func TestChaos(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Chance(start, steps(t, "chaos"), []Target{{Type: "B"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(B)", r.Probability, 0.5*0.5+0.5*2.0/3, 1e-12)
}

func TestGreaterExaltMinLevel(t *testing.T) {
	p := testPool(t, 86)
	start, _ := p.NewItem(Rare, []string{"C1"})
	// Greater Exalted: mod level >= 35, so only A2 can be added.
	r, err := p.Chance(start, steps(t, "greater_exalt"), []Target{{Type: "A", MinTier: 1}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(A T1)", r.Probability, 1, 1e-12)
}

func TestSimulateMatchesExact(t *testing.T) {
	p := testPool(t, 86)
	targets := []Target{{Type: "A"}, {Type: "C"}}
	sim, err := p.Simulate(Item{}, steps(t, "transmute", "aug"), nil, 0, targets, 200_000, 42)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "sim success", sim.SuccessRate, 0.5, 0.005)
	again, _ := p.Simulate(Item{}, steps(t, "transmute", "aug"), nil, 0, targets, 200_000, 42)
	if again.SuccessRate != sim.SuccessRate {
		t.Error("same seed gave a different result")
	}
}

func TestChaosSpam(t *testing.T) {
	p := testPool(t, 86)
	start, _ := p.NewItem(Rare, []string{"A1", "C1"})
	chaos, _ := LookupCurrency("Chaos Orb")
	sim, err := p.Simulate(start, nil, chaos, 1000, []Target{{Type: "B"}}, 50_000, 7)
	if err != nil {
		t.Fatal(err)
	}
	if sim.SuccessRate < 0.999 || sim.SpamOnHit == nil || sim.SpamOnHit.Mean < 1 {
		t.Errorf("unexpected spam result %+v", sim)
	}
}

func TestLookupCurrency(t *testing.T) {
	for in, want := range map[string]string{
		"aug": "augment", "Greater Exalted Orb": "greater_exalt", "perfect chaos": "perfect_chaos",
		"orb of transmutation": "transmute", "greater_orb_of_augmentation": "greater_augment", "exalted_orb": "exalt",
	} {
		c, err := LookupCurrency(in)
		if err != nil || c.Key != want {
			t.Errorf("LookupCurrency(%q) = %v, %v; want %s", in, c, err, want)
		}
	}
}

// TestRealData runs against the cached RePoE download when
// POE2_CRAFT_LIVE=1, as a smoke test of the real pool.
func TestRealData(t *testing.T) {
	if os.Getenv("POE2_CRAFT_LIVE") == "" {
		t.Skip("set POE2_CRAFT_LIVE=1 to test against real data")
	}
	s, err := data.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := data.LoadWeights("does-not-exist.json")
	bs := s.FindBases("Rough Greaves")
	if len(bs) == 0 {
		t.Fatal("Rough Greaves not found")
	}
	p := BuildPool(s, w, bs[0], 82)
	if len(p.TiersOf("MovementVelocity")) == 0 {
		t.Fatal("boots have no movement speed")
	}
	r, err := p.Chance(Item{}, steps(t, "transmute", "aug"), []Target{{Type: "MovementVelocity", MinTier: 2}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("data %s, P(MS T2+) trans+aug = %.4f (%s)", s.Version, r.Probability, r.Method)
}

func TestSlotCheck(t *testing.T) {
	p := testPool(t, 86)
	_, err := p.Chance(Item{}, steps(t, "transmute", "aug"), []Target{{Type: "A"}, {Type: "B"}}, 0, 1)
	if err == nil {
		t.Fatal("two prefixes on a magic item should be rejected")
	}
	r, err := p.Chance(Item{}, steps(t, "transmute", "aug", "regal"), []Target{{Type: "A"}, {Type: "B"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Three mods from the three types A, B, C: always all of them.
	near(t, "t/a/r A&B", r.Probability, 1, 1e-12)
}
