package modelbulk

import (
	"math"
	"sort"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	scoreBeta         = 1.0
	scoreKappa        = 0.5
	scoreMu           = 30.0
	scorePriorWeight  = 5.0
	scorePriorMinutes = 30.0
	scorePriorPass    = 0.5
	scoreTie          = 1.0

	DispatchOnly        = "only"
	DispatchFirst       = "first"
	DispatchScore       = "score"
	DispatchQuota       = "quota"
	DispatchUnavailable = "unavailable"
	DispatchKept        = "kept"
	DispatchSwitched    = "switched"
	DispatchOverPace    = "over_pace"
)

// CandidateHeadroom is a candidate's pace-based quota headroom.
type CandidateHeadroom = assistantwire.ModelCandidateHeadroom

// CandidateStats is one (tier, launcher, model)'s measured efficiency.
type CandidateStats = assistantwire.ModelCandidateStats

// ScoreInput is one candidate as the chooser sees it, in the tier's order.
type ScoreInput = assistantwire.ModelScoreInput

// ScoreOptions controls family priority and balanced pacing pool rules.
// Fields are unexported; configure via NewScoreOptions.
type ScoreOptions struct {
	codexFallbackOnly      bool
	preferReplacementOrder bool
	balancedFairPool       bool
	isCodex                func(launcher, agent string) bool
	replacementPriority    func(launcher, agent string) int
}

// NewScoreOptions builds a ScoreOptions value for ScoreCandidatesWithOptions.
func NewScoreOptions(
	codexFallbackOnly, preferReplacementOrder, balancedFairPool bool,
	isCodex func(launcher, agent string) bool,
	replacementPriority func(launcher, agent string) int,
) ScoreOptions {
	return ScoreOptions{
		codexFallbackOnly:      codexFallbackOnly,
		preferReplacementOrder: preferReplacementOrder,
		balancedFairPool:       balancedFairPool,
		isCodex:                isCodex,
		replacementPriority:    replacementPriority,
	}
}

// CandidateScore is one candidate's line in the dispatch detail.
type CandidateScore = assistantwire.ModelCandidateScore

// CandidateChoice is the chooser's answer.
type CandidateChoice = assistantwire.ModelCandidateChoice

// Median returns the middle value of v (mean of two middle values for even length); 0 for empty.
func Median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// ShortagePenalty computes the sample-shortage uncertainty penalty for candidate scoring.
func ShortagePenalty(n int, t float64) float64 {
	if n <= 0 {
		return 0
	}
	return scoreKappa * t / math.Sqrt(float64(n)+1)
}

func shortagePenalty(n int, t float64) float64 { return ShortagePenalty(n, t) }

func shrink(n int, observed, prior float64) float64 {
	return (float64(n)*observed + scorePriorWeight*prior) / (float64(n) + scorePriorWeight)
}

// RoundScore rounds a candidate score or metric to 2 decimal places.
func RoundScore(v float64) float64 { return math.Round(v*100) / 100 }
func roundScore(v float64) float64 { return RoundScore(v) }

// ScoreCandidates chooses among in under policy with default options. Pure.
func ScoreCandidates(in []ScoreInput, prior CandidateStats, policy string) CandidateChoice {
	return ScoreCandidatesWithOptions(in, prior, policy, ScoreOptions{})
}

// ScoreCandidatesWithOptions chooses among in under policy and opts. Pure.
// When opts.BalancedFairPool is true:
//   - CodexFallbackOnly and PreferReplacementOrder are bypassed so all families compete fairly by headroom;
//   - Windowless pay-as-you-go candidates (!Headroom.Known) receive BalancedUnknownHeadroomPenalty so healthy
//     windowed subscriptions win while they have headroom > 0, and windowless APIs automatically absorb overflow.
func ScoreCandidatesWithOptions(in []ScoreInput, prior CandidateStats, policy string, opts ScoreOptions) CandidateChoice {
	tPrior, fpPrior := scorePriorMinutes, scorePriorPass
	if prior.N > 0 {
		tPrior, fpPrior = prior.MinutesP50, prior.FirstPass
	}
	if opts.balancedFairPool {
		opts.codexFallbackOnly = false
		opts.preferReplacementOrder = false
	}
	out := CandidateChoice{Index: -1, Scores: make([]CandidateScore, len(in))}
	firstUsable := -1
	var usable []int
	var eligible []int
	for i, c := range in {
		line := CandidateScore{Index: c.Index, Launcher: c.Launcher, Model: c.Model, Stats: c.Stats, Headroom: c.Headroom}
		switch {
		case !c.Usable:
			line.Skip = DispatchUnavailable
		default:
			if firstUsable < 0 {
				firstUsable = i
			}
			usable = append(usable, i)
			if c.Headroom.Known && c.Headroom.H <= 0 {
				line.Skip = DispatchQuota
				break
			}
			t := shrink(c.Stats.N, c.Stats.MinutesP50, tPrior)
			fp := shrink(c.Stats.N, c.Stats.FirstPass, fpPrior)
			score := t*(1+scoreBeta*(1-fp)) + shortagePenalty(c.Stats.N, t)
			if c.Headroom.Known {
				score += scoreMu / (1 + 10*c.Headroom.H)
			} else if opts.balancedFairPool {
				// Neutral fallback weight prevents windowless pay-as-you-go APIs from creating a traffic blackhole.
				score += BalancedUnknownHeadroomPenalty
			}
			score = math.Round(score*100) / 100
			line.Score, line.Minutes, line.FirstPass = &score, roundScore(t), roundScore(fp)
			eligible = append(eligible, i)
		}
		out.Scores[i] = line
	}
	if firstUsable < 0 {
		out.Reason = DispatchUnavailable
		return out
	}
	if len(eligible) == 0 {
		chosen := firstUsable
		if policy != assistantwire.CandidatePolicyOrdered && (opts.codexFallbackOnly || opts.preferReplacementOrder) {
			pool := filterScorePool(in, usable, opts)
			if len(pool) > 0 {
				chosen = pool[0]
			}
		}
		out.Index, out.Reason = in[chosen].Index, DispatchOverPace
		return out
	}
	if policy == assistantwire.CandidatePolicyOrdered {
		chosen := eligible[0]
		out.Index = in[chosen].Index
		out.Reason = choiceReason(out.Scores, chosen, eligible[0])
		return out
	}
	pool := filterScorePool(in, eligible, opts)
	least := math.Inf(1)
	for _, i := range pool {
		least = math.Min(least, *out.Scores[i].Score)
	}
	chosen := pool[0]
	for _, i := range pool {
		if *out.Scores[i].Score-least < scoreTie {
			chosen = i
			break
		}
	}
	out.Index = in[chosen].Index
	out.Reason = choiceReason(out.Scores, chosen, eligible[0])
	return out
}

func filterScorePool(in []ScoreInput, pool []int, opts ScoreOptions) []int {
	if len(pool) <= 1 {
		return pool
	}
	if opts.codexFallbackOnly && opts.isCodex != nil {
		var nonCodex []int
		for _, i := range pool {
			if !opts.isCodex(in[i].Launcher, in[i].Agent) {
				nonCodex = append(nonCodex, i)
			}
		}
		if len(nonCodex) > 0 {
			pool = nonCodex
		}
	}
	if opts.preferReplacementOrder && opts.replacementPriority != nil && len(pool) > 1 {
		best := opts.replacementPriority(in[pool[0]].Launcher, in[pool[0]].Agent)
		for _, i := range pool[1:] {
			if p := opts.replacementPriority(in[i].Launcher, in[i].Agent); p < best {
				best = p
			}
		}
		var top []int
		for _, i := range pool {
			if opts.replacementPriority(in[i].Launcher, in[i].Agent) == best {
				top = append(top, i)
			}
		}
		if len(top) > 0 {
			pool = top
		}
	}
	return pool
}

func choiceReason(lines []CandidateScore, chosen, firstEligible int) string {
	if chosen == 0 {
		return DispatchFirst
	}
	if chosen != firstEligible {
		return DispatchScore
	}
	reason := DispatchUnavailable
	for _, l := range lines[:chosen] {
		if l.Skip == DispatchQuota {
			reason = DispatchQuota
		}
	}
	return reason
}
