package assistant

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/proto"
)

// Pace-based quota headroom of a tier's candidate (docs/assistant/model-profiles.md "Choosing a candidate",
// docs/server/usage-windows.md "UI (web)" pace). The web's pace (web/src/lib/usage-pace.ts) compares a window's use
// with an even spread: expected = elapsed / window length. Dispatch uses the same elapsed share with two additions:
//
//   - a start share, so a window that has just reset lets some work start instead of none (5 h: one hour's share,
//     0.2; 7 d: one day's share, 1/7);
//   - a reserve kept for the owner's own conversations (5 h: 15 %, 7 d: 10 %).
//
// Per account and window: headroom (percentage points) = max(elapsed share, start share) × (1 − reserve) × 100 − used.
// An account's headroom is the smallest of its windows that apply to the candidate's model, floored at zero; the
// candidate's headroom H is the sum over the deduplicated accounts of its launcher's usage provider, in units of one
// account-window (0.17 = 17 points). What was not used earlier stays available later, because the elapsed share only
// grows. A stale reading, or none at all, is unknown, never full and never empty.

type candidateHeadroom struct {
	Known      bool       `json:"known"`
	H          float64    `json:"h"`
	Percent    float64    `json:"percent"`
	Stale      bool       `json:"stale"`
	Accounts   int        `json:"accounts,omitempty"`
	RecoversAt *time.Time `json:"recovers_at,omitempty"`
}

func fromBulkHeadroom(h modelbulk.CandidateHeadroom) candidateHeadroom {
	out := candidateHeadroom{Known: h.Known, H: h.H, Percent: h.Percent, Stale: h.Stale, Accounts: h.Accounts}
	if !h.RecoversAt.IsZero() {
		t := h.RecoversAt
		out.RecoversAt = &t
	}
	return out
}

func toBulkHeadroom(h candidateHeadroom) modelbulk.CandidateHeadroom {
	out := modelbulk.CandidateHeadroom{Known: h.Known, H: h.H, Percent: h.Percent, Stale: h.Stale, Accounts: h.Accounts}
	if h.RecoversAt != nil {
		out.RecoversAt = *h.RecoversAt
	}
	return out
}

var (
	noReadingHeadroom = modelbulk.NoReadingHeadroom
	paceShort         = modelbulk.PaceShort
	paceLong          = modelbulk.PaceLong
)

func paceFor(minutes int) modelbulk.PaceWindow { return modelbulk.PaceFor(minutes) }

func usageWindowMinutes(w proto.UsageWindow) int { return modelbulk.UsageWindowMinutes(w) }
func windowHeadroom(w proto.UsageWindow, now time.Time) (float64, time.Time, bool) {
	return modelbulk.WindowHeadroomFor(w, now, candidatePolicyPace)
}
func windowHeadroomFor(w proto.UsageWindow, now time.Time, policy string) (float64, time.Time, bool) {
	return modelbulk.WindowHeadroomFor(w, now, policy)
}
func windowForModel(w proto.UsageWindow, model string) bool { return modelbulk.WindowForModel(w, model) }
func canonicalHeadroomProvider(p string) string             { return modelbulk.CanonicalHeadroomProvider(p) }
func accountStale(a proto.UsageAccount, now time.Time) bool { return modelbulk.AccountStale(a, now) }
func headroomOf(accounts []proto.UsageAccount, provider, model string, now time.Time) candidateHeadroom {
	return fromBulkHeadroom(modelbulk.HeadroomOfFor(accounts, provider, model, now, candidatePolicyPace))
}
func headroomOfFor(accounts []proto.UsageAccount, provider, model string, now time.Time, policy string) candidateHeadroom {
	return fromBulkHeadroom(modelbulk.HeadroomOfFor(accounts, provider, model, now, policy))
}
func accountHeadroom(a proto.UsageAccount, model string, now time.Time) (float64, time.Time, bool) {
	return modelbulk.AccountHeadroomFor(a, model, now, candidatePolicyPace)
}
func accountHeadroomFor(a proto.UsageAccount, model string, now time.Time, policy string) (float64, time.Time, bool) {
	return modelbulk.AccountHeadroomFor(a, model, now, policy)
}

// usageAccounts is the merged usage accounts; nil without a fleet.
func (s *Service) usageAccounts(ctx context.Context) []proto.UsageAccount {
	if s.devs == nil {
		return nil
	}
	return s.devs.UsageAccounts(ctx)
}

// candidateHeadroomAt is the headroom of launcher + model on machine, given the accounts read once for a dispatch. The
// usage provider is the launcher's (docs/assistant/model-profiles.md "Choosing a candidate"): a launcher in an
// admission group with a gateway quota_pool reads that pool's provider, else an alias of a channel that declares its
// quota source (execution_channels.go) the channel's, the model counted under the pool the channel names for it; any
// other the agent it runs (launcherProvider: claude, codex, agy → antigravity); "" is unknown.
//
// A launcher with a gateway quota_pool counts only that gateway's accounts (poolAccounts), never a computer's own
// subscription of the same provider (#17011). A non-gateway local subscription launcher counts only the local accounts
// reported by machine (machineLocalAccounts), so distinct accounts on different machines keep separate headroom while a
// shared account reported by multiple machines remains visible to each of them; when machine has no fresh local reading
// it stays unknown/stale rather than falling back to provider-wide capacity across other machines. When the usage
// windows say nothing fresh about a gateway provider (a gateway lists accounts whose numbers carry no time window, so
// they never become usage rows), the account-pool view that already decides detours answers instead: the pool's
// inventory for a quota_pool launcher, or the provider's capacity (capacityHeadroom) for an unmatched custom-gateway
// launcher.
func (s *Service) candidateHeadroomAt(ctx context.Context, accounts []proto.UsageAccount, machine, launcher, model string, now time.Time) candidateHeadroom {
	return s.candidateHeadroomAtFor(ctx, accounts, machine, launcher, model, now, candidatePolicyPace)
}

// candidateHeadroomAtFor is candidateHeadroomAt under policy.
func (s *Service) candidateHeadroomAtFor(ctx context.Context, accounts []proto.UsageAccount, machine, launcher, model string, now time.Time, policy string) candidateHeadroom {
	pool, pooled := s.gatewayPoolFor(ctx, machine, launcher)
	var provider string
	customGateway := false
	if pooled {
		var ok bool
		pool, model, ok = s.resolvePoolProvider(ctx, machine, launcher, model, pool)
		if !ok {
			return candidateHeadroom{}
		}
		provider = pool.Provider
		accounts = poolAccounts(accounts, pool.Source)
	} else {
		provider = canonicalHeadroomProvider(s.launcherProvider(ctx, machine, launcher))
		customGateway = s.isCustomGatewayLauncher(ctx, machine, launcher)
		if !customGateway {
			accounts = s.machineLocalAccounts(ctx, accounts, machine)
		}
	}
	if provider == "" {
		return candidateHeadroom{}
	}
	h := headroomOfFor(accounts, provider, model, now, policy)
	if h.Known || h.Stale || s.devs == nil {
		return h
	}
	if pooled {
		return inventoryHeadroom(s.devs.UsageGatewayAccounts(), pool, now)
	}
	if !customGateway {
		return h
	}
	return capacityHeadroom(s.capacitySnapshot(ctx), provider)
}

// isCustomGatewayLauncher reports whether launcher on machine routes through a non-official third-party gateway
// BaseURL (not an empty local endpoint and not official Anthropic / OpenAI API hosts). Such launchers do not use
// the machine's local subscription accounts and may fall back to provider-wide capacity when unmatched to a pool.
func (s *Service) isCustomGatewayLauncher(ctx context.Context, machine, launcher string) bool {
	baseURL := strings.TrimSpace(s.launcherBaseURL(ctx, machine, launcher))
	if baseURL == "" || proto.AnthropicAPI(baseURL) || isOfficialOpenAIAPI(baseURL) {
		return false
	}
	return true
}

func isOfficialOpenAIAPI(base string) bool {
	u, err := url.Parse(strings.TrimSpace(base))
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

// machineLocalAccounts keeps only usage accounts that belong to machine's local subscriptions.
// Accounts carrying canonical MachineIDs match exclusively by machine ID (including shared accounts folded across
// multiple machines). Legacy rows without MachineIDs fall back to local Origin ("<machine id>/...") and display
// Machines; gateway-only rows are excluded, while completely unattributed rows (neither machine nor gateway
// provenance) remain readable for single-machine fixtures.
func (s *Service) machineLocalAccounts(ctx context.Context, accounts []proto.UsageAccount, machine string) []proto.UsageAccount {
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return accounts
	}
	ids, names := s.machineUsageMatchers(ctx, machine)
	return filterMachineLocalAccounts(accounts, ids, names)
}

func (s *Service) machineUsageMatchers(ctx context.Context, machine string) (ids, names []string) {
	addID := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(ids, v) {
			ids = append(ids, v)
		}
	}
	addName := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(names, v) {
			names = append(names, v)
		}
	}
	addID(machine)
	if s.devs != nil {
		addID(s.devs.Canonical(machine))
		if ld, ok := s.devs.(*logicalDevices); ok {
			if target, redirected := ld.liveTarget(machine); redirected {
				addID(target)
				addID(ld.Devices.Canonical(target))
			}
		}
		if phys := s.physicalDevices(); phys != nil {
			addID(phys.Canonical(machine))
		}
		for _, id := range slices.Clone(ids) {
			if sum, ok := s.devs.Summary(id); ok {
				addID(sum.ID)
				addName(sum.Name)
			}
		}
	}
	if dev, ok := s.machineByName(ctx, machine); ok {
		addID(dev.ID)
		addName(dev.Name)
	}
	for _, id := range ids {
		addName(id)
	}
	return ids, names
}

func filterMachineLocalAccounts(accounts []proto.UsageAccount, machineIDs, machineNames []string) []proto.UsageAccount {
	return modelbulk.FilterMachineLocalAccounts(accounts, machineIDs, machineNames)
}

func isQuotaProvider(p string) bool {
	return p == "claude" || p == "codex" || p == "antigravity"
}

// gatewayPoolFor resolves launcher's gateway quota pool on machine: an explicit admission-group or channel-alias
// binding first (gatewayPool), else an unambiguous gateway match by the launcher's custom BaseURL (such as
// ANTHROPIC_BASE_URL in launchers.zshrc or a managed launcher) against configured channels, admission-group
// launchers, or enabled usage gateway sources. Official Anthropic endpoints never match a third-party gateway pool.
func (s *Service) gatewayPoolFor(ctx context.Context, machine, launcher string) (GatewayQuotaPool, bool) {
	if pool, ok := s.gatewayPool(ctx, launcher); ok {
		return pool, true
	}
	baseURL := s.launcherBaseURL(ctx, machine, launcher)
	if baseURL == "" || proto.AnthropicAPI(baseURL) {
		return GatewayQuotaPool{}, false
	}
	want := normalGatewayEndpoint(baseURL)
	if want == "" {
		return GatewayQuotaPool{}, false
	}
	var (
		matched  GatewayQuotaPool
		found    bool
		conflict bool
	)
	record := func(p GatewayQuotaPool) {
		if !p.valid() || conflict {
			return
		}
		if !found {
			matched, found = p, true
			return
		}
		if matched.Source != p.Source {
			conflict = true
			return
		}
		if canonicalHeadroomProvider(matched.Provider) != canonicalHeadroomProvider(p.Provider) {
			matched.Provider = "auto"
		}
	}
	catalog, _ := s.channelCatalog(ctx)
	for _, c := range catalog {
		if c.Quota == nil {
			continue
		}
		pool := GatewayQuotaPool{Source: c.Quota.Source, Provider: c.Quota.Provider}
		if !pool.valid() {
			continue
		}
		urlMatch := normalGatewayEndpoint(c.BaseURL) == want
		for _, ep := range c.Endpoints {
			if !urlMatch && ep.BaseURL != "" && normalGatewayEndpoint(ep.BaseURL) == want {
				urlMatch = true
			}
		}
		if urlMatch {
			record(pool)
		}
	}
	cfg := s.admissionSettings(ctx)
	if cfg.Enabled == nil || *cfg.Enabled {
		for _, g := range cfg.LauncherGroups {
			if g.QuotaPool == nil || !g.QuotaPool.valid() {
				continue
			}
			for _, member := range g.Launchers {
				if u := s.launcherBaseURL(ctx, machine, member); u != "" && normalGatewayEndpoint(u) == want {
					record(*g.QuotaPool)
					break
				}
			}
		}
	}
	if conflict {
		return GatewayQuotaPool{}, false
	}
	if found {
		return matched, true
	}
	if s.devs != nil {
		if src, ok := s.devs.UsageGatewaySourceForURL(baseURL); ok {
			pool := GatewayQuotaPool{Source: src, Provider: "auto"}
			if pool.valid() {
				return pool, true
			}
		}
	}
	return GatewayQuotaPool{}, false
}

// resolvePoolProvider splits multi-provider gateway readings (Claude vs Codex vs Antigravity) by resolving
// Provider == "auto" to the model's explicit provider pool or the launcher's own provider, and refusing to mix
// readings when a launcher's known provider conflicts with an explicit pool provider (matching deferGatewayStart).
func (s *Service) resolvePoolProvider(ctx context.Context, machine, launcher, model string, pool GatewayQuotaPool) (GatewayQuotaPool, string, bool) {
	poolModel := s.channelPoolModel(ctx, launcher, model)
	launcherProv := canonicalHeadroomProvider(s.launcherProvider(ctx, machine, launcher))
	poolProv := canonicalHeadroomProvider(pool.Provider)
	modelPoolProv := ""
	if poolModel != model {
		if p := canonicalHeadroomProvider(poolModel); isQuotaProvider(p) {
			modelPoolProv = p
		}
	}
	if poolProv == "auto" {
		if modelPoolProv != "" {
			pool.Provider = modelPoolProv
			return pool, model, true
		}
		if launcherProv == "" {
			return GatewayQuotaPool{}, "", false
		}
		pool.Provider = launcherProv
		return pool, poolModel, true
	}
	if !isQuotaProvider(poolProv) {
		return GatewayQuotaPool{}, "", false
	}
	pool.Provider = poolProv
	if modelPoolProv != "" {
		if modelPoolProv != poolProv {
			return GatewayQuotaPool{}, "", false
		}
		return pool, model, true
	}
	if launcherProv != "" && launcherProv != poolProv {
		return GatewayQuotaPool{}, "", false
	}
	return pool, poolModel, true
}

func poolAccounts(accounts []proto.UsageAccount, source string) []proto.UsageAccount {
	return modelbulk.PoolAccounts(accounts, source)
}
func inventoryHeadroom(inv proto.GatewayAccounts, pool GatewayQuotaPool, now time.Time) candidateHeadroom {
	return fromBulkHeadroom(modelbulk.InventoryHeadroom(inv, pool.Source, pool.Provider, now))
}
func capacityHeadroom(snap proto.CapacitySnapshot, provider string) candidateHeadroom {
	return fromBulkHeadroom(modelbulk.CapacityHeadroom(snap, provider))
}
