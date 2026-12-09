package craft

import "math/rand/v2"

// Orb of Annulment: removes one random modifier from a magic or rare item;
// the rarity does not change. The data export only says "Removes a random
// modifier from an item"; the magic/rare requirement and the unchanged rarity
// are from game knowledge.

// annulRemovable returns the indices of the mods annul may remove. For now
// every mod can go. It is the hook for omens: Sinistral/Dextral Annulment
// (prefixes or suffixes only), Omen of Light (desecrated mods only) and
// Greater Annulment (two draws).
func annulRemovable(it Item) []int {
	out := make([]int, len(it.Mods))
	for i := range out {
		out[i] = i
	}
	return out
}

// withoutMod returns a copy of it without mod i; rarity and stuck are kept.
func withoutMod(it Item, i int) Item {
	n := it.clone()
	n.Mods = append(n.Mods[:i], n.Mods[i+1:]...)
	return n
}

// annulExact returns one outcome per removable mod, each equally likely.
func (p *Pool) annulExact(c *Currency, it Item) ([]outcome, error) {
	if _, _, err := precheck(c, p, it); err != nil {
		return nil, err
	}
	rem := annulRemovable(it)
	out := make([]outcome, 0, len(rem))
	for _, i := range rem {
		out = append(out, outcome{1 / float64(len(rem)), withoutMod(it, i)})
	}
	return out, nil
}

// annulSample removes one removable mod at random with a single RNG draw.
func (p *Pool) annulSample(c *Currency, it Item, rng *rand.Rand) (Item, error) {
	if _, _, err := precheck(c, p, it); err != nil {
		return it, err
	}
	rem := annulRemovable(it)
	return withoutMod(it, rem[rng.IntN(len(rem))]), nil
}
