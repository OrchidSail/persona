package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settingcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Model-led self-tuning. While assistant.orchestration_policy is model_led, the main conversation may change a closed
// allowlist of runtime-only governance settings, and the work-rule prompt of an existing direction, without an approval
// card. Every such change is journaled in the saved assistant settings in the same write as the value it changes (a
// direction prompt is journaled by the settings write that follows its notes write), and SelfTuneKey reads the journal
// and rolls one entry back exactly. Everything else, and every call from any other conversation or policy, keeps its
// card: the allowlist is the complete list, and a batch skips its card only when every item is on it.

// SelfTuneKey is the persona_settings key that lists the self-tune journal (get) and rolls one entry back (set).
const SelfTuneKey = "assistant.self_tune"

const (
	selfTuneKeep  = 50 // journal entries kept; older ones fall off and can no longer be rolled back
	selfTuneShown = 20 // entries get shows, newest first
	selfTuneKind  = "tune"
	rollbackKind  = "rollback"
)

// selfTuneFields maps each allowlisted runtime governance key to its field in the saved settings JSON. It is the
// complete allowlist besides direction.<id>.prompt: trust, standing authorizations, card routing, orchestration
// policy, models and anything that sends, deletes, spends or widens access are deliberately absent.
var selfTuneFields = map[string]string{
	"assistant.task_lessons":               "task_lessons",
	"assistant.supervision_batch_minutes":  "supervision_batch_minutes",
	"assistant.auto_review_focus_prompt":   "auto_review_focus_prompt",
	"assistant.leader_acceptance_prompt":   "leader_acceptance_prompt",
	"assistant.main_background_folded":     "main_background_folded",
	"assistant.fold_routine_relay_replies": "fold_routine_relay_replies",
}

// SelfTuneKeys lists the allowlisted runtime governance keys, sorted (direction.<id>.prompt is allowlisted by shape).
func SelfTuneKeys() []string {
	keys := make([]string, 0, len(selfTuneFields))
	for k := range selfTuneFields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// SelfTuneAllowed reports whether a set of keys may skip the approval card. All three conditions must hold: the
// policy is model_led, the call comes from the trusted main conversation, and every key is allowlisted. A rollback
// (SelfTuneKey alone) needs only the trusted main conversation: it restores an audited earlier value of an
// allowlisted key exactly and can never widen anything. SelfTuneKey together with any other key is never allowed.
func SelfTuneAllowed(policy string, trustedMain bool, keys ...string) bool {
	if !trustedMain || len(keys) == 0 {
		return false
	}
	if len(keys) == 1 && keys[0] == SelfTuneKey {
		return true
	}
	if policy != ModelLedTargetPolicy {
		return false
	}
	for _, k := range keys {
		if _, ok := selfTuneFields[k]; ok {
			continue
		}
		if _, ok := DirectionPromptID(k); ok {
			continue
		}
		return false
	}
	return true
}

// SetKeys returns the batch's keys when every item is a set, and none when any is an add or a remove (tasks.trust and
// the list settings), which therefore always keep their card (SelfTuneAllowed refuses no keys).
func (r BatchRequest) SetKeys() []string {
	var keys []string
	for _, c := range r.changes {
		if c.action != "set" {
			return nil
		}
		keys = append(keys, c.key)
	}
	return keys
}

type selfTuneRecord struct {
	ID           string          `json:"id"`
	At           time.Time       `json:"at"`
	Kind         string          `json:"kind"`
	Key          string          `json:"key"`
	Before       json.RawMessage `json:"before"`
	After        json.RawMessage `json:"after"`
	Reason       string          `json:"reason,omitempty"`
	UserQuote    string          `json:"user_quote,omitempty"`
	Caller       string          `json:"caller"`
	Policy       string          `json:"policy,omitempty"`
	RolledBackBy string          `json:"rolled_back_by,omitempty"`
	RollsBack    string          `json:"rolls_back,omitempty"`
}

type selfTuneJournal struct {
	Seq     int              `json:"seq"`
	Records []selfTuneRecord `json:"records"`
}

func decodeSelfTuneJournal(raw json.RawMessage) (selfTuneJournal, error) {
	var j selfTuneJournal
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return j, nil
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return selfTuneJournal{}, fmt.Errorf("read the self-tune journal: %w", err)
	}
	return j, nil
}

// add stamps r with the next id and appends it, dropping the oldest entries past selfTuneKeep.
func (j *selfTuneJournal) add(r selfTuneRecord) string {
	j.Seq++
	r.ID = fmt.Sprintf("st-%d", j.Seq)
	j.Records = append(j.Records, r)
	if over := len(j.Records) - selfTuneKeep; over > 0 {
		j.Records = slices.Delete(j.Records, 0, over)
	}
	return r.ID
}

func (j selfTuneJournal) find(id string) int {
	return slices.IndexFunc(j.Records, func(r selfTuneRecord) bool { return r.ID == id })
}

func (j selfTuneJournal) encode() (json.RawMessage, error) { return json.Marshal(j) }

type selfTuneCtxKey struct{}

type selfTuneRun struct {
	caller, policy, reason, quote string
	now                           func() time.Time
	mu                            sync.Mutex
	pending                       []selfTuneRecord
	recorded                      []string
}

// WithSelfTune marks ctx as a card-free self-tune run by the main conversation (machine, session) under policy, with
// the reason and owner's words settingcard.With put in ctx; RecordSelfTune journals what settings writes under it change.
func WithSelfTune(ctx context.Context, machine, session, policy string) context.Context {
	reason, quote := settingcard.Of(ctx)
	return context.WithValue(ctx, selfTuneCtxKey{}, &selfTuneRun{caller: "main " + machine + "/" + session, policy: policy,
		reason: reason, quote: quote, now: func() time.Time { return time.Now().UTC() }})
}

func selfTuneRunOf(ctx context.Context) *selfTuneRun {
	run, _ := ctx.Value(selfTuneCtxKey{}).(*selfTuneRun)
	return run
}

func (run *selfTuneRun) record(key string, before, after json.RawMessage) selfTuneRecord {
	return selfTuneRecord{At: run.now(), Kind: selfTuneKind, Key: key, Before: before, After: after,
		Reason: run.reason, UserQuote: run.quote, Caller: run.caller, Policy: run.policy}
}

// NoteSelfTunePrompt queues a direction prompt change, saved outside the settings value, for the next settings write
// under ctx to journal. It reports whether ctx is a self-tune run (false: nothing is queued and no write is needed).
func NoteSelfTunePrompt(ctx context.Context, key, before, after string) bool {
	run := selfTuneRunOf(ctx)
	if run == nil {
		return false
	}
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	run.mu.Lock()
	run.pending = append(run.pending, run.record(key, b, a))
	run.mu.Unlock()
	return true
}

// RecordSelfTune wraps a settings mutation. Outside a self-tune run it is fn itself. Inside one, every allowlisted
// field fn changes, and every queued direction prompt change, is appended to the journal in the same saved value, so
// the change and its audit record are written together or not at all. A mutation that writes the journal itself (a
// rollback) records itself and is not journaled again.
func RecordSelfTune[S any](ctx context.Context, fn func(*S) error, journal func(*S) *json.RawMessage) func(*S) error {
	run := selfTuneRunOf(ctx)
	if run == nil {
		return fn
	}
	return func(v *S) error {
		before, err := json.Marshal(*v)
		if err != nil {
			return err
		}
		journalBefore := slices.Clone(*journal(v))
		if err := fn(v); err != nil {
			return err
		}
		if !bytes.Equal(journalBefore, *journal(v)) {
			return nil
		}
		after, err := json.Marshal(*v)
		if err != nil {
			return err
		}
		var records []selfTuneRecord
		for _, key := range SelfTuneKeys() {
			b, a := settingsField(before, selfTuneFields[key]), settingsField(after, selfTuneFields[key])
			if !bytes.Equal(b, a) {
				records = append(records, run.record(key, b, a))
			}
		}
		run.mu.Lock()
		defer run.mu.Unlock()
		records = append(records, run.pending...)
		if len(records) == 0 {
			return nil
		}
		j, err := decodeSelfTuneJournal(*journal(v))
		if err != nil {
			return err
		}
		var ids []string
		for _, r := range records {
			ids = append(ids, j.add(r))
		}
		raw, err := j.encode()
		if err != nil {
			return err
		}
		*journal(v) = raw
		run.pending = nil
		run.recorded = append(run.recorded, ids...)
		return nil
	}
}

// SelfTuneResult is the tool's answer for a card-free self-tune run: text and the journal ids it wrote, with how to
// roll them back.
func SelfTuneResult(ctx context.Context, text string) string {
	run := selfTuneRunOf(ctx)
	if run == nil {
		return text
	}
	run.mu.Lock()
	ids := slices.Clone(run.recorded)
	run.mu.Unlock()
	if len(ids) == 0 {
		return text
	}
	return fmt.Sprintf("%s\nApplied without an approval card (model_led self-tune, main conversation); audit %s. "+
		"Undo with persona_settings set %s value %q (or \"latest\"); get %s lists the journal.",
		text, strings.Join(ids, ", "), SelfTuneKey, ids[len(ids)-1], SelfTuneKey)
}

// settingsField is a top-level field of a settings JSON object, compacted; absent is null.
func settingsField(doc []byte, field string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(doc, &m) != nil {
		return json.RawMessage("null")
	}
	return compactJSON(m[field])
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	if len(bytes.TrimSpace(raw)) == 0 || json.Compact(&b, raw) != nil {
		return json.RawMessage("null")
	}
	return b.Bytes()
}

// SelfTuneRollback is one journal entry chosen for rollback, as read when the change was prepared.
type SelfTuneRollback struct {
	rec      selfTuneRecord
	already  string
	explicit bool
}

// PlanSelfTuneRollback resolves a rollback value: "latest" (the newest change not yet rolled back), "st-N", or
// {"rollback":"st-N"}. A rollback entry cannot itself be rolled back; tune again instead.
func PlanSelfTuneRollback(journal json.RawMessage, value json.RawMessage) (SelfTuneRollback, error) {
	var id string
	if err := json.Unmarshal(value, &id); err != nil {
		var obj struct {
			Rollback string `json:"rollback"`
		}
		dec := json.NewDecoder(bytes.NewReader(value))
		dec.DisallowUnknownFields()
		if dec.Decode(&obj) != nil {
			return SelfTuneRollback{}, errors.New(`value must be "latest", a journal id such as "st-3", or {"rollback":"st-3"}`)
		}
		id = obj.Rollback
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return SelfTuneRollback{}, errors.New(`value must be "latest", a journal id such as "st-3", or {"rollback":"st-3"}`)
	}
	j, err := decodeSelfTuneJournal(journal)
	if err != nil {
		return SelfTuneRollback{}, err
	}
	if id == "latest" {
		for i := len(j.Records) - 1; i >= 0; i-- {
			if r := j.Records[i]; r.Kind == selfTuneKind && r.RolledBackBy == "" {
				return SelfTuneRollback{rec: r}, nil
			}
		}
		return SelfTuneRollback{}, errors.New("no self-tune change is left to roll back")
	}
	i := j.find(id)
	if i < 0 {
		return SelfTuneRollback{}, fmt.Errorf("no self-tune journal entry %s (get %s lists the kept entries)", id, SelfTuneKey)
	}
	r := j.Records[i]
	if r.Kind != selfTuneKind {
		return SelfTuneRollback{}, fmt.Errorf("%s is itself a rollback; set the value again instead", id)
	}
	return SelfTuneRollback{rec: r, already: r.RolledBackBy, explicit: true}, nil
}

// AlreadyRolledBack is the id of the rollback that already restored this entry; empty while it can be rolled back.
// Rolling back twice changes nothing.
func (p SelfTuneRollback) AlreadyRolledBack() string { return p.already }

// Summary is the no-op answer for an entry rolled back already.
func (p SelfTuneRollback) Summary() string {
	return fmt.Sprintf("%s (%s) was already rolled back by %s; nothing changed.", p.rec.ID, p.rec.Key, p.already)
}

// DirectionID is the direction whose prompt this entry changed, if it is a direction prompt entry.
func (p SelfTuneRollback) DirectionID() (string, bool) { return DirectionPromptID(p.rec.Key) }

// PromptBefore is a direction prompt entry's text before the change: what a rollback restores.
func (p SelfTuneRollback) PromptBefore() string { return jsonText(p.rec.Before) }

// CheckPrompt refuses a direction prompt rollback when the prompt changed after this entry (or the direction ended).
func (p SelfTuneRollback) CheckPrompt(current string) error {
	if current != jsonText(p.rec.After) {
		return p.Stale()
	}
	return nil
}

// Stale is the refusal of a rollback whose setting or prompt changed after the entry, or whose direction ended.
func (p SelfTuneRollback) Stale() error {
	return fmt.Errorf("%w: %s changed after %s (or its direction ended); roll back the newer change first", approval.ErrStale, p.rec.Key, p.rec.ID)
}

// Preview is the full before (current) and after (restored) text for the card.
func (p SelfTuneRollback) Preview() (before, after string) {
	return selfTuneShow(p.rec.After), selfTuneShow(p.rec.Before)
}

// CardText is the rollback card's line in l, for a call outside the trusted main conversation.
func (p SelfTuneRollback) CardText(l i18n.Lang) string {
	before, after := ChangedExcerpt(selfTuneShow(p.rec.After), selfTuneShow(p.rec.Before))
	return i18n.T(l, "assistant-settings_tool.change_self_tune_rollback", i18n.Args{"id": p.rec.ID, "key": p.rec.Key,
		"before": ClipCardValue(l, before), "after": ClipCardValue(l, after)})
}

// Digest fingerprints the exact entry and values a card shows.
func (p SelfTuneRollback) Digest() string {
	return ProposalDigest(SelfTuneKey, p.rec.ID, string(p.rec.After), string(p.rec.Before))
}

// Done is the tool's answer once the rollback is saved.
func (p SelfTuneRollback) Done() string {
	return fmt.Sprintf("Rolled back %s: %s is %s again.", p.rec.ID, p.rec.Key, ClipCardValue(i18n.En, selfTuneShow(p.rec.Before)))
}

// ApplySelfTuneRollback restores the entry inside one settings mutation: it rereads the journal from v, refuses an
// entry rolled back meanwhile or a value changed since, restores an allowlisted field to its exact saved before-image
// (unset stays unset), marks the entry and appends a rollback entry. A direction prompt entry is only marked here: its
// notes were restored just before, under the same staleness check.
// The rollback entry names the self-tune run's caller and reason, or an approved card when ctx is not a run.
func ApplySelfTuneRollback[S any](ctx context.Context, v *S, journal func(*S) *json.RawMessage, p SelfTuneRollback, now time.Time) error {
	j, err := decodeSelfTuneJournal(*journal(v))
	if err != nil {
		return err
	}
	i := j.find(p.rec.ID)
	if i < 0 {
		return fmt.Errorf("%w: %s left the self-tune journal", approval.ErrStale, p.rec.ID)
	}
	if by := j.Records[i].RolledBackBy; by != "" {
		return fmt.Errorf("%w: %s was rolled back by %s meanwhile", approval.ErrStale, p.rec.ID, by)
	}
	if field, ok := selfTuneFields[p.rec.Key]; ok {
		doc, err := json.Marshal(*v)
		if err != nil {
			return err
		}
		if !bytes.Equal(settingsField(doc, field), compactJSON(p.rec.After)) {
			return fmt.Errorf("%w: %s changed after %s; roll back the newer change first", approval.ErrStale, p.rec.Key, p.rec.ID)
		}
		if err := setTaggedField(v, field, p.rec.Before); err != nil {
			return err
		}
	} else if _, ok := DirectionPromptID(p.rec.Key); !ok {
		return fmt.Errorf("%s is not a self-tunable setting", p.rec.Key)
	}
	entry := selfTuneRecord{At: now, Kind: rollbackKind, Key: p.rec.Key, Before: p.rec.After, After: p.rec.Before,
		Caller: "approved card", RollsBack: p.rec.ID}
	if run := selfTuneRunOf(ctx); run != nil {
		entry.Caller, entry.Policy, entry.Reason, entry.UserQuote = run.caller, run.policy, run.reason, run.quote
	}
	id := j.add(entry)
	if i = j.find(p.rec.ID); i >= 0 {
		j.Records[i].RolledBackBy = id
	}
	raw, err := j.encode()
	if err != nil {
		return err
	}
	*journal(v) = raw
	return nil
}

// setTaggedField decodes raw into the field of the struct *v whose JSON name is name, after zeroing it (null leaves it
// zero: unset). Only that field changes; unexported state of *v is kept.
func setTaggedField[S any](v *S, name string, raw json.RawMessage) error {
	rv := reflect.ValueOf(v).Elem()
	if rv.Kind() != reflect.Struct {
		return fmt.Errorf("settings value is a %s, not a struct", rv.Kind())
	}
	for i := 0; i < rv.NumField(); i++ {
		tag, _, _ := strings.Cut(rv.Type().Field(i).Tag.Get("json"), ",")
		if tag != name || !rv.Field(i).CanSet() {
			continue
		}
		f := rv.Field(i)
		f.Set(reflect.Zero(f.Type()))
		if raw = compactJSON(raw); bytes.Equal(raw, []byte("null")) {
			return nil
		}
		return json.Unmarshal(raw, f.Addr().Interface())
	}
	return fmt.Errorf("settings have no field %q", name)
}

// FormatSelfTuneJournal is get's answer: the newest entries first, each with its id, time, key, before → after (a
// line diff for prompts), reason and whether it was rolled back.
func FormatSelfTuneJournal(journal json.RawMessage) (string, error) {
	j, err := decodeSelfTuneJournal(journal)
	if err != nil {
		return "", err
	}
	if len(j.Records) == 0 {
		return "The self-tune journal is empty: no setting has changed without a card. Allowlisted under model_led from " +
			"the main conversation: " + strings.Join(SelfTuneKeys(), ", ") + ", direction.<id>.prompt.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Self-tune journal (newest first, %d kept):\n", len(j.Records))
	for n, i := 0, len(j.Records)-1; i >= 0 && n < selfTuneShown; i, n = i-1, n+1 {
		r := j.Records[i]
		fmt.Fprintf(&b, "- %s %s %s %s by %s", r.ID, r.At.UTC().Format(time.RFC3339), r.Kind, r.Key, r.Caller)
		switch {
		case r.RollsBack != "":
			fmt.Fprintf(&b, ", rolls back %s", r.RollsBack)
		case r.RolledBackBy != "":
			fmt.Fprintf(&b, ", rolled back by %s", r.RolledBackBy)
		default:
			b.WriteString(", active")
		}
		if r.Reason != "" {
			fmt.Fprintf(&b, "; reason: %s", r.Reason)
		}
		b.WriteByte('\n')
		if _, prompt := DirectionPromptID(r.Key); prompt || isTextField(r.Key) {
			b.WriteString(indent(LineDiff(jsonText(r.Before), jsonText(r.After)), "    "))
			continue
		}
		fmt.Fprintf(&b, "    %s → %s\n", selfTuneShow(r.Before), selfTuneShow(r.After))
	}
	return b.String(), nil
}

func isTextField(key string) bool {
	return key == "assistant.auto_review_focus_prompt" || key == "assistant.leader_acceptance_prompt"
}

func indent(s, pad string) string {
	if s == "" {
		return pad + "(no line changes)\n"
	}
	return pad + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n"+pad) + "\n"
}

// jsonText is a JSON string's text; any other JSON is returned as written (null as empty).
func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if c := compactJSON(raw); !bytes.Equal(c, []byte("null")) {
		return string(c)
	}
	return ""
}

// selfTuneShow is a journaled value as a person reads it: unset is "(default)", strings without quotes.
func selfTuneShow(raw json.RawMessage) string {
	if bytes.Equal(compactJSON(raw), []byte("null")) {
		return "(default)"
	}
	return jsonText(raw)
}

// lineDiffMost bounds the line diff's quadratic table; longer texts fall back to the changed excerpt.
const lineDiffMost = 400

// LineDiff is a minimal line diff of before and after: unchanged lines are left out, removed lines start with "- " and
// added lines with "+ ".
func LineDiff(before, after string) string {
	a, b := splitLines(before), splitLines(after)
	if len(a) > lineDiffMost || len(b) > lineDiffMost {
		x, y := ChangedExcerpt(before, after)
		return "- " + x + "\n+ " + y + "\n"
	}
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for k := len(b) - 1; k >= 0; k-- {
			if a[i] == b[k] {
				lcs[i][k] = lcs[i+1][k+1] + 1
			} else {
				lcs[i][k] = max(lcs[i+1][k], lcs[i][k+1])
			}
		}
	}
	var out strings.Builder
	i, k := 0, 0
	for i < len(a) || k < len(b) {
		switch {
		case i < len(a) && k < len(b) && a[i] == b[k]:
			i, k = i+1, k+1
		case k < len(b) && (i == len(a) || lcs[i][k+1] >= lcs[i+1][k]):
			out.WriteString("+ " + b[k] + "\n")
			k++
		default:
			out.WriteString("- " + a[i] + "\n")
			i++
		}
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// RunSelfTuneBatch applies an allowlisted batch without a card, under the same validation and staleness checks as an
// approved batch card (ctx must carry WithSelfTune).
func RunSelfTuneBatch(ctx context.Context, req BatchRequest, l i18n.Lang, hooks BatchHooks) proto.ToolResult {
	plan, err := PrepareBatch(ctx, req, l, hooks)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	if plan.Empty() {
		return proto.TextResult(plan.NoopResult(), false)
	}
	text, err := ApplyBatch(ctx, req, l, hooks, plan, plan.Summary(), plan.Digest())
	if err != nil {
		return proto.TextResult(SelfTuneResult(ctx, err.Error()), true)
	}
	return proto.TextResult(SelfTuneResult(ctx, text), false)
}
