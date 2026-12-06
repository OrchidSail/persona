package modelbulk

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// PaceWindow holds the start share and reserve share for one quota pacing window.
type PaceWindow struct {
	start, reserve float64
}

var (
	// PaceShort is the 5-hour pacing window.
	PaceShort = PaceWindow{start: 0.2, reserve: 0.15}
	// PaceLong is the weekly pacing window.
	PaceLong = PaceWindow{start: 1.0 / 7, reserve: 0.10}

	paceShort = PaceShort
	paceLong  = PaceLong

	// NoReadingHeadroom is what one schedulable account with no window reading counts: the short window's start share (0.17).
	NoReadingHeadroom = paceShort.start * (1 - paceShort.reserve)

	modelGroupFiller = map[string]bool{"and": true, "models": true, "model": true, "the": true, "all": true, "other": true, "others": true}
)

// PaceFor returns the pacing window parameters for a window of minutes length.
func PaceFor(minutes int) PaceWindow {
	if minutes < 24*60 {
		return paceShort
	}
	return paceLong
}

func paceFor(minutes int) PaceWindow { return PaceFor(minutes) }

// UsageWindowMinutes returns a window's length from its label ("5h", "7d"), falling back to WindowMinutes.
func UsageWindowMinutes(w proto.UsageWindow) int {
	label := strings.TrimSpace(strings.ToLower(w.Label))
	if n := len(label); n > 1 {
		var v int
		ok := true
		for _, r := range label[:n-1] {
			if r < '0' || r > '9' {
				ok = false
				break
			}
			v = v*10 + int(r-'0')
		}
		if ok && v > 0 {
			switch label[n-1] {
			case 'm':
				return v
			case 'h':
				return v * 60
			case 'd':
				return v * 24 * 60
			}
		}
	}
	return w.WindowMinutes
}

// WindowHeadroomFor calculates one window's headroom in percentage points and recovery time under policy.
func WindowHeadroomFor(w proto.UsageWindow, now time.Time, policy string) (pp float64, recovers time.Time, ok bool) {
	minutes := UsageWindowMinutes(w)
	if minutes <= 0 {
		return 0, time.Time{}, false
	}
	p := paceFor(minutes)
	allowed := (1 - p.reserve) * 100
	ordered := policy == assistantwire.CandidatePolicyOrdered
	if w.ResetsAt == nil || w.ResetsAt.IsZero() || w.ResetsAt.Unix() <= 0 {
		if w.UsedPercent != 0 {
			return 0, time.Time{}, false
		}
		if ordered {
			return allowed, now, true
		}
		return p.start * allowed, now, true
	}
	length := time.Duration(minutes) * time.Minute
	left := w.ResetsAt.Sub(now)
	if left <= 0 || left > length {
		return 0, time.Time{}, false
	}
	if ordered {
		pp = allowed - w.UsedPercent
		if pp > 0 {
			return pp, now, true
		}
		return pp, *w.ResetsAt, true
	}
	elapsed := float64(length-left) / float64(length)
	share := max(elapsed, p.start)
	pp = share*allowed - w.UsedPercent
	if pp > 0 {
		return pp, now, true
	}
	need := w.UsedPercent / allowed
	start := w.ResetsAt.Add(-length)
	recovers = *w.ResetsAt
	if need < 1 {
		if at := start.Add(time.Duration(need * float64(length))); at.Before(recovers) {
			recovers = at
		}
	}
	return pp, recovers, true
}

// WindowForModel reports whether window w measures model's use.
func WindowForModel(w proto.UsageWindow, model string) bool {
	if w.Model == "" {
		return true
	}
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return false
	}
	named := strings.ToLower(strings.TrimSpace(w.Model))
	if named == model || strings.Contains(model, named) || strings.Contains(named, model) {
		return true
	}
	for _, word := range strings.FieldsFunc(named, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(word) < 3 || modelGroupFiller[word] {
			continue
		}
		if strings.Contains(model, word) {
			return true
		}
	}
	return false
}

// CanonicalHeadroomProvider normalizes a provider id for merged usage accounts.
func CanonicalHeadroomProvider(p string) string {
	return canonicalQuotaProvider(p)
}

// AccountStale reports whether usage account a is stale at now.
func AccountStale(a proto.UsageAccount, now time.Time) bool {
	return usageAccountStale(a, now)
}

// AccountHeadroomFor returns one account's binding window headroom for model under policy.
func AccountHeadroomFor(a proto.UsageAccount, model string, now time.Time, policy string) (float64, time.Time, bool) {
	var (
		least    float64
		recovers time.Time
		found    bool
	)
	for _, w := range a.Windows {
		if !WindowForModel(w, model) {
			continue
		}
		pp, at, ok := WindowHeadroomFor(w, now, policy)
		if !ok {
			continue
		}
		if !found || pp < least {
			least = pp
		}
		if pp <= 0 && at.After(recovers) {
			recovers = at
		}
		found = true
	}
	return least, recovers, found
}

// HeadroomOfFor computes provider's pace-based headroom for model across accounts under policy. Pure.
func HeadroomOfFor(accounts []proto.UsageAccount, provider, model string, now time.Time, policy string) CandidateHeadroom {
	provider = CanonicalHeadroomProvider(provider)
	var out CandidateHeadroom
	if provider == "" {
		return out
	}
	seen := map[string]bool{}
	matched, stale := 0, 0
	var recovers *time.Time
	for _, a := range accounts {
		if CanonicalHeadroomProvider(a.Provider) != provider || len(a.Windows) == 0 {
			continue
		}
		if key := cmp.Or(a.Ref, a.ID); key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		matched++
		if AccountStale(a, now) {
			stale++
			continue
		}
		pp, at, ok := AccountHeadroomFor(a, model, now, policy)
		if !ok {
			continue
		}
		out.Known = true
		out.Accounts++
		if pp > 0 {
			out.H += pp / 100
			continue
		}
		if recovers == nil || at.Before(*recovers) {
			t := at
			recovers = &t
		}
	}
	out.Stale = matched > 0 && stale == matched
	out.Percent = out.H * 100
	if out.Known && out.H <= 0 && recovers != nil {
		out.RecoversAt = *recovers
	}
	return out
}

// PoolAccounts filters merged usage accounts belonging to gateway source.
func PoolAccounts(accounts []proto.UsageAccount, source string) []proto.UsageAccount {
	var out []proto.UsageAccount
	for _, a := range accounts {
		if strings.HasPrefix(a.Ref, source+":") || strings.HasPrefix(a.Origin, source+":") || strings.HasPrefix(a.Origin, source+"#") {
			out = append(out, a)
		}
	}
	return out
}

// InventoryHeadroom derives headroom from a gateway pool's account inventory when windows are absent.
func InventoryHeadroom(inv proto.GatewayAccounts, source, provider string, now time.Time) CandidateHeadroom {
	var out CandidateHeadroom
	matched, stale := 0, 0
	var recovers *time.Time
	for _, a := range inv.Accounts {
		if a.Source != source || CanonicalHeadroomProvider(a.Provider) != CanonicalHeadroomProvider(provider) || a.Status == "disabled" {
			continue
		}
		matched++
		if a.Stale {
			stale++
			continue
		}
		out.Known = true
		out.Accounts++
		cooling := a.CooldownUntil != nil && a.CooldownUntil.After(now)
		if a.Schedulable && !cooling {
			out.H += NoReadingHeadroom
			continue
		}
		at := inventoryRecovery(a, cooling, now)
		if at != nil && (recovers == nil || at.Before(*recovers)) {
			recovers = at
		}
	}
	out.Stale = matched > 0 && stale == matched
	out.Percent = out.H * 100
	if out.Known && out.H <= 0 && recovers != nil {
		out.RecoversAt = *recovers
	}
	return out
}

func inventoryRecovery(a proto.GatewayAccount, cooling bool, now time.Time) *time.Time {
	if cooling {
		t := *a.CooldownUntil
		return &t
	}
	var soonest *time.Time
	for _, w := range a.Windows {
		if w.ResetsAt != nil && w.ResetsAt.After(now) && (soonest == nil || w.ResetsAt.Before(*soonest)) {
			t := *w.ResetsAt
			soonest = &t
		}
	}
	return soonest
}

// CapacityHeadroom derives headroom from an account-pool capacity snapshot.
func CapacityHeadroom(snap proto.CapacitySnapshot, provider string) CandidateHeadroom {
	p, ok := snap.Provider(provider)
	if !ok || p.Accounts == 0 {
		return CandidateHeadroom{}
	}
	if p.Stale {
		return CandidateHeadroom{Stale: true}
	}
	out := CandidateHeadroom{Known: true, Accounts: p.Accounts, H: float64(p.Available) * NoReadingHeadroom}
	out.Percent = out.H * 100
	if out.H <= 0 && p.EarliestRecovery != nil {
		out.RecoversAt = *p.EarliestRecovery
	}
	return out
}

// FilterMachineLocalAccounts keeps only usage accounts belonging to machineIDs / machineNames.
func FilterMachineLocalAccounts(accounts []proto.UsageAccount, machineIDs, machineNames []string) []proto.UsageAccount {
	var out []proto.UsageAccount
	for _, a := range accounts {
		if matchesLocalAccountMachine(a, machineIDs, machineNames) {
			out = append(out, a)
		}
	}
	return out
}

func matchesLocalAccountMachine(a proto.UsageAccount, machineIDs, machineNames []string) bool {
	if len(a.MachineIDs) > 0 {
		for _, mid := range a.MachineIDs {
			if slices.Contains(machineIDs, mid.String()) {
				return true
			}
		}
		return false
	}
	originID := localAccountOriginMachine(a)
	if originID != "" && len(a.Machines) <= 1 {
		return slices.Contains(machineIDs, originID)
	}
	if originID != "" || len(a.Machines) > 0 {
		if originID != "" && slices.Contains(machineIDs, originID) {
			return true
		}
		for _, name := range a.Machines {
			if slices.Contains(machineNames, name) {
				return true
			}
		}
		return false
	}
	if len(a.Sources) > 0 || a.Ref != "" || a.Pass {
		return false
	}
	return true
}

func localAccountOriginMachine(a proto.UsageAccount) string {
	if !a.Local || len(a.Sources) > 0 || a.Origin == "" {
		return ""
	}
	id, _, ok := strings.Cut(a.Origin, "/")
	if !ok || id == "" || strings.ContainsAny(id, ":#") {
		return ""
	}
	return id
}
