package evalcore

import (
	"math"
	"sort"
)

const wilsonZ95 = 1.959963984540054

// CI is a two-sided 95% Wilson score confidence interval over [0, 1].
type CI struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

// WilsonCI returns the 95% Wilson score confidence interval for successes out
// of total trials, or nil when total <= 0.
func WilsonCI(successes, total int) *CI {
	if total <= 0 {
		return nil
	}
	if successes < 0 {
		successes = 0
	} else if successes > total {
		successes = total
	}
	n := float64(total)
	p := float64(successes) / n
	z2 := wilsonZ95 * wilsonZ95
	denom := 1.0 + z2/n
	center := (p + z2/(2.0*n)) / denom
	half := wilsonZ95 * math.Sqrt(p*(1.0-p)/n+z2/(4.0*n*n)) / denom
	return &CI{
		Low:  math.Max(0, center-half),
		High: math.Min(1, center+half),
	}
}

func logComb(n, r int) float64 {
	if r < 0 || r > n {
		return math.Inf(-1)
	}
	if r == 0 || r == n {
		return 0
	}
	ln, _ := math.Lgamma(float64(n + 1))
	lr, _ := math.Lgamma(float64(r + 1))
	lnr, _ := math.Lgamma(float64(n - r + 1))
	return ln - lr - lnr
}

type scenarioTally struct {
	success int
	total   int
}

// populateMultiTrial computes pass@1, pass^k, and pass@k estimators grouped by
// scenario ID. PassAt1CI uses the pooled trial Wilson CI across all runs
// (exact when every scenario has k runs). PassAllKCI and PassAtKCI use the
// scenario-level Wilson CI over eligible scenarios (exact binary counts when
// each scenario has n_i == k runs, rounded effective counts when n_i > k).
func populateMultiTrial(m *Metrics, rs []Result, totalSuccesses int) {
	if len(rs) == 0 {
		return
	}
	order, groups, maxK := tallyTrials(rs)
	m.Scenarios = len(order)
	m.RunsPerScenario = maxK

	var passAt1Sum, sumAll, sumAt float64
	eligible := 0
	for _, id := range order {
		g := groups[id]
		passAt1Sum += float64(g.success) / float64(g.total)
		if g.total < maxK {
			continue
		}
		eligible++
		denomLog := logComb(g.total, maxK)
		if g.success >= maxK {
			sumAll += math.Exp(logComb(g.success, maxK) - denomLog)
		}
		failCount := g.total - g.success
		if failCount < maxK {
			sumAt += 1.0
		} else {
			sumAt += 1.0 - math.Exp(logComb(failCount, maxK)-denomLog)
		}
	}
	passAt1 := passAt1Sum / float64(len(order))
	m.PassAt1 = &passAt1
	m.PassAt1CI = WilsonCI(totalSuccesses, len(rs))
	if eligible > 0 {
		passAllK := sumAll / float64(eligible)
		passAtK := sumAt / float64(eligible)
		m.PassAllK = &passAllK
		m.PassAtK = &passAtK
		m.PassAllKCI = WilsonCI(int(math.Round(sumAll)), eligible)
		m.PassAtKCI = WilsonCI(int(math.Round(sumAt)), eligible)
	}
}

// McNemarExact returns the exact two-sided binomial p-value on discordant pairs
// b (A passed, B failed) and c (A failed, B passed).
func McNemarExact(b, c int) float64 {
	if b < 0 {
		b = 0
	}
	if c < 0 {
		c = 0
	}
	n := b + c
	if n == 0 || b == c {
		return 1.0
	}
	m := min(b, c)
	logHalfPow := -float64(n) * math.Ln2
	var tail float64
	for i := 0; i <= m; i++ {
		tail += math.Exp(logComb(n, i) + logHalfPow)
	}
	p := 2.0 * tail
	if p > 1.0 {
		return 1.0
	}
	return p
}

// CategoryComparison holds paired comparison statistics for one category or
// the full eval set.
type CategoryComparison struct {
	Matched    int     `json:"matched"`
	UnmatchedA int     `json:"unmatched_a,omitempty"`
	UnmatchedB int     `json:"unmatched_b,omitempty"`
	BothPass   int     `json:"both_pass"`
	AOnlyPass  int     `json:"a_only_pass"`
	BOnlyPass  int     `json:"b_only_pass"`
	BothFail   int     `json:"both_fail"`
	RateA      float64 `json:"rate_a"`
	RateB      float64 `json:"rate_b"`
	RateACI    *CI     `json:"rate_a_ci,omitempty"`
	RateBCI    *CI     `json:"rate_b_ci,omitempty"`
	Delta      float64 `json:"delta"`
	McNemarP   float64 `json:"mcnemar_p"`
}

// Comparison holds overall and per-category paired comparisons between runs A
// and B.
type Comparison struct {
	CategoryComparison
	Categories map[string]CategoryComparison `json:"categories"`
}

func finalizeComparison(cc CategoryComparison) CategoryComparison {
	if cc.Matched == 0 {
		cc.McNemarP = 1.0
		return cc
	}
	passA := cc.BothPass + cc.AOnlyPass
	passB := cc.BothPass + cc.BOnlyPass
	cc.RateA = float64(passA) / float64(cc.Matched)
	cc.RateB = float64(passB) / float64(cc.Matched)
	cc.RateACI = WilsonCI(passA, cc.Matched)
	cc.RateBCI = WilsonCI(passB, cc.Matched)
	cc.Delta = cc.RateB - cc.RateA
	cc.McNemarP = McNemarExact(cc.AOnlyPass, cc.BOnlyPass)
	return cc
}

func tallyTrials(rs []Result) ([]string, map[string]*scenarioTally, int) {
	var order []string
	groups := make(map[string]*scenarioTally)
	maxK := 0
	for _, r := range rs {
		g, ok := groups[r.ID]
		if !ok {
			g = &scenarioTally{}
			groups[r.ID] = g
			order = append(order, r.ID)
		}
		g.total++
		if r.Success {
			g.success++
		}
		if g.total > maxK {
			maxK = g.total
		}
	}
	return order, groups, maxK
}

// Compare pairs results from runs A and B by (ID, trialIndex) and computes
// discordant counts, per-category deltas, Wilson CIs, and McNemar exact p.
func Compare(a, b []Result) Comparison {
	groupA := make(map[string][]Result)
	groupB := make(map[string][]Result)
	seenIDs := make(map[string]bool)
	var ids []string
	for _, r := range a {
		groupA[r.ID] = append(groupA[r.ID], r)
		if !seenIDs[r.ID] {
			seenIDs[r.ID] = true
			ids = append(ids, r.ID)
		}
	}
	for _, r := range b {
		groupB[r.ID] = append(groupB[r.ID], r)
		if !seenIDs[r.ID] {
			seenIDs[r.ID] = true
			ids = append(ids, r.ID)
		}
	}
	sort.Strings(ids)

	var total CategoryComparison
	cats := make(map[string]CategoryComparison)

	for _, id := range ids {
		listA := groupA[id]
		listB := groupB[id]
		paired := min(len(listA), len(listB))
		for i := 0; i < paired; i++ {
			ra, rb := listA[i], listB[i]
			recordPair(&total, cats, ra, rb)
		}
		for i := paired; i < len(listA); i++ {
			cat := listA[i].Category
			total.UnmatchedA++
			cc := cats[cat]
			cc.UnmatchedA++
			cats[cat] = cc
		}
		for i := paired; i < len(listB); i++ {
			cat := listB[i].Category
			total.UnmatchedB++
			cc := cats[cat]
			cc.UnmatchedB++
			cats[cat] = cc
		}
	}

	out := Comparison{
		CategoryComparison: finalizeComparison(total),
		Categories:         make(map[string]CategoryComparison, len(cats)),
	}
	for cat, cc := range cats {
		out.Categories[cat] = finalizeComparison(cc)
	}
	return out
}

func recordPair(total *CategoryComparison, cats map[string]CategoryComparison, ra, rb Result) {
	cat := ra.Category
	if cat == "" {
		cat = rb.Category
	}
	cc := cats[cat]
	total.Matched++
	cc.Matched++
	switch {
	case ra.Success && rb.Success:
		total.BothPass++
		cc.BothPass++
	case ra.Success && !rb.Success:
		total.AOnlyPass++
		cc.AOnlyPass++
	case !ra.Success && rb.Success:
		total.BOnlyPass++
		cc.BOnlyPass++
	default:
		total.BothFail++
		cc.BothFail++
	}
	cats[cat] = cc
}
