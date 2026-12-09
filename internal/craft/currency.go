package craft

import (
	"fmt"
	"sort"
	"strings"
)

type kind int

const (
	kTransmute kind = iota
	kAugment
	kRegal
	kExalt
	kChaos
	kAlchemy
	kEssence        // magic -> rare plus a guaranteed mod
	kPerfectEssence // rare: remove a random mod, add a guaranteed mod
	kAnnul          // magic or rare: remove a random mod, rarity unchanged
)

// Currency is one crafting orb.
type Currency struct {
	Key      string // canonical key used in steps
	Name     string // in-game name, also the poe.ninja name
	MinLevel int    // minimum modifier level of the mod it adds (Greater/Perfect orbs)
	Note     string // how an essence was bound to its mod, "" for orbs
	kind     kind
	// guaranteed is the mod an essence adds on the current base; nil for
	// orbs and for essences not yet bound with Pool.BindEssences.
	guaranteed *PoolMod
}

// IsEssence reports whether c is an essence.
func (c *Currency) IsEssence() bool { return c.kind == kEssence || c.kind == kPerfectEssence }

// Kind names what c does: "orb", "essence" (magic -> rare) or
// "perfect_essence" (remove a random mod from a rare, add one).
func (c *Currency) Kind() string {
	switch c.kind {
	case kEssence:
		return "essence"
	case kPerfectEssence:
		return "perfect_essence"
	case kTransmute, kAugment, kRegal, kExalt, kChaos, kAlchemy, kAnnul:
	}
	return "orb"
}

// Guaranteed returns the mod a bound essence adds, or nil.
func (c *Currency) Guaranteed() *PoolMod { return c.guaranteed }

// Minimum modifier levels of Greater/Perfect orbs. They are not in the game
// data export; these values follow the 0.2+ patch notes and should be
// checked in game after a patch.
var currencies = []*Currency{
	orb("transmute", "Orb of Transmutation", 0, kTransmute),
	orb("greater_transmute", "Greater Orb of Transmutation", 55, kTransmute),
	orb("perfect_transmute", "Perfect Orb of Transmutation", 70, kTransmute),
	orb("augment", "Orb of Augmentation", 0, kAugment),
	orb("greater_augment", "Greater Orb of Augmentation", 55, kAugment),
	orb("perfect_augment", "Perfect Orb of Augmentation", 70, kAugment),
	orb("regal", "Regal Orb", 0, kRegal),
	orb("greater_regal", "Greater Regal Orb", 35, kRegal),
	orb("perfect_regal", "Perfect Regal Orb", 50, kRegal),
	orb("exalt", "Exalted Orb", 0, kExalt),
	orb("greater_exalt", "Greater Exalted Orb", 35, kExalt),
	orb("perfect_exalt", "Perfect Exalted Orb", 50, kExalt),
	orb("chaos", "Chaos Orb", 0, kChaos),
	orb("greater_chaos", "Greater Chaos Orb", 35, kChaos),
	orb("perfect_chaos", "Perfect Chaos Orb", 50, kChaos),
	orb("alchemy", "Orb of Alchemy", 0, kAlchemy),
	orb("annul", "Orb of Annulment", 0, kAnnul),
}

func orb(key, name string, minLevel int, k kind) *Currency {
	return &Currency{Key: key, Name: name, MinLevel: minLevel, kind: k}
}

var aliases = map[string]string{
	"transmutation": "transmute", "trans": "transmute",
	"aug": "augment", "augmentation": "augment",
	"exalted": "exalt", "ex": "exalt",
	"alch": "alchemy", "annulment": "annul",
}

// LookupCurrency accepts a key ("greater_exalt"), an in-game name
// ("Greater Exalted Orb") or a short alias ("aug").
func LookupCurrency(s string) (*Currency, error) {
	k := strings.ToLower(strings.TrimSpace(s))
	for _, c := range currencies {
		if strings.ToLower(c.Name) == k {
			return c, nil
		}
	}
	k = strings.NewReplacer(" ", "_", "-", "_").Replace(k)
	k = strings.TrimPrefix(k, "orb_of_")
	k = strings.TrimSuffix(k, "_orb")
	k = strings.ReplaceAll(k, "_orb_of_", "_")
	parts := strings.Split(k, "_")
	if a, ok := aliases[parts[len(parts)-1]]; ok {
		parts[len(parts)-1] = a
	}
	k = strings.Join(parts, "_")
	for _, c := range currencies {
		if c.Key == k {
			return c, nil
		}
	}
	return nil, fmt.Errorf("unknown currency %q; known: %s", s, strings.Join(CurrencyKeys(), ", "))
}

// CurrencyKeys lists the canonical keys.
func CurrencyKeys() []string {
	var out []string
	for _, c := range currencies {
		out = append(out, c.Key)
	}
	sort.Strings(out)
	return out
}

// Methods are named step sequences, shortcuts for common crafts.
var Methods = map[string][]string{
	"transmute":       {"transmute"},
	"transmute_aug":   {"transmute", "augment"},
	"trans_aug_regal": {"transmute", "augment", "regal"},
	"alchemy":         {"alchemy"},
}

// ExpandSteps turns a method name or step list of orbs into currencies.
func ExpandSteps(method string, steps []string) ([]*Currency, error) {
	return ExpandStepsWith(nil, method, steps)
}

// ExpandStepsWith is ExpandSteps that also accepts the essences of cat.
// Essences are not yet bound to a mod; see Pool.BindEssences.
func ExpandStepsWith(cat *EssenceCatalog, method string, steps []string) ([]*Currency, error) {
	if method != "" {
		if len(steps) > 0 {
			return nil, fmt.Errorf("give either method or steps, not both")
		}
		m, ok := Methods[strings.ToLower(method)]
		if !ok {
			var names []string
			for n := range Methods {
				names = append(names, n)
			}
			sort.Strings(names)
			return nil, fmt.Errorf("unknown method %q; known: %s (or pass steps)", method, strings.Join(names, ", "))
		}
		steps = m
	}
	var out []*Currency
	for _, s := range steps {
		c, err := Resolve(cat, s)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
