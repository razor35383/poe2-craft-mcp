// Command poe2-craft-mcp is a stdio MCP server that computes Path of Exile 2
// crafting odds and costs. Claude only translates the request into
// parameters; all numbers come from this program.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/razor35383/poe2-craft-mcp/internal/craft"
	"github.com/razor35383/poe2-craft-mcp/internal/data"
	"github.com/razor35383/poe2-craft-mcp/internal/prices"
)

const version = "0.1.0"

type app struct {
	mu     sync.Mutex
	store  *data.Store // guarded by mu
	prices *prices.Client
}

// snapshot is the data one tool call works with. It is built under a.mu and
// then only read, so handlers never touch shared fields of app.
type snapshot struct {
	store    *data.Store
	weights  *data.Weights
	essences *data.Essences
}

// loadAll returns the game data, the weights and the essence table. Weights
// and essence overrides are re-read every call so edits apply at once.
func (a *app) loadAll(ctx context.Context) (snapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil || time.Since(a.store.FetchedAt) > 24*time.Hour {
		s, err := data.Load(ctx)
		if err != nil {
			if a.store == nil {
				return snapshot{}, err
			}
		} else {
			a.store = s
		}
	}
	w, err := data.LoadWeights(data.WeightsPath())
	if err != nil {
		return snapshot{}, err
	}
	e, err := data.LoadEssences(data.EssencesPath())
	if err != nil {
		return snapshot{}, err
	}
	return snapshot{store: a.store, weights: w, essences: e}, nil
}

// meta is attached to every answer so the numbers can be judged.
type meta struct {
	Game        string `json:"game"`
	DataVersion string `json:"data_version"`
	DataFetched string `json:"data_fetched"`
	Weights     string `json:"weights"`
	Essences    string `json:"essences"`
}

func (sn snapshot) meta() meta {
	w := "ESTIMATED: PoE2 game data has no real spawn weights; weights come from level brackets (higher tier = rarer)"
	if sn.weights.Loaded {
		w = fmt.Sprintf("estimated, with %d mod overrides and %d type multipliers from %s",
			len(sn.weights.Mods), len(sn.weights.TypeMultipliers), sn.weights.Path)
	}
	e := "essence table not loaded"
	if sn.essences != nil {
		e = fmt.Sprintf("HAND-COLLECTED essence table for %s (%s)", sn.essences.Version, sn.essences.Source)
		if sn.essences.Path != "" {
			e += fmt.Sprintf(", with %d essence/class overrides from %s", sn.essences.Overrides, sn.essences.Path)
		}
	}
	return meta{
		Game: sn.store.Game, DataVersion: sn.store.Version,
		DataFetched: sn.store.FetchedAt.Format("2006-01-02 15:04"), Weights: w, Essences: e,
	}
}

func (a *app) base(s *data.Store, name string) (*data.Base, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("base is required")
	}
	bs := s.FindBases(name)
	switch {
	case len(bs) == 0:
		return nil, fmt.Errorf("no PoE2 base named %q; call find_base with part of the name", name)
	case len(bs) > 1 && !strings.EqualFold(bs[0].Name, name):
		var names []string
		for i, b := range bs {
			if i == 15 {
				names = append(names, "...")
				break
			}
			names = append(names, b.Name)
		}
		return nil, fmt.Errorf("%q matches several bases: %s", name, strings.Join(names, ", "))
	}
	return bs[0], nil
}

// withTags returns a copy of b with extra tags (e.g. an influence such as
// marksman), checking each tag is one some item mod spawns on.
func withTags(s *data.Store, b *data.Base, extra []string) (*data.Base, error) {
	if len(extra) == 0 {
		return b, nil
	}
	known := map[string]bool{}
	for _, m := range s.ItemMods {
		for _, tw := range m.Spawn {
			if tw.Weight > 0 {
				known[tw.Tag] = true
			}
		}
	}
	c := *b
	c.Tags = append([]string(nil), b.Tags...)
	for _, t := range extra {
		t = strings.ToLower(strings.TrimSpace(t))
		if !known[t] {
			return nil, fmt.Errorf("no item mod spawns on tag %q", t)
		}
		c.Tags = append(c.Tags, t)
	}
	return &c, nil
}

// ---- find_base -------------------------------------------------------------

type findBaseIn struct {
	Name string `json:"name" jsonschema:"base type name or part of it, in English, e.g. Rough Greaves or greaves"`
}

type baseOut struct {
	Name      string   `json:"name"`
	Class     string   `json:"item_class"`
	Tags      []string `json:"tags"`
	DropLevel int      `json:"drop_level"`
	MaxRareP  int      `json:"max_prefixes_rare"`
	MaxRareS  int      `json:"max_suffixes_rare"`
}

type findBaseOut struct {
	Bases []baseOut `json:"bases"`
	More  int       `json:"more_not_shown,omitempty"`
	Meta  meta      `json:"meta"`
}

func (a *app) findBase(ctx context.Context, _ *mcp.CallToolRequest, in findBaseIn) (*mcp.CallToolResult, findBaseOut, error) {
	sn, err := a.loadAll(ctx)
	if err != nil {
		return nil, findBaseOut{}, err
	}
	s, w := sn.store, sn.weights
	bs := s.FindBases(in.Name)
	if len(bs) == 0 {
		return nil, findBaseOut{}, fmt.Errorf("no PoE2 base matches %q (names are in English)", in.Name)
	}
	out := findBaseOut{Meta: sn.meta()}
	for i, b := range bs {
		if i == 25 {
			out.More = len(bs) - 25
			break
		}
		p := craft.BuildPool(s, w, b, 100)
		out.Bases = append(out.Bases, baseOut{
			Name: b.Name, Class: b.Class, Tags: b.Tags, DropLevel: b.DropLevel,
			MaxRareP: p.MaxP, MaxRareS: p.MaxS,
		})
	}
	return nil, out, nil
}

// ---- mod_pool --------------------------------------------------------------

type modPoolIn struct {
	Base       string   `json:"base" jsonschema:"exact base type name"`
	ILvl       int      `json:"ilvl" jsonschema:"item level"`
	Generation string   `json:"generation,omitempty" jsonschema:"prefix or suffix; omit for both"`
	Search     string   `json:"search,omitempty" jsonschema:"only types whose name or text contains this (English), e.g. movement or life"`
	AllTiers   bool     `json:"all_tiers,omitempty" jsonschema:"also list tiers above the item level"`
	ExtraTags  []string `json:"extra_tags,omitempty" jsonschema:"tags the item has on top of its base, from properties like influences, e.g. [marksman]"`
}

type tierOut struct {
	Tier     int     `json:"tier"`
	ModID    string  `json:"mod_id"`
	Level    int     `json:"level"`
	Text     string  `json:"text"`
	Weight   float64 `json:"weight"`
	Source   string  `json:"weight_source"`
	Eligible bool    `json:"can_roll_at_ilvl"`
}

type typeOut struct {
	Type   string    `json:"type"`
	Gen    string    `json:"generation"`
	Groups []string  `json:"groups"`
	Weight float64   `json:"total_weight_at_ilvl"`
	Chance float64   `json:"share_of_generation"`
	Tiers  []tierOut `json:"tiers"`
}

type modPoolOut struct {
	Base        string    `json:"base"`
	ILvl        int       `json:"ilvl"`
	PrefixTotal float64   `json:"prefix_weight_total"`
	SuffixTotal float64   `json:"suffix_weight_total"`
	Types       []typeOut `json:"types"`
	Meta        meta      `json:"meta"`
}

func (a *app) modPool(ctx context.Context, _ *mcp.CallToolRequest, in modPoolIn) (*mcp.CallToolResult, modPoolOut, error) {
	sn, err := a.loadAll(ctx)
	if err != nil {
		return nil, modPoolOut{}, err
	}
	s, w := sn.store, sn.weights
	b, err := a.base(s, in.Base)
	if err != nil {
		return nil, modPoolOut{}, err
	}
	if b, err = withTags(s, b, in.ExtraTags); err != nil {
		return nil, modPoolOut{}, err
	}
	if in.ILvl <= 0 {
		return nil, modPoolOut{}, fmt.Errorf("ilvl must be 1 or more")
	}
	p := craft.BuildPool(s, w, b, in.ILvl)
	out := modPoolOut{Base: b.Name, ILvl: in.ILvl, Meta: sn.meta()}
	for _, pm := range p.All {
		if pm.Eligible {
			if pm.Prefix {
				out.PrefixTotal += pm.Weight
			} else {
				out.SuffixTotal += pm.Weight
			}
		}
	}
	idx := map[string]int{}
	q := strings.ToLower(in.Search)
	for _, pm := range p.All {
		if in.Generation != "" && !strings.EqualFold(in.Generation, pm.Mod.GenType) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(pm.Mod.Type), q) && !strings.Contains(strings.ToLower(pm.Mod.Text), q) {
			continue
		}
		k := pm.Mod.GenType + ":" + pm.Mod.Type
		i, ok := idx[k]
		if !ok {
			i = len(out.Types)
			idx[k] = i
			out.Types = append(out.Types, typeOut{Type: pm.Mod.Type, Gen: pm.Mod.GenType, Groups: pm.Mod.Groups})
		}
		t := &out.Types[i]
		if pm.Eligible {
			t.Weight += pm.Weight
		}
		if pm.Eligible || in.AllTiers {
			t.Tiers = append(t.Tiers, tierOut{
				Tier: pm.Tier, ModID: pm.Mod.ID, Level: pm.Mod.Level, Text: pm.Mod.Text,
				Weight: pm.Weight, Source: pm.Source, Eligible: pm.Eligible,
			})
		}
	}
	kept := out.Types[:0]
	for _, t := range out.Types {
		if len(t.Tiers) == 0 {
			continue
		}
		total := out.SuffixTotal
		if t.Gen == "prefix" {
			total = out.PrefixTotal
		}
		if total > 0 {
			t.Chance = t.Weight / total
		}
		kept = append(kept, t)
	}
	out.Types = kept
	if len(out.Types) == 0 {
		return nil, out, fmt.Errorf("no mods match on %s at ilvl %d", b.Name, in.ILvl)
	}
	return nil, out, nil
}

// ---- chance / expected_cost / simulate -------------------------------------

type craftIn struct {
	Base        string         `json:"base" jsonschema:"exact base type name"`
	ILvl        int            `json:"ilvl" jsonschema:"item level"`
	Targets     []craft.Target `json:"targets" jsonschema:"wanted mods; all must be on the item"`
	Method      string         `json:"method,omitempty" jsonschema:"shortcut: transmute, transmute_aug, trans_aug_regal, alchemy"`
	Steps       []string       `json:"steps,omitempty" jsonschema:"orbs and essences in order instead of method, e.g. [transmute, augment, regal, exalt] or [transmute, Greater Essence of the Body, exalt]; Greater/Perfect orbs as greater_exalt, perfect_chaos; annul removes one random mod; essences by in-game name, key or short form (greater body)"`
	StartRarity string         `json:"start_rarity,omitempty" jsonschema:"normal (default), magic or rare"`
	StartMods   []string       `json:"start_mods,omitempty" jsonschema:"mod ids already on the item, from mod_pool"`
	Iterations  int            `json:"iterations,omitempty" jsonschema:"Monte Carlo runs when needed (default 200000, max 2000000)"`
	Seed        uint64         `json:"seed,omitempty" jsonschema:"random seed (default 1), for repeatable results"`
	ExtraTags   []string       `json:"extra_tags,omitempty" jsonschema:"tags the item has on top of its base, from properties like influences, e.g. [marksman]"`
}

// prepared is a validated craft request: pool, start item and bound steps.
type prepared struct {
	pool  *craft.Pool
	start craft.Item
	steps []*craft.Currency
	spam  *craft.Currency // nil without spam
	meta  meta            // of the data snapshot the request was built from
}

// essences describes the essences among steps and spam.
func (pr prepared) essences() []essenceUse {
	var out []essenceUse
	all := pr.steps
	if pr.spam != nil {
		all = append(append([]*craft.Currency(nil), all...), pr.spam)
	}
	seen := map[string]bool{}
	for _, c := range all {
		if !c.IsEssence() || seen[c.Key] {
			continue
		}
		seen[c.Key] = true
		out = append(out, essenceUseOf(c))
	}
	return out
}

func (a *app) prepare(ctx context.Context, in craftIn, spam string, needSteps bool) (prepared, error) {
	sn, err := a.loadAll(ctx)
	if err != nil {
		return prepared{}, err
	}
	s, w, e := sn.store, sn.weights, sn.essences
	b, err := a.base(s, in.Base)
	if err != nil {
		return prepared{}, err
	}
	if b, err = withTags(s, b, in.ExtraTags); err != nil {
		return prepared{}, err
	}
	if in.ILvl <= 0 {
		return prepared{}, fmt.Errorf("ilvl must be 1 or more")
	}
	if len(in.Targets) == 0 {
		return prepared{}, fmt.Errorf("targets is empty: give at least one {type, min_tier}")
	}
	p := craft.BuildPool(s, w, b, in.ILvl)
	r, err := craft.ParseRarity(in.StartRarity)
	if err != nil {
		return prepared{}, err
	}
	start, err := p.NewItem(r, in.StartMods)
	if err != nil {
		return prepared{}, err
	}
	cat := craft.NewEssenceCatalog(s)
	var steps []*craft.Currency
	if needSteps || in.Method != "" || len(in.Steps) > 0 {
		if steps, err = craft.ExpandStepsWith(cat, in.Method, in.Steps); err != nil {
			return prepared{}, err
		}
	}
	if spam != "" {
		c, err := craft.Resolve(cat, spam)
		if err != nil {
			return prepared{}, err
		}
		steps = append(steps, c)
	}
	// Bind essences before any sampling: this registers their mods' groups.
	if steps, err = p.BindEssences(s, e, steps); err != nil {
		return prepared{}, err
	}
	pr := prepared{pool: p, start: start, steps: steps, meta: sn.meta()}
	if spam != "" {
		pr.spam, pr.steps = steps[len(steps)-1], steps[:len(steps)-1]
	}
	return pr, nil
}

// essenceUse tells which mod an essence adds on the requested base.
type essenceUse struct {
	Essence string `json:"essence"`
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	ModID   string `json:"mod_id"`
	Text    string `json:"text"`
	Gen     string `json:"generation"`
	Tier    int    `json:"tier,omitempty"`
	InPool  bool   `json:"in_random_pool"`
	Note    string `json:"note,omitempty"`
}

const essenceAssumptions = "ASSUMPTIONS: the essence table is hand-collected (verify in game); the guaranteed mod ignores item level; " +
	"corrupted essences (Hysteria, Horror, Insanity, Breach) are treated as not corrupting the item; " +
	"a Perfect/corrupted essence removes a random mod, only of the same affix kind when that kind is full; " +
	"an essence whose mod group is already on the item is blocked (item unchanged, essence not used)"

// assumptionsFor returns the essence assumptions when essences are used.
func assumptionsFor(us []essenceUse) string {
	if len(us) == 0 {
		return ""
	}
	return essenceAssumptions
}

func essenceUseOf(c *craft.Currency) essenceUse {
	pm := c.Guaranteed()
	u := essenceUse{Essence: c.Name, Key: c.Key, Kind: c.Kind(), Note: c.Note}
	if pm == nil {
		return u
	}
	u.ModID, u.Text, u.Gen = pm.Mod.ID, pm.Mod.Text, pm.Mod.GenType
	u.InPool = pm.Source != craft.SourceEssence
	if u.InPool {
		u.Tier = pm.Tier
	}
	return u
}

func clampIter(n int) int {
	if n > 2_000_000 {
		return 2_000_000
	}
	return n
}

// simIters picks a default run count: spam runs are long, so fewer of them.
func simIters(n int, spam bool) int {
	if n > 0 {
		return clampIter(n)
	}
	if spam {
		return 5_000
	}
	return 100_000
}

func seedOf(s uint64) uint64 {
	if s == 0 {
		return 1
	}
	return s
}

type chanceOut struct {
	*craft.ChanceResult
	Steps    []string     `json:"steps"`
	Essences []essenceUse `json:"essences,omitempty"`
	Assume   string       `json:"essence_assumptions,omitempty"`
	Meta     meta         `json:"meta"`
}

func (a *app) chance(ctx context.Context, _ *mcp.CallToolRequest, in craftIn) (*mcp.CallToolResult, chanceOut, error) {
	pr, err := a.prepare(ctx, in, "", true)
	if err != nil {
		return nil, chanceOut{}, err
	}
	r, err := pr.pool.Chance(pr.start, pr.steps, in.Targets, clampIter(in.Iterations), seedOf(in.Seed))
	if err != nil {
		return nil, chanceOut{}, err
	}
	es := pr.essences()
	return nil, chanceOut{ChanceResult: r, Steps: keys(pr.steps), Essences: es, Assume: assumptionsFor(es), Meta: pr.meta}, nil
}

func keys(cs []*craft.Currency) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

type simIn struct {
	craftIn
	Spam    string `json:"spam,omitempty" jsonschema:"orb (or essence) to repeat after steps until the targets hit, e.g. chaos or greater_chaos; annul cannot be spammed (it only removes mods)"`
	MaxSpam int    `json:"max_spam,omitempty" jsonschema:"give up after this many spam uses (default 20000)"`
}

type simOut struct {
	*craft.SimResult
	Steps    []string     `json:"steps"`
	Spam     string       `json:"spam,omitempty"`
	Essences []essenceUse `json:"essences,omitempty"`
	Assume   string       `json:"essence_assumptions,omitempty"`
	Meta     meta         `json:"meta"`
}

func (a *app) simulate(ctx context.Context, _ *mcp.CallToolRequest, in simIn) (*mcp.CallToolResult, simOut, error) {
	pr, err := a.prepare(ctx, in.craftIn, in.Spam, false)
	if err != nil {
		return nil, simOut{}, err
	}
	r, err := pr.pool.Simulate(pr.start, pr.steps, pr.spam, in.MaxSpam, in.Targets, simIters(in.Iterations, pr.spam != nil), seedOf(in.Seed))
	if err != nil {
		return nil, simOut{}, err
	}
	es := pr.essences()
	out := simOut{SimResult: r, Steps: keys(pr.steps), Essences: es, Assume: assumptionsFor(es), Meta: pr.meta}
	if pr.spam != nil {
		out.Spam = pr.spam.Key
	}
	return nil, out, nil
}

type costIn struct {
	simIn
	League   string  `json:"league,omitempty" jsonschema:"poe.ninja league id; omit for the current league"`
	BaseCost float64 `json:"base_cost_ex,omitempty" jsonschema:"price of one fresh base in exalted orbs, paid per attempt (default 0)"`
}

type lineOut struct {
	Currency   string  `json:"currency"`
	PerSuccess float64 `json:"count_per_success"`
	UnitEx     float64 `json:"unit_price_ex"`
	TotalEx    float64 `json:"total_ex"`
}

type costOut struct {
	League        string       `json:"league"`
	PricesFetched string       `json:"prices_fetched"`
	Probability   float64      `json:"success_probability_per_attempt"`
	Attempts      float64      `json:"expected_attempts"`
	How           string       `json:"computed_by"`
	Lines         []lineOut    `json:"currency"`
	BaseCostEx    float64      `json:"bases_total_ex,omitempty"`
	TotalEx       float64      `json:"expected_total_ex"`
	TotalDiv      float64      `json:"expected_total_div"`
	TotalChaos    float64      `json:"expected_total_chaos"`
	MissingPrices []string     `json:"missing_prices,omitempty"`
	Essences      []essenceUse `json:"essences,omitempty"`
	Assume        string       `json:"essence_assumptions,omitempty"`
	Meta          meta         `json:"meta"`
}

// priceBook looks prices up in the currency table, then (for essences) in
// the essence table, fetched only when first needed.
type priceBook struct {
	ctx      context.Context
	client   *prices.Client
	currency *prices.Table
	essences *prices.Table
	tried    bool
}

func (b *priceBook) price(c *craft.Currency) (float64, bool) {
	if v, ok := b.currency.Price(c.Name); ok {
		return v, true
	}
	if !c.IsEssence() {
		return 0, false
	}
	if !b.tried {
		b.tried = true
		t, err := b.client.Essences(b.ctx, b.currency.League)
		if err != nil {
			log.Printf("essence prices: %v", err)
		} else {
			b.essences = t
		}
	}
	if b.essences == nil {
		return 0, false
	}
	return b.essences.Price(c.Name)
}

func (a *app) expectedCost(ctx context.Context, _ *mcp.CallToolRequest, in costIn) (*mcp.CallToolResult, costOut, error) {
	pr, err := a.prepare(ctx, in.craftIn, in.Spam, in.Spam == "")
	if err != nil {
		return nil, costOut{}, err
	}
	p, start, steps := pr.pool, pr.start, pr.steps
	t, err := a.prices.Currency(ctx, in.League)
	if err != nil {
		return nil, costOut{}, fmt.Errorf("prices: %w", err)
	}
	if t.ExPerDiv <= 0 {
		return nil, costOut{}, fmt.Errorf("poe.ninja gave no exalted/divine rate for %s", t.League)
	}
	out := costOut{League: t.League, PricesFetched: t.FetchedAt.Format("2006-01-02 15:04"), Essences: pr.essences(), Meta: pr.meta}
	out.Assume = assumptionsFor(out.Essences)
	byKey := map[string]*craft.Currency{}
	for _, c := range steps {
		byKey[c.Key] = c
	}
	var perHit map[string]float64
	if in.Spam == "" {
		r, err := p.Chance(start, steps, in.Targets, clampIter(in.Iterations), seedOf(in.Seed))
		if err != nil {
			return nil, costOut{}, err
		}
		out.Probability, out.Attempts, out.How = r.Probability, r.ExpectedAttempts, r.Method
		if r.Probability == 0 {
			return nil, out, fmt.Errorf("probability is 0, the targets cannot be reached this way")
		}
		// A blocked essence is not consumed and stops the run, so each step
		// is paid only in the attempts where it is really used.
		perHit = r.PerSuccess(steps)
	} else {
		spam := pr.spam
		byKey[spam.Key] = spam
		r, err := p.Simulate(start, steps, spam, in.MaxSpam, in.Targets, simIters(in.Iterations, true), seedOf(in.Seed))
		if err != nil {
			return nil, costOut{}, err
		}
		out.Probability, out.How = r.SuccessRate, "monte_carlo"
		if r.SuccessRate == 0 {
			return nil, out, fmt.Errorf("no simulated run reached the targets within max_spam")
		}
		out.Attempts = 1 / r.SuccessRate
		perHit = r.UsedPerHit
	}
	var ks []string
	for k := range perHit {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	book := &priceBook{ctx: ctx, client: a.prices, currency: t}
	for _, k := range ks {
		c := byKey[k]
		div, ok := book.price(c)
		if !ok {
			out.MissingPrices = append(out.MissingPrices, c.Name)
		}
		l := lineOut{Currency: c.Name, PerSuccess: perHit[k], UnitEx: div * t.ExPerDiv}
		l.TotalEx = l.PerSuccess * l.UnitEx
		out.Lines = append(out.Lines, l)
		out.TotalEx += l.TotalEx
	}
	if in.BaseCost > 0 {
		out.BaseCostEx = in.BaseCost * out.Attempts
		out.TotalEx += out.BaseCostEx
	}
	out.TotalDiv = out.TotalEx / t.ExPerDiv
	out.TotalChaos = out.TotalDiv * t.ChaosPerDiv
	return nil, out, nil
}

// ---- essences --------------------------------------------------------------

type essencesIn struct {
	Base      string   `json:"base" jsonschema:"exact base type name"`
	ILvl      int      `json:"ilvl,omitempty" jsonschema:"item level, only for tier info (default 82)"`
	ExtraTags []string `json:"extra_tags,omitempty" jsonschema:"tags the item has on top of its base, e.g. [marksman]"`
}

type essencesOut struct {
	Base         string       `json:"base"`
	Class        string       `json:"item_class"`
	Usable       []essenceUse `json:"usable"`
	NoEntry      []string     `json:"no_entry_for_class"`
	NotSupported []string     `json:"not_supported_yet,omitempty"`
	Broken       []string     `json:"table_errors,omitempty"`
	EssencesFile string       `json:"essences_file"`
	Assume       string       `json:"essence_assumptions"`
	Meta         meta         `json:"meta"`
}

func (a *app) listEssences(ctx context.Context, _ *mcp.CallToolRequest, in essencesIn) (*mcp.CallToolResult, essencesOut, error) {
	sn, err := a.loadAll(ctx)
	if err != nil {
		return nil, essencesOut{}, err
	}
	s, w, e := sn.store, sn.weights, sn.essences
	b, err := a.base(s, in.Base)
	if err != nil {
		return nil, essencesOut{}, err
	}
	if b, err = withTags(s, b, in.ExtraTags); err != nil {
		return nil, essencesOut{}, err
	}
	ilvl := in.ILvl
	if ilvl <= 0 {
		ilvl = 82
	}
	p := craft.BuildPool(s, w, b, ilvl)
	out := essencesOut{Base: b.Name, Class: b.Class, EssencesFile: data.EssencesPath(), Assume: essenceAssumptions, Meta: sn.meta()}
	for _, c := range craft.NewEssenceCatalog(s).All() {
		if !e.Has(c.Name) {
			out.NotSupported = append(out.NotSupported, c.Name)
			continue
		}
		bound, err := p.BindEssences(s, e, []*craft.Currency{c})
		switch {
		case errors.Is(err, craft.ErrNoEssenceMod):
			out.NoEntry = append(out.NoEntry, c.Name)
		case err != nil:
			out.Broken = append(out.Broken, err.Error())
		default:
			out.Usable = append(out.Usable, essenceUseOf(bound[0]))
		}
	}
	return nil, out, nil
}

// ---- data_info -------------------------------------------------------------

type infoIn struct{}

type infoOut struct {
	Meta         meta     `json:"meta"`
	WeightsFile  string   `json:"weights_file"`
	EssencesFile string   `json:"essences_file"`
	Currencies   []string `json:"currencies"`
	Essences     []string `json:"essences"`
	Methods      []string `json:"methods"`
	Bases        int      `json:"bases"`
	ItemMods     int      `json:"item_mods"`
	Leagues      []string `json:"leagues,omitempty"`
}

func (a *app) info(ctx context.Context, _ *mcp.CallToolRequest, _ infoIn) (*mcp.CallToolResult, infoOut, error) {
	sn, err := a.loadAll(ctx)
	if err != nil {
		return nil, infoOut{}, err
	}
	s := sn.store
	out := infoOut{
		Meta: sn.meta(), WeightsFile: data.WeightsPath(), EssencesFile: data.EssencesPath(),
		Currencies: craft.CurrencyKeys(), Essences: craft.NewEssenceCatalog(s).EssenceKeys(),
		Bases: len(s.Bases), ItemMods: len(s.ItemMods),
	}
	for m := range craft.Methods {
		out.Methods = append(out.Methods, m)
	}
	sort.Strings(out.Methods)
	if ls, err := a.prices.Leagues(ctx); err == nil {
		for _, l := range ls {
			out.Leagues = append(out.Leagues, l.ID)
		}
	}
	return nil, out, nil
}

const instructions = `Path of Exile 2 crafting calculator. Every number comes from this server; do not estimate odds yourself.
Workflow: find_base -> mod_pool (get exact type names, tiers, mod ids) -> chance / simulate / expected_cost.
Targets use the mod "type" from mod_pool plus min_tier (1 = best tier). Mod text and names are English.
PoE2 data has NO real spawn weights: results use estimated weights unless the user's weights.json overrides them. Always tell the user the result is an estimate and show meta.data_version.
Item properties that add mod tags (influence-like, e.g. Marksman in 0.5) go in extra_tags, e.g. ["marksman"].
Orbs: transmute, augment, regal, exalt, chaos (removes one random mod, adds one), alchemy, each with greater_/perfect_ variants (minimum modifier level); annul (Orb of Annulment: removes one random mod from a magic or rare item, rarity unchanged, no greater_/perfect_ variants, cannot be used as spam; use it as a step with targets = the mods to keep).
Essences go in steps by in-game name, key or short form ("Greater Essence of the Body", greater_essence_of_the_body, "greater body", "hysteria"). Lesser/normal/Greater: magic -> rare plus a guaranteed mod (add a transmute step first). Perfect and corrupted (Hysteria etc.): on a rare, remove a random mod and add a guaranteed mod. Call the essences tool to see which essences work on a base and which mod they add.
An essence whose mod group is already on the item is blocked: see essence_blocked_probability and stop_reasons. The essence table is hand-collected; tell the user, and mention essence_assumptions.
Chaos spam and other repeat-until-hit crafts: simulate or expected_cost with spam=chaos.`

func main() {
	log.SetOutput(os.Stderr)
	a := &app{prices: prices.NewClient()}
	go func() { // warm the data cache in the background
		if _, err := a.loadAll(context.Background()); err != nil {
			log.Printf("preload: %v", err)
		}
	}()
	s := mcp.NewServer(&mcp.Implementation{Name: "poe2-craft-mcp", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "data_info",
		Description: "Data version, weights and essences file locations, known orbs, essences and methods, poe.ninja leagues.",
	}, a.info)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "find_base",
		Description: "Find PoE2 item bases by (part of) English name: class, tags, drop level, affix limits.",
	}, a.findBase)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "mod_pool",
		Description: "Prefixes and suffixes that can roll on a base at an item level: type, tiers (1 = best), mod ids, text, weights and share of the prefix/suffix pool.",
	}, a.modPool)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "essences",
		Description: "Essences usable on a base: the mod each adds there (id, text, prefix/suffix, tier if it can also roll randomly), essences with no entry for the item class, and unsupported ones.",
	}, a.listEssences)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "chance",
		Description: "Probability that one run of orbs (method or steps) ends with all target mods, plus expected attempts. Exact when small, Monte Carlo otherwise.",
	}, a.chance)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "simulate",
		Description: "Monte Carlo of a craft strategy: steps, then optionally spam one orb (e.g. chaos) until the targets hit. Returns success rate and orbs used.",
	}, a.simulate)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "expected_cost",
		Description: "Expected orbs and total price (exalted, divine, chaos) to reach the targets, with poe.ninja prices. Use spam for repeat-until-hit crafts.",
	}, a.expectedCost)
	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
