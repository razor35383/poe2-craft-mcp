package craft

import "testing"

// TestFixedSeedRegression pins the exact outputs of the existing orbs at fixed
// seeds, recorded before essences were added. Any change to the RNG draw order
// or to the sampling loops of existing orbs shows up here.
func TestFixedSeedRegression(t *testing.T) {
	p := testPool(t, 86)

	sim, err := p.Simulate(Item{}, steps(t, "transmute", "aug"), nil, 0, []Target{{Type: "A"}, {Type: "C"}}, 200_000, 42)
	if err != nil {
		t.Fatal(err)
	}
	if sim.SuccessRate != 0.50134 {
		t.Errorf("transmute+aug seed 42: success %v, want 0.50134", sim.SuccessRate)
	}

	start, err := p.NewItem(Rare, []string{"A1", "C1"})
	if err != nil {
		t.Fatal(err)
	}
	chaos, err := LookupCurrency("Chaos Orb")
	if err != nil {
		t.Fatal(err)
	}
	spam, err := p.Simulate(start, nil, chaos, 1000, []Target{{Type: "B"}}, 50_000, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := Spread{Mean: 1.7094, P50: 1, P90: 3, Max: 12}
	if spam.SuccessRate != 1 || spam.AvgUsed["chaos"] != 1.7094 || *spam.SpamOnHit != want {
		t.Errorf("chaos spam seed 7: %v %v %+v, want 1 1.7094 %+v", spam.SuccessRate, spam.AvgUsed["chaos"], *spam.SpamOnHit, want)
	}

	ts, err := p.resolveTargets([]Target{{Type: "A", MinTier: 1}, {Type: "B"}, {Type: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	mc, err := p.monteCarloChance(Item{}, steps(t, "transmute", "aug", "regal", "chaos", "chaos"), ts, 100_000, 3)
	if err != nil {
		t.Fatal(err)
	}
	if mc.Probability != 0.50002 || mc.StdErr != 0.0015811388288192786 ||
		mc.PerTarget[0].Probability != 0.50002 || mc.PerTarget[1].Probability != 1 || mc.PerTarget[2].Probability != 1 {
		t.Errorf("monte carlo seed 3: %+v", mc)
	}
}
