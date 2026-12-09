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
)

// Currency is one crafting orb.
type Currency struct {
	Key      string // canonical key used in steps
	Name     string // in-game name, also the poe.ninja name
	MinLevel int    // minimum modifier level of the mod it adds (Greater/Perfect orbs)
	kind     kind
}

// Minimum modifier levels of Greater/Perfect orbs. They are not in the game
// data export; these values follow the 0.2+ patch notes and should be
// checked in game after a patch.
var currencies = []*Currency{
	{"transmute", "Orb of Transmutation", 0, kTransmute},
	{"greater_transmute", "Greater Orb of Transmutation", 55, kTransmute},
	{"perfect_transmute", "Perfect Orb of Transmutation", 70, kTransmute},
	{"augment", "Orb of Augmentation", 0, kAugment},
	{"greater_augment", "Greater Orb of Augmentation", 55, kAugment},
	{"perfect_augment", "Perfect Orb of Augmentation", 70, kAugment},
	{"regal", "Regal Orb", 0, kRegal},
	{"greater_regal", "Greater Regal Orb", 35, kRegal},
	{"perfect_regal", "Perfect Regal Orb", 50, kRegal},
	{"exalt", "Exalted Orb", 0, kExalt},
	{"greater_exalt", "Greater Exalted Orb", 35, kExalt},
	{"perfect_exalt", "Perfect Exalted Orb", 50, kExalt},
	{"chaos", "Chaos Orb", 0, kChaos},
	{"greater_chaos", "Greater Chaos Orb", 35, kChaos},
	{"perfect_chaos", "Perfect Chaos Orb", 50, kChaos},
	{"alchemy", "Orb of Alchemy", 0, kAlchemy},
}

var aliases = map[string]string{
	"transmutation": "transmute", "trans": "transmute",
	"aug": "augment", "augmentation": "augment",
	"exalted": "exalt", "ex": "exalt",
	"alch": "alchemy",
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

// ExpandSteps turns a method name or step list into currencies.
func ExpandSteps(method string, steps []string) ([]*Currency, error) {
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
		c, err := LookupCurrency(s)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
