package data

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedEssencesParse(t *testing.T) {
	e, err := EmbeddedEssences()
	if err != nil {
		t.Fatal(err)
	}
	if e.Version == "" || e.Source == "" || len(e.ByName) < 70 {
		t.Fatalf("embedded table: version %q, source %q, %d essences", e.Version, e.Source, len(e.ByName))
	}
	ids, ok := e.ModsFor("Essence of the Body", "Body Armour")
	if !ok || len(ids) == 0 {
		t.Errorf("Essence of the Body on Body Armour = %v, %v", ids, ok)
	}
	if _, ok := e.ModsFor("essence of the body", "Body Armour"); !ok {
		t.Error("lookup should ignore case of the essence name")
	}
	if _, ok := e.ModsFor("Essence of the Body", "No Such Class"); ok {
		t.Error("unknown class should give ok=false")
	}
}

func TestLoadEssencesMissingFile(t *testing.T) {
	e, err := LoadEssences(filepath.Join(t.TempDir(), "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	if e.Path != "" || e.Overrides != 0 || len(e.ByName) == 0 {
		t.Errorf("missing file: path %q, overrides %d, %d essences", e.Path, e.Overrides, len(e.ByName))
	}
}

func TestLoadEssencesOverride(t *testing.T) {
	emb, err := EmbeddedEssences()
	if err != nil {
		t.Fatal(err)
	}
	gloves, _ := emb.ModsFor("Essence of the Body", "Gloves")
	path := filepath.Join(t.TempDir(), "essences.json")
	body := `{"essences":{
	 "essence of the body":{"mods":{"Body Armour":["X1"],"Wand":[]}},
	 "Essence of Testing":{"mods":{"Boots":["Y1"]}}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := LoadEssences(path)
	if err != nil {
		t.Fatal(err)
	}
	if e.Path != path || e.Overrides != 3 {
		t.Errorf("path %q overrides %d, want %q and 3", e.Path, e.Overrides, path)
	}
	if ids, _ := e.ModsFor("Essence of the Body", "Body Armour"); len(ids) != 1 || ids[0] != "X1" {
		t.Errorf("overridden pair = %v, want [X1]", ids)
	}
	if ids, _ := e.ModsFor("Essence of the Body", "Gloves"); strings.Join(ids, ",") != strings.Join(gloves, ",") {
		t.Errorf("other class changed: %v, want %v", ids, gloves)
	}
	if ids, ok := e.ModsFor("Essence of the Body", "Wand"); !ok || len(ids) != 0 {
		t.Errorf("empty list = %v, %v; want [] and ok", ids, ok)
	}
	if ids, ok := e.ModsFor("Essence of Testing", "Boots"); !ok || ids[0] != "Y1" {
		t.Errorf("new essence = %v, %v", ids, ok)
	}
}

func TestLoadEssencesBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "essences.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEssences(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("broken file error = %v, want one naming %s", err, path)
	}
}

func TestParseEssenceItems(t *testing.T) {
	bases := `{
	 "Metadata/Items/Currency/CurrencyEssenceLife":{"name":"Essence of the Body","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Upgrades a [ItemRarity|Magic] item to a [ItemRarity|Rare] item, adding a guaranteed modifier"}},
	 "Metadata/Items/Currency/CurrencyEssenceUnreleased":{"name":"Essence of Nothing","item_class":"StackableCurrency","domain":"undefined","release_state":"unreleased","properties":{"description":"x"}},
	 "Metadata/Items/Currency/CurrencyDelveCraftingCorruptEssence":{"name":"Glyphic Fossil","item_class":"StackableCurrency","domain":"undefined","release_state":"released","properties":{"description":"Has a Corrupt Essence modifier"}}
	}`
	s, err := Parse([]byte(`{}`), []byte(bases))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.EssenceItems) != 1 {
		t.Fatalf("essence items %+v, want only Essence of the Body", s.EssenceItems)
	}
	if want := "Upgrades a Magic item to a Rare item, adding a guaranteed modifier"; s.EssenceItems[0].Description != want {
		t.Errorf("description %q, want %q", s.EssenceItems[0].Description, want)
	}
	if len(s.Bases) != 0 {
		t.Errorf("currency items must not become bases: %d", len(s.Bases))
	}
}

// TestRealEssences checks the embedded table against the cached RePoE data
// when POE2_CRAFT_LIVE=1.
func TestRealEssences(t *testing.T) {
	if os.Getenv("POE2_CRAFT_LIVE") == "" {
		t.Skip("set POE2_CRAFT_LIVE=1 to test against real data")
	}
	s, err := Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e, err := EmbeddedEssences()
	if err != nil {
		t.Fatal(err)
	}
	released := map[string]bool{}
	for _, it := range s.EssenceItems {
		released[it.Name] = true
	}
	for name, em := range e.ByName {
		if !released[name] {
			t.Errorf("%s is not a released essence in base_items (data %s)", name, s.Version)
		}
		for class, ids := range em.Mods {
			for _, id := range ids {
				if _, ok := s.Mods[id]; !ok {
					t.Errorf("%s on %s: mod %s not in game data %s", name, class, id, s.Version)
				}
			}
		}
	}
	t.Logf("data %s: %d released essences, %d in the table", s.Version, len(s.EssenceItems), len(e.ByName))
}
