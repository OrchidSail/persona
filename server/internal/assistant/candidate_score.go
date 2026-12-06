package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	candidateStatsDays  = 14
	candidateStatsLimit = 2000

	dispatchOnly        = modelbulk.DispatchOnly
	dispatchFirst       = modelbulk.DispatchFirst
	dispatchScore       = modelbulk.DispatchScore
	dispatchQuota       = modelbulk.DispatchQuota
	dispatchUnavailable = modelbulk.DispatchUnavailable
	dispatchKept        = modelbulk.DispatchKept
	dispatchSwitched    = modelbulk.DispatchSwitched
	dispatchOverPace    = modelbulk.DispatchOverPace
)

type candidateStats = modelbulk.CandidateStats
type scoreInput struct {
	Index    int
	Launcher string
	Agent    string
	Model    string
	Usable   bool
	Headroom candidateHeadroom
	Stats    candidateStats
}
type scoreOptions struct {
	CodexFallbackOnly      bool
	PreferReplacementOrder bool
	BalancedFairPool       bool
}
type candidateScore struct {
	Index     int               `json:"index"`
	Launcher  string            `json:"launcher"`
	Model     string            `json:"model,omitempty"`
	Score     *float64          `json:"score,omitempty"`
	Minutes   float64           `json:"minutes,omitempty"`
	FirstPass float64           `json:"first_pass,omitempty"`
	Stats     candidateStats    `json:"stats"`
	Headroom  candidateHeadroom `json:"headroom"`
	Skip      string            `json:"skip,omitempty"`
}
type candidateChoice struct {
	Index  int              `json:"index"`
	Reason string           `json:"reason"`
	Scores []candidateScore `json:"scores"`
}

type candidateStatsKey struct{ Launcher, Model string }

type tierStats struct {
	By    map[candidateStatsKey]candidateStats
	Prior candidateStats
}

func tierStatsOf(samples []db.ModelRoutingSample) tierStats {
	out := tierStats{By: map[candidateStatsKey]candidateStats{}}
	minutes := map[candidateStatsKey][]float64{}
	passed := map[candidateStatsKey]int{}
	var all []float64
	allPassed := 0
	for _, s := range samples {
		if s.ActualMinutes <= 0 {
			continue
		}
		k := candidateStatsKey{s.Launcher, s.Model}
		m := float64(s.ActualMinutes)
		minutes[k] = append(minutes[k], m)
		all = append(all, m)
		if s.FirstPass {
			passed[k]++
			allPassed++
		}
	}
	for k, ms := range minutes {
		out.By[k] = candidateStats{N: len(ms), MinutesP50: modelbulk.Median(ms), FirstPass: float64(passed[k]) / float64(len(ms))}
	}
	if len(all) > 0 {
		out.Prior = candidateStats{N: len(all), MinutesP50: modelbulk.Median(all), FirstPass: float64(allPassed) / float64(len(all))}
	}
	return out
}

func roundScore(v float64) float64             { return modelbulk.RoundScore(v) }
func shortagePenalty(n int, t float64) float64 { return modelbulk.ShortagePenalty(n, t) }

func scoreCandidates(in []scoreInput, prior candidateStats, policy string) candidateChoice {
	return scoreCandidatesWithOptions(in, prior, policy, scoreOptions{})
}

func scoreCandidatesWithOptions(in []scoreInput, prior candidateStats, policy string, opts scoreOptions) candidateChoice {
	wireIn := make([]modelbulk.ScoreInput, len(in))
	for i, c := range in {
		wireIn[i] = modelbulk.ScoreInput{
			Index: c.Index, Launcher: c.Launcher, Agent: c.Agent, Model: c.Model, Usable: c.Usable,
			Headroom: toBulkHeadroom(c.Headroom), Stats: c.Stats,
		}
	}
	res := modelbulk.ScoreCandidatesWithOptions(wireIn, prior, policy, modelbulk.NewScoreOptions(
		opts.CodexFallbackOnly, opts.PreferReplacementOrder, opts.BalancedFairPool, isCodexReplacement, replacementPriority,
	))
	scores := make([]candidateScore, len(res.Scores))
	for i, s := range res.Scores {
		scores[i] = candidateScore{
			Index: s.Index, Launcher: s.Launcher, Model: s.Model, Score: s.Score,
			Minutes: s.Minutes, FirstPass: s.FirstPass, Stats: s.Stats,
			Headroom: fromBulkHeadroom(s.Headroom), Skip: s.Skip,
		}
	}
	return candidateChoice{Index: res.Index, Reason: res.Reason, Scores: scores}
}

type candidateStatsStore interface {
	ModelRoutingSamples(ctx context.Context, tier string, since, now time.Time, limit int) ([]db.ModelRoutingSample, error)
}

var _ candidateStatsStore = (*db.DB)(nil)

func (s *Service) candidateTierStats(ctx context.Context, tier string, now time.Time) tierStats {
	store, ok := s.store().(candidateStatsStore)
	if !ok || tier == "" {
		return tierStats{}
	}
	samples, err := store.ModelRoutingSamples(ctx, tier, now.AddDate(0, 0, -candidateStatsDays), now, candidateStatsLimit)
	if err != nil {
		s.logf("candidate stats %s: %v", tier, err)
		return tierStats{}
	}
	return tierStatsOf(samples)
}

func (s *Service) scoreTier(ctx context.Context, in tierRankInput) candidateChoice {
	now := time.Now()
	accounts := s.usageAccounts(ctx)
	stats := s.candidateTierStats(ctx, in.Tier, now)
	inputs := make([]scoreInput, len(in.List))
	for i, c := range in.List {
		var check tierCandidateCheck
		if i < len(in.Checks) {
			check = in.Checks[i]
		}
		inputs[i] = scoreInput{
			Index: i, Launcher: c.Launcher, Agent: check.agent, Model: c.Model, Usable: check.Available,
			Headroom: s.dispatchHeadroom(ctx, c, check.quotaScope, accounts, in.Machine, now, in.Policy),
			Stats:    stats.By[candidateStatsKey{c.Launcher, c.Model}],
		}
	}
	opts := scoreOptions{
		CodexFallbackOnly:      !in.Balanced && !isRunbookOpsTier(in.Tier, in.Description),
		PreferReplacementOrder: !in.Balanced,
		BalancedFairPool:       in.Balanced,
	}
	return scoreCandidatesWithOptions(inputs, stats.Prior, in.Policy, opts)
}
