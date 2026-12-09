package craft

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
)

// Rarity of an item.
type Rarity int

// Item rarities.
const (
	Normal Rarity = iota
	Magic
	Rare
)

func (r Rarity) String() string { return [...]string{"normal", "magic", "rare"}[r] }

// ParseRarity reads "normal", "magic" or "rare" ("" = normal).
func ParseRarity(s string) (Rarity, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "normal", "white":
		return Normal, nil
	case "magic", "blue":
		return Magic, nil
	case "rare", "yellow":
		return Rare, nil
	}
	return 0, fmt.Errorf("unknown rarity %q (normal, magic, rare)", s)
}

// Item is a crafting state: rarity plus the affixes on it.
type Item struct {
	Rarity Rarity
	Mods   []*PoolMod
}

func (it Item) clone() Item {
	return Item{Rarity: it.Rarity, Mods: append([]*PoolMod(nil), it.Mods...)}
}

func (it Item) key() string {
	ids := make([]string, len(it.Mods))
	for i, m := range it.Mods {
		ids[i] = m.Mod.ID
	}
	sort.Strings(ids)
	return it.Rarity.String() + "|" + strings.Join(ids, ",")
}

func (it Item) counts() (p, s int) {
	for _, m := range it.Mods {
		if m.Prefix {
			p++
		} else {
			s++
		}
	}
	return
}

// NewItem builds a start item from mod ids, checking it is a legal item.
func (p *Pool) NewItem(r Rarity, modIDs []string) (Item, error) {
	it := Item{Rarity: r}
	for _, id := range modIDs {
		pm, ok := p.ByID[id]
		if !ok {
			return it, fmt.Errorf("mod %q cannot be on %s (use mod ids from mod_pool)", id, p.Base.Name)
		}
		for _, g := range pm.Mod.Groups {
			if it.hasGroup(g) {
				return it, fmt.Errorf("two mods of group %s on one item", g)
			}
		}
		it.Mods = append(it.Mods, pm)
	}
	np, ns := it.counts()
	mp, ms := p.limits(r)
	if np > mp || ns > ms {
		return it, fmt.Errorf("a %s %s holds at most %d prefixes and %d suffixes", r, p.Base.Class, mp, ms)
	}
	return it, nil
}

func (it Item) hasGroup(g string) bool {
	for _, m := range it.Mods {
		for _, h := range m.Mod.Groups {
			if h == g {
				return true
			}
		}
	}
	return false
}

func (p *Pool) limits(r Rarity) (int, int) {
	switch r {
	case Normal:
		return 0, 0
	case Magic:
		return 1, 1
	case Rare:
		return p.MaxP, p.MaxS
	}
	return 0, 0
}

// candidates returns mods that may be added to it (rarity already set to the
// result rarity) with their total weight.
func (p *Pool) candidates(it Item, minLevel int) ([]*PoolMod, float64) {
	np, ns := it.counts()
	mp, ms := p.limits(it.Rarity)
	var out []*PoolMod
	total := 0.0
	for _, pm := range p.All {
		if !pm.Eligible || pm.Weight <= 0 || pm.Mod.Level < minLevel {
			continue
		}
		if pm.Prefix && np >= mp || !pm.Prefix && ns >= ms {
			continue
		}
		conflict := false
		for _, g := range pm.Mod.Groups {
			if it.hasGroup(g) {
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		out = append(out, pm)
		total += pm.Weight
	}
	return out, total
}

var errNoMod = errors.New("no modifier can be added")

// outcome is one possible result with its probability.
type outcome struct {
	p  float64
	it Item
}

// precheck validates rarity and returns the rarity after the orb and how many
// mods it adds.
func precheck(c *Currency, p *Pool, it Item) (Rarity, int, error) {
	n := len(it.Mods)
	mp, ms := p.limits(Rare)
	switch c.kind {
	case kTransmute:
		if it.Rarity != Normal {
			return 0, 0, fmt.Errorf("%s needs a normal item, item is %s", c.Name, it.Rarity)
		}
		return Magic, 1, nil
	case kAugment:
		if it.Rarity != Magic || n >= 2 {
			return 0, 0, fmt.Errorf("%s needs a magic item with fewer than 2 mods", c.Name)
		}
		return Magic, 1, nil
	case kRegal:
		if it.Rarity != Magic {
			return 0, 0, fmt.Errorf("%s needs a magic item, item is %s", c.Name, it.Rarity)
		}
		return Rare, 1, nil
	case kExalt:
		if it.Rarity != Rare || n >= mp+ms {
			return 0, 0, fmt.Errorf("%s needs a rare item with an open affix slot", c.Name)
		}
		return Rare, 1, nil
	case kChaos:
		if it.Rarity != Rare || n == 0 {
			return 0, 0, fmt.Errorf("%s needs a rare item with modifiers", c.Name)
		}
		return Rare, 1, nil
	case kAlchemy:
		if it.Rarity != Normal {
			return 0, 0, fmt.Errorf("%s needs a normal item, item is %s", c.Name, it.Rarity)
		}
		return Rare, 4, nil
	}
	return 0, 0, fmt.Errorf("unsupported currency %s", c.Name)
}

var errTooBig = errors.New("outcome tree too large for exact enumeration")

// applyExact returns every outcome of using c on it, or errTooBig when there
// would be more than budget of them.
func (p *Pool) applyExact(c *Currency, it Item, budget int) ([]outcome, error) {
	r, adds, err := precheck(c, p, it)
	if err != nil {
		return nil, err
	}
	starts := []outcome{{1, it.clone()}}
	if c.kind == kChaos {
		starts = starts[:0]
		for i := range it.Mods {
			n := it.clone()
			n.Mods = append(n.Mods[:i], n.Mods[i+1:]...)
			starts = append(starts, outcome{1 / float64(len(it.Mods)), n})
		}
	}
	for i := range starts {
		starts[i].it.Rarity = r
	}
	cur := starts
	for a := 0; a < adds; a++ {
		var next []outcome
		for _, o := range cur {
			cands, total := p.candidates(o.it, c.MinLevel)
			if total <= 0 {
				if c.kind == kChaos {
					next = append(next, o) // removed a mod, nothing to add back
					continue
				}
				return nil, fmt.Errorf("%s: %w (pool exhausted at item level %d, min mod level %d)", c.Name, errNoMod, p.ILvl, c.MinLevel)
			}
			for _, pm := range cands {
				n := o.it.clone()
				n.Mods = append(n.Mods, pm)
				next = append(next, outcome{o.p * pm.Weight / total, n})
			}
			if len(next) > budget {
				return nil, errTooBig
			}
		}
		cur = next
	}
	return cur, nil
}

// applySample uses c on it once, at random.
func (p *Pool) applySample(c *Currency, it Item, rng *rand.Rand) (Item, error) {
	r, adds, err := precheck(c, p, it)
	if err != nil {
		return it, err
	}
	n := it.clone()
	if c.kind == kChaos {
		i := rng.IntN(len(n.Mods))
		n.Mods = append(n.Mods[:i], n.Mods[i+1:]...)
	}
	n.Rarity = r
	used := make([]bool, len(p.groups))
	for _, m := range n.Mods {
		for _, g := range m.gids {
			used[g] = true
		}
	}
	mp, ms := p.limits(r)
	ok := func(pm *PoolMod, np, ns int) bool {
		if !pm.Eligible || pm.Weight <= 0 || pm.Mod.Level < c.MinLevel {
			return false
		}
		if pm.Prefix && np >= mp || !pm.Prefix && ns >= ms {
			return false
		}
		for _, g := range pm.gids {
			if used[g] {
				return false
			}
		}
		return true
	}
	for a := 0; a < adds; a++ {
		np, ns := n.counts()
		total := 0.0
		for _, pm := range p.All {
			if ok(pm, np, ns) {
				total += pm.Weight
			}
		}
		if total <= 0 {
			if c.kind == kChaos {
				return n, nil
			}
			return n, fmt.Errorf("%s: %w (pool exhausted at item level %d, min mod level %d)", c.Name, errNoMod, p.ILvl, c.MinLevel)
		}
		x := rng.Float64() * total
		var pick *PoolMod
		for _, pm := range p.All {
			if ok(pm, np, ns) {
				pick = pm
				x -= pm.Weight
				if x < 0 {
					break
				}
			}
		}
		n.Mods = append(n.Mods, pick)
		for _, g := range pick.gids {
			used[g] = true
		}
	}
	return n, nil
}

func satisfied(it Item, ts []resolvedTarget) bool {
	for _, t := range ts {
		if !hasAny(it, t) {
			return false
		}
	}
	return true
}

func hasAny(it Item, t resolvedTarget) bool {
	for _, m := range it.Mods {
		if t.ids[m.Mod.ID] {
			return true
		}
	}
	return false
}

// slotCheck rejects targets that cannot fit on the item the steps produce,
// e.g. two prefixes on a magic item.
func (p *Pool) slotCheck(start Item, steps []*Currency, ts []resolvedTarget) error {
	r := start.Rarity
	for _, c := range steps {
		switch c.kind {
		case kTransmute, kAugment:
			r = Magic
		case kRegal, kAlchemy, kExalt, kChaos:
			r = Rare
		}
	}
	mp, ms := p.limits(r)
	np, ns := 0, 0
	for _, t := range ts {
		pre, suf := false, false
		for id := range t.ids {
			if p.ByID[id].Prefix {
				pre = true
			} else {
				suf = true
			}
		}
		if pre && !suf {
			np++
		} else if suf && !pre {
			ns++
		}
	}
	if np > mp || ns > ms {
		return fmt.Errorf("targets need %d prefixes and %d suffixes, but the item ends %s and holds at most %d prefixes and %d suffixes; add regal/exalt steps or drop a target",
			np, ns, r, mp, ms)
	}
	return nil
}

// ChanceResult is the probability that one run of the steps ends with every
// target on the item.
type ChanceResult struct {
	Probability      float64      `json:"probability"`
	ExpectedAttempts float64      `json:"expected_attempts"`
	Method           string       `json:"method"` // exact | monte_carlo
	Iterations       int          `json:"iterations,omitempty"`
	StdErr           float64      `json:"std_err,omitempty"`
	PerTarget        []TargetProb `json:"per_target"`
}

// TargetProb is the chance of one target alone.
type TargetProb struct {
	Target      Target  `json:"target"`
	Probability float64 `json:"probability"`
}

const maxExactStates = 200_000

// Chance computes the probability that applying steps to start yields all
// targets. It is exact when the outcome tree is small, Monte Carlo otherwise.
func (p *Pool) Chance(start Item, steps []*Currency, targets []Target, iterations int, seed uint64) (*ChanceResult, error) {
	if len(steps) == 0 {
		return nil, errors.New("no steps given")
	}
	ts, err := p.resolveTargets(targets)
	if err != nil {
		return nil, err
	}
	if err := p.slotCheck(start, steps, ts); err != nil {
		return nil, err
	}
	dist, exact, err := p.exactDist(start, steps)
	if err != nil {
		return nil, err
	}
	var res *ChanceResult
	if exact {
		res = exactChance(dist, ts)
	} else if res, err = p.monteCarloChance(start, steps, ts, iterations, seed); err != nil {
		return nil, err
	}
	if res.Probability > 0 {
		res.ExpectedAttempts = 1 / res.Probability
	}
	return res, nil
}

// exactDist enumerates every outcome of the steps. ok is false when the
// outcome tree outgrows maxExactStates.
func (p *Pool) exactDist(start Item, steps []*Currency) (dist []outcome, ok bool, err error) {
	dist = []outcome{{1, start.clone()}}
	for _, c := range steps {
		if dist, ok, err = p.exactStep(c, dist); err != nil || !ok {
			return nil, ok, err
		}
	}
	return dist, true, nil
}

// exactStep applies c to every outcome in dist and merges equal items,
// keeping first-seen order so sums are reproducible.
func (p *Pool) exactStep(c *Currency, dist []outcome) ([]outcome, bool, error) {
	index := map[string]int{}
	var out []outcome
	for _, o := range dist {
		outs, err := p.applyExact(c, o.it, maxExactStates)
		if errors.Is(err, errTooBig) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		for _, n := range outs {
			k := n.it.key()
			if i, ok := index[k]; ok {
				out[i].p += o.p * n.p
			} else {
				index[k] = len(out)
				out = append(out, outcome{o.p * n.p, n.it})
			}
		}
		if len(out) > maxExactStates {
			return nil, false, nil
		}
	}
	return out, true, nil
}

func exactChance(dist []outcome, ts []resolvedTarget) *ChanceResult {
	res := &ChanceResult{Method: "exact"}
	per := make([]float64, len(ts))
	for _, o := range dist {
		if satisfied(o.it, ts) {
			res.Probability += o.p
		}
		for i, t := range ts {
			if hasAny(o.it, t) {
				per[i] += o.p
			}
		}
	}
	res.PerTarget = perTarget(ts, per)
	return res
}

func (p *Pool) monteCarloChance(start Item, steps []*Currency, ts []resolvedTarget, iterations int, seed uint64) (*ChanceResult, error) {
	if iterations <= 0 {
		iterations = 200_000
	}
	rng := newRNG(seed)
	per := make([]float64, len(ts))
	hits := 0
	for i := 0; i < iterations; i++ {
		it := start.clone()
		var err error
		for _, c := range steps {
			if it, err = p.applySample(c, it, rng); err != nil {
				return nil, err
			}
		}
		if satisfied(it, ts) {
			hits++
		}
		for j, t := range ts {
			if hasAny(it, t) {
				per[j]++
			}
		}
	}
	n := float64(iterations)
	res := &ChanceResult{Method: "monte_carlo", Iterations: iterations, Probability: float64(hits) / n}
	res.StdErr = math.Sqrt(res.Probability * (1 - res.Probability) / n)
	for j := range per {
		per[j] /= n
	}
	res.PerTarget = perTarget(ts, per)
	return res, nil
}

func perTarget(ts []resolvedTarget, per []float64) []TargetProb {
	out := make([]TargetProb, 0, len(ts))
	for i, t := range ts {
		out = append(out, TargetProb{Target: t.Target, Probability: per[i]})
	}
	return out
}

func newRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
}

// SimResult summarises a Monte Carlo run of a strategy.
type SimResult struct {
	Iterations  int                `json:"iterations"`
	Seed        uint64             `json:"seed"`
	SuccessRate float64            `json:"success_rate"`
	AvgUsed     map[string]float64 `json:"avg_currency_per_run"` // by currency key, over all runs
	UsedPerHit  map[string]float64 `json:"currency_per_success"` // AvgUsed / SuccessRate
	SpamOnHit   *Spread            `json:"spam_uses_on_success,omitempty"`
	Failures    map[string]int     `json:"stop_reasons,omitempty"` // why runs ended without success
}

// Spread describes how many spam uses successful runs needed.
type Spread struct {
	Mean float64 `json:"mean"`
	P50  int     `json:"p50"`
	P90  int     `json:"p90"`
	Max  int     `json:"max"`
}

// Simulate runs steps on start; when spam is set it then repeats spam until
// every target is on the item or maxSpam uses are spent. A run that reaches
// the targets during steps stops early.
func (p *Pool) Simulate(start Item, steps []*Currency, spam *Currency, maxSpam int, targets []Target, iterations int, seed uint64) (*SimResult, error) {
	ts, err := p.resolveTargets(targets)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 && spam == nil {
		return nil, errors.New("no steps and no spam currency given")
	}
	all := append([]*Currency(nil), steps...)
	if spam != nil {
		all = append(all, spam)
	}
	if err := p.slotCheck(start, all, ts); err != nil {
		return nil, err
	}
	if iterations <= 0 {
		iterations = 100_000
	}
	if spam != nil && maxSpam <= 0 {
		maxSpam = 20_000
	}
	rng := newRNG(seed)
	used := map[string]float64{}
	fails := map[string]int{}
	var spamHits []int
	hits := 0
	for i := 0; i < iterations; i++ {
		ok, spamUses, err := p.simulateRun(start, steps, spam, maxSpam, ts, rng, used)
		if err != nil {
			return nil, err
		}
		switch {
		case ok && spam != nil:
			spamHits = append(spamHits, spamUses)
		case !ok && spam != nil:
			fails["spam limit reached"]++
		case !ok:
			fails["steps finished without all targets"]++
		}
		if ok {
			hits++
		}
	}
	return simSummary(iterations, seed, hits, used, fails, spamHits), nil
}

// simulateRun plays one run and adds the orbs it used to used. It reports
// whether the targets were reached and how many spam uses that took (0 when
// the steps alone reached them).
func (p *Pool) simulateRun(start Item, steps []*Currency, spam *Currency, maxSpam int, ts []resolvedTarget, rng *rand.Rand, used map[string]float64) (bool, int, error) {
	it := start.clone()
	ok := satisfied(it, ts)
	var err error
	for _, c := range steps {
		if ok {
			break
		}
		if it, err = p.applySample(c, it, rng); err != nil {
			return false, 0, err
		}
		used[c.Key]++
		ok = satisfied(it, ts)
	}
	if ok || spam == nil {
		return ok, 0, nil
	}
	n := 0
	for ; n < maxSpam && !ok; n++ {
		if it, err = p.applySample(spam, it, rng); err != nil {
			return false, 0, err
		}
		used[spam.Key]++
		ok = satisfied(it, ts)
	}
	return ok, n, nil
}

func simSummary(iterations int, seed uint64, hits int, used map[string]float64, fails map[string]int, spamHits []int) *SimResult {
	n := float64(iterations)
	res := &SimResult{
		Iterations: iterations, Seed: seed, SuccessRate: float64(hits) / n,
		AvgUsed: map[string]float64{}, UsedPerHit: map[string]float64{},
	}
	for k, v := range used {
		res.AvgUsed[k] = v / n
		if hits > 0 {
			res.UsedPerHit[k] = v / float64(hits)
		}
	}
	if len(fails) > 0 {
		res.Failures = fails
	}
	if len(spamHits) > 0 {
		sort.Ints(spamHits)
		sum := 0
		for _, v := range spamHits {
			sum += v
		}
		res.SpamOnHit = &Spread{
			Mean: float64(sum) / float64(len(spamHits)),
			P50:  spamHits[len(spamHits)/2], P90: spamHits[len(spamHits)*9/10], Max: spamHits[len(spamHits)-1],
		}
	}
	return res
}
