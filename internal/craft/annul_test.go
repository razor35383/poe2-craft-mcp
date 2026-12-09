package craft

import (
	"strings"
	"testing"
)

func annulOrb(t *testing.T) *Currency {
	t.Helper()
	c, err := LookupCurrency("annul")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAnnulRare(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "B1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Chance(start, steps(t, "annul"), []Target{{Type: "A"}, {Type: "C"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Method != "exact" {
		t.Errorf("method %s, want exact", r.Method)
	}
	near(t, "P(A&C)", r.Probability, 1.0/3, 1e-12)
	near(t, "P(A)", r.PerTarget[0].Probability, 2.0/3, 1e-12)
	near(t, "P(C)", r.PerTarget[1].Probability, 2.0/3, 1e-12)
}

func TestAnnulMagicKeepsRarity(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Magic, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	// Annul leaves A1 (1/2) or C1 (1/2). Augment then fills the empty slot:
	// after removing C1 a suffix (C) for sure; after removing A1 a prefix,
	// A with 200/400. Augment only works on magic, so the rarity stayed magic.
	r, err := p.Chance(start, steps(t, "annul", "augment"), []Target{{Type: "A"}, {Type: "C"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(A)", r.PerTarget[0].Probability, 0.75, 1e-12)
	near(t, "P(C)", r.PerTarget[1].Probability, 1, 1e-12)
}

func TestAnnulExaltEqualsChaos(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Chance(start, steps(t, "annul", "exalt"), []Target{{Type: "B"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Chance(start, steps(t, "chaos"), []Target{{Type: "B"}}, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(B) annul+exalt", a.Probability, 0.5*0.5+0.5*2.0/3, 1e-12)
	near(t, "annul+exalt vs chaos", a.Probability, c.Probability, 1e-12)
}

func TestAnnulErrors(t *testing.T) {
	p := testPool(t, 86)
	empty, err := p.NewItem(Rare, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		start Item
		steps []string
		want  string
	}{
		{"normal item", Item{}, []string{"annul"}, "magic or rare"},
		{"no mods", empty, []string{"annul"}, "has none"},
		{"annul twice on one mod", Item{}, []string{"transmute", "annul", "annul"}, "has none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// No targets: the slot check must not answer before the orb precheck.
			_, err := p.Chance(tc.start, steps(t, tc.steps...), nil, 0, 1)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestAnnulMonteCarlo(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "B1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	ts, err := p.resolveTargets([]Target{{Type: "A"}, {Type: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.monteCarloChance(start, steps(t, "annul"), ts, 200_000, 5)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P(A&C) monte carlo", r.Probability, 1.0/3, 0.005)
}

func TestAnnulSampleOneDraw(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "B1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	r1, r2 := newRNG(9), newRNG(9)
	got, err := p.annulSample(annulOrb(t), start, r1)
	if err != nil {
		t.Fatal(err)
	}
	i := r2.IntN(3)
	if want := withoutMod(start, i); got.key() != want.key() {
		t.Errorf("removed wrong mod: got %s, want %s", got.key(), want.key())
	}
	if got.Rarity != Rare {
		t.Errorf("rarity %s, want rare", got.Rarity)
	}
	if a, b := r1.Uint64(), r2.Uint64(); a != b {
		t.Errorf("annulSample used more than one draw: next %d vs %d", a, b)
	}
}

func TestAnnulStuckItem(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	start.stuck = true
	c := annulOrb(t)
	outs, err := p.applyExact(c, start, maxExactStates)
	if err != nil {
		t.Fatal(err)
	}
	if len(outs) != 1 || outs[0].p != 1 || outs[0].it.key() != start.key() {
		t.Errorf("exact on stuck item: %+v", outs)
	}
	got, err := p.applySample(c, start, newRNG(1))
	if err != nil {
		t.Fatal(err)
	}
	if got.key() != start.key() {
		t.Errorf("sample on stuck item changed it: %s", got.key())
	}
}

func TestAnnulCannotBeSpammed(t *testing.T) {
	p := testPool(t, 86)
	start, err := p.NewItem(Rare, []string{"A1", "B1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Simulate(start, nil, annulOrb(t), 100, []Target{{Type: "A"}}, 10, 1)
	if err == nil || !strings.Contains(err.Error(), "cannot be spammed") {
		t.Errorf("err = %v, want a spam error", err)
	}
}

func TestLookupAnnul(t *testing.T) {
	for _, s := range []string{"annul", "annulment", "Orb of Annulment", "orb_of_annulment", "annulment_orb", "ANNUL"} {
		c, err := LookupCurrency(s)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		if c.Key != "annul" || c.Kind() != "orb" {
			t.Errorf("%q: key %s kind %s, want annul orb", s, c.Key, c.Kind())
		}
	}
	for _, s := range []string{"greater_annul", "eldritch annulment"} {
		if _, err := LookupCurrency(s); err == nil || !strings.Contains(err.Error(), "unknown currency") {
			t.Errorf("%q: err = %v, want unknown currency", s, err)
		}
	}
}

func TestAnnulSlotCheck(t *testing.T) {
	p := testPool(t, 86)
	_, err := p.Chance(Item{}, steps(t, "transmute", "annul"), []Target{{Type: "A"}, {Type: "B"}}, 0, 1)
	if err == nil || !strings.Contains(err.Error(), "magic") {
		t.Errorf("err = %v, want a slot error for a magic item", err)
	}
}
