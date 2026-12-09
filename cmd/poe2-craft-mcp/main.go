// Command poe2-craft-mcp is a stdio MCP server that computes Path of Exile 2
// crafting odds and costs. Claude only translates the request into
// parameters; all numbers come from this program.
package main

import (
	"context"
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
	mu      sync.Mutex
	store   *data.Store
	weights *data.Weights
	prices  *prices.Client
}

func (a *app) load(ctx context.Context) (*data.Store, *data.Weights, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil || time.Since(a.store.FetchedAt) > 24*time.Hour {
		s, err := data.Load(ctx)
		if err != nil {
			if a.store == nil {
				return nil, nil, err
			}
		} else {
			a.store = s
		}
	}
	// Re-read weights every call so edits to weights.json apply at once.
	w, err := data.LoadWeights(data.WeightsPath())
	if err != nil {
		return nil, nil, err
	}
	a.weights = w
	return a.store, a.weights, nil
}

// meta is attached to every answer so the numbers can be judged.
type meta struct {
	Game        string `json:"game"`
	DataVersion string `json:"data_version"`
	DataFetched string `json:"data_fetched"`
	Weights     string `json:"weights"`
}

func (a *app) meta() meta {
	w := "ESTIMATED: PoE2 game data has no real spawn weights; weights come from level brackets (higher tier = rarer)"
	if a.weights.Loaded {
		w = fmt.Sprintf("estimated, with %d mod overrides and %d type multipliers from %s",
			len(a.weights.Mods), len(a.weights.TypeMultipliers), a.weights.Path)
	}
	return meta{
		Game: a.store.Game, DataVersion: a.store.Version,
		DataFetched: a.store.FetchedAt.Format("2006-01-02 15:04"), Weights: w,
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
	s, w, err := a.load(ctx)
	if err != nil {
		return nil, findBaseOut{}, err
	}
	bs := s.FindBases(in.Name)
	if len(bs) == 0 {
		return nil, findBaseOut{}, fmt.Errorf("no PoE2 base matches %q (names are in English)", in.Name)
	}
	out := findBaseOut{Meta: a.meta()}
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
	s, w, err := a.load(ctx)
	if err != nil {
		return nil, modPoolOut{}, err
	}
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
	out := modPoolOut{Base: b.Name, ILvl: in.ILvl, Meta: a.meta()}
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
	Steps       []string       `json:"steps,omitempty" jsonschema:"orbs in order instead of method, e.g. [transmute, augment, regal, exalt]; Greater/Perfect as greater_exalt, perfect_chaos"`
	StartRarity string         `json:"start_rarity,omitempty" jsonschema:"normal (default), magic or rare"`
	StartMods   []string       `json:"start_mods,omitempty" jsonschema:"mod ids already on the item, from mod_pool"`
	Iterations  int            `json:"iterations,omitempty" jsonschema:"Monte Carlo runs when needed (default 200000, max 2000000)"`
	Seed        uint64         `json:"seed,omitempty" jsonschema:"random seed (default 1), for repeatable results"`
	ExtraTags   []string       `json:"extra_tags,omitempty" jsonschema:"tags the item has on top of its base, from properties like influences, e.g. [marksman]"`
}

func (a *app) prepare(ctx context.Context, in craftIn, needSteps bool) (*craft.Pool, craft.Item, []*craft.Currency, error) {
	s, w, err := a.load(ctx)
	if err != nil {
		return nil, craft.Item{}, nil, err
	}
	b, err := a.base(s, in.Base)
	if err != nil {
		return nil, craft.Item{}, nil, err
	}
	if b, err = withTags(s, b, in.ExtraTags); err != nil {
		return nil, craft.Item{}, nil, err
	}
	if in.ILvl <= 0 {
		return nil, craft.Item{}, nil, fmt.Errorf("ilvl must be 1 or more")
	}
	if len(in.Targets) == 0 {
		return nil, craft.Item{}, nil, fmt.Errorf("targets is empty: give at least one {type, min_tier}")
	}
	p := craft.BuildPool(s, w, b, in.ILvl)
	r, err := craft.ParseRarity(in.StartRarity)
	if err != nil {
		return nil, craft.Item{}, nil, err
	}
	start, err := p.NewItem(r, in.StartMods)
	if err != nil {
		return nil, craft.Item{}, nil, err
	}
	var steps []*craft.Currency
	if needSteps || in.Method != "" || len(in.Steps) > 0 {
		steps, err = craft.ExpandSteps(in.Method, in.Steps)
		if err != nil {
			return nil, craft.Item{}, nil, err
		}
	}
	return p, start, steps, nil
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
	Steps []string `json:"steps"`
	Meta  meta     `json:"meta"`
}

func (a *app) chance(ctx context.Context, _ *mcp.CallToolRequest, in craftIn) (*mcp.CallToolResult, chanceOut, error) {
	p, start, steps, err := a.prepare(ctx, in, true)
	if err != nil {
		return nil, chanceOut{}, err
	}
	r, err := p.Chance(start, steps, in.Targets, clampIter(in.Iterations), seedOf(in.Seed))
	if err != nil {
		return nil, chanceOut{}, err
	}
	return nil, chanceOut{ChanceResult: r, Steps: keys(steps), Meta: a.meta()}, nil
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
	Spam    string `json:"spam,omitempty" jsonschema:"orb to repeat after steps until the targets hit, e.g. chaos or greater_chaos"`
	MaxSpam int    `json:"max_spam,omitempty" jsonschema:"give up after this many spam uses (default 20000)"`
}

type simOut struct {
	*craft.SimResult
	Steps []string `json:"steps"`
	Spam  string   `json:"spam,omitempty"`
	Meta  meta     `json:"meta"`
}

func (a *app) simulate(ctx context.Context, _ *mcp.CallToolRequest, in simIn) (*mcp.CallToolResult, simOut, error) {
	p, start, steps, err := a.prepare(ctx, in.craftIn, false)
	if err != nil {
		return nil, simOut{}, err
	}
	var spam *craft.Currency
	if in.Spam != "" {
		if spam, err = craft.LookupCurrency(in.Spam); err != nil {
			return nil, simOut{}, err
		}
	}
	r, err := p.Simulate(start, steps, spam, in.MaxSpam, in.Targets, simIters(in.Iterations, spam != nil), seedOf(in.Seed))
	if err != nil {
		return nil, simOut{}, err
	}
	out := simOut{SimResult: r, Steps: keys(steps), Meta: a.meta()}
	if spam != nil {
		out.Spam = spam.Key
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
	League        string    `json:"league"`
	PricesFetched string    `json:"prices_fetched"`
	Probability   float64   `json:"success_probability_per_attempt"`
	Attempts      float64   `json:"expected_attempts"`
	How           string    `json:"computed_by"`
	Lines         []lineOut `json:"currency"`
	BaseCostEx    float64   `json:"bases_total_ex,omitempty"`
	TotalEx       float64   `json:"expected_total_ex"`
	TotalDiv      float64   `json:"expected_total_div"`
	TotalChaos    float64   `json:"expected_total_chaos"`
	MissingPrices []string  `json:"missing_prices,omitempty"`
	Meta          meta      `json:"meta"`
}

func (a *app) expectedCost(ctx context.Context, _ *mcp.CallToolRequest, in costIn) (*mcp.CallToolResult, costOut, error) {
	p, start, steps, err := a.prepare(ctx, in.craftIn, in.Spam == "")
	if err != nil {
		return nil, costOut{}, err
	}
	t, err := a.prices.Currency(ctx, in.League)
	if err != nil {
		return nil, costOut{}, fmt.Errorf("prices: %w", err)
	}
	if t.ExPerDiv <= 0 {
		return nil, costOut{}, fmt.Errorf("poe.ninja gave no exalted/divine rate for %s", t.League)
	}
	out := costOut{League: t.League, PricesFetched: t.FetchedAt.Format("2006-01-02 15:04"), Meta: a.meta()}
	perHit := map[string]float64{}
	if in.Spam == "" {
		r, err := p.Chance(start, steps, in.Targets, clampIter(in.Iterations), seedOf(in.Seed))
		if err != nil {
			return nil, costOut{}, err
		}
		out.Probability, out.Attempts, out.How = r.Probability, r.ExpectedAttempts, r.Method
		if r.Probability == 0 {
			return nil, out, fmt.Errorf("probability is 0, the targets cannot be reached this way")
		}
		for _, c := range steps {
			perHit[c.Key] += r.ExpectedAttempts
		}
	} else {
		spam, err := craft.LookupCurrency(in.Spam)
		if err != nil {
			return nil, costOut{}, err
		}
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
	for _, k := range ks {
		c, _ := craft.LookupCurrency(k)
		div, ok := t.Price(c.Name)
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

// ---- data_info -------------------------------------------------------------

type infoIn struct{}

type infoOut struct {
	Meta        meta     `json:"meta"`
	WeightsFile string   `json:"weights_file"`
	Currencies  []string `json:"currencies"`
	Methods     []string `json:"methods"`
	Bases       int      `json:"bases"`
	ItemMods    int      `json:"item_mods"`
	Leagues     []string `json:"leagues,omitempty"`
}

func (a *app) info(ctx context.Context, _ *mcp.CallToolRequest, _ infoIn) (*mcp.CallToolResult, infoOut, error) {
	s, _, err := a.load(ctx)
	if err != nil {
		return nil, infoOut{}, err
	}
	out := infoOut{
		Meta: a.meta(), WeightsFile: data.WeightsPath(), Currencies: craft.CurrencyKeys(),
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
Orbs: transmute, augment, regal, exalt, chaos (removes one random mod, adds one), alchemy, each with greater_/perfect_ variants (minimum modifier level).
Chaos spam and other repeat-until-hit crafts: simulate or expected_cost with spam=chaos.`

func main() {
	log.SetOutput(os.Stderr)
	a := &app{prices: prices.NewClient()}
	go func() { // warm the data cache in the background
		if _, _, err := a.load(context.Background()); err != nil {
			log.Printf("preload: %v", err)
		}
	}()
	s := mcp.NewServer(&mcp.Implementation{Name: "poe2-craft-mcp", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "data_info",
		Description: "Data version, weights file location, known orbs and methods, poe.ninja leagues.",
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
