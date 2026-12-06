// Package scheduleconsent holds pure recurring-task owner-intent classifiers and
// resident direction-lead silent-recurring exemption predicates used by the
// assistant scheduling consent gate. Keeping these pure rules in a leaf library
// package keeps the assistant root package shrinking while allowing thorough
// unit tests over every positive and negative boundary.
//
//persona:layer library
package scheduleconsent

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	// InboxOff posts nothing to the Inbox.
	InboxOff = ""
	// InboxWorthy posts only when a run explicitly calls inbox_post.
	InboxWorthy = "worthy"
	// InboxEvery posts an Inbox entry after every run.
	InboxEvery = "every"
)

var (
	// ownerRecurringCreateRe matches explicit recurring/scheduled phrasing in
	// Chinese, English, and Japanese. Matched only against hub-vouched text from
	// the owner's current turn, never against tool outputs or earlier turns.
	ownerRecurringCreateRe = lazyre.New(`(?i)` + strings.Join([]string{
		// Chinese recurrence / routine / scheduled phrasing
		`每(?:天|日|周|星期|礼拜|月|年|小时|半小时|分钟|隔|逢|个?(?:工作日|周末|周[一二三四五六七日天]|星期[一二三四五六七日天]|月|小时|分钟)|[一二三四五六七八九十两\d]+\s*(?:分钟|分|小时|个小时|天|日|周|星期|个月|月))`, // i18n-ignore: matches owner's Chinese recurring request
		`定时(?:任务|检查|巡检|发|推送|提醒|运行|执行|汇报|总结|刷新|更新|看|查|跑|拉取|同步|整理|通知|早报|晚报|日报|周报|月报)`,                                                           // i18n-ignore: matches owner's Chinese recurring request
		`周期(?:任务|性|巡检|检查|执行|运行)`,                    // i18n-ignore: matches owner's Chinese recurring request
		`定期|例行(?:任务|检查|巡检)?|循环(?:任务|执行|运行)`,         // i18n-ignore: matches owner's Chinese recurring request
		`工作日.{0,6}(?:点|\d{1,2}:\d{2}|早|晚|上午|下午|定时)`, // i18n-ignore: matches owner's Chinese recurring request
		// English recurrence / routine / cron phrasing
		`\bevery\s+(?:day|morning|evening|night|afternoon|noon|hour|minute|week|weekday|workday|weekend|month|year|mon|monday|tue|tues|tuesday|wed|wednesday|thu|thur|thurs|thursday|fri|friday|sat|saturday|sun|sunday|other\s+\w+|\d+\s*(?:m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|wk|wks|week|weeks)|half\s+(?:an\s+)?hour)\b`,
		`\b(?:daily|weekly|monthly|yearly|annually|hourly|weekdays|workdays|recurring|periodically|periodic|cron|routine|routines)\b`,
		`\brepeat(?:s|ing)?\s+(?:every|daily|weekly|hourly|monthly|on)\b`,
		`@(?:hourly|daily|weekly|monthly|yearly)\b`,
		// Japanese recurrence / routine phrasing
		`毎日|毎週|毎月|毎年|毎時|毎朝|毎晩|毎夜|定期的|定期(?:実行|タスク|確認|チェック|通知|報告|更新|巡回)|ルーティン|繰り返し|平日.{0,6}(?:時|\d{1,2}:\d{2})|\d+\s*(?:分|時間|日|週)(?:ごと|おき)`, // i18n-ignore: matches owner's Japanese recurring request
	}, `|`))

	// ownerRecurringEditActionRe matches explicit modification or re-enable
	// verbs in the current turn. Creation-only phrasing ("每天帮我发早报") does
	// not match so a create request cannot silently authorize editing another task.
	ownerRecurringEditActionRe = lazyre.New(`(?i)` + strings.Join([]string{
		`改(?:成|为|到|一下|下|掉|写|动|改)?|修改|调整|调(?:到|成|为|早|晚)|换(?:成|到|为)|更新|变更|重设|重新(?:设置|配置|开启|打开|启用)|设(?:成|为)|开启|打开|启用|恢复|重开|重启|加上|加入|添加|增加|补充|删掉|去掉|移除|清除|取消|切换|推迟|提前|延长|缩短|每次都?推|只在.{0,8}推`, // i18n-ignore: matches owner's Chinese edit verb
		`\b(?:change|changes|changing|update|updates|updating|edit|edits|editing|modify|modifies|modifying|adjust|adjusts|adjusting|switch|switches|switching|move|moves|moving|shift|reschedule|reschedules|rescheduling|reconfigure|configure|enable|re-enable|reenable|resume|resumes|resuming|restart|turn\s+on|add|include|append|remove|clear|drop|extend|shorten|make\s+it|keep\s+it)\b`,
		`\bset\b.*\bto\b`,
		`変更|修正|更新|調整|切り替え|切替|設定|再開|有効|オン|追加|削除|解除|変えて|直して|戻して|動かして`, // i18n-ignore: matches owner's Japanese edit verb
	}, `|`))

	ownerRecurringEditTargetRe = lazyre.New(`(?i)定时|周期|巡检|例行|scheduled\s+task|follow-?up|スケジュール|定期タスク`) // i18n-ignore: matches owner's schedule target phrasing
)

// commonRoutineNouns are short Chinese routine labels that may match when both
// the target task's title and the owner's current-turn message include the same
// noun (for example, target title "每日早报" and owner message "把早报改成 8:30").
var commonRoutineNouns = []string{
	"早报", // i18n-ignore: matches owner's Chinese routine noun
	"晚报", // i18n-ignore: matches owner's Chinese routine noun
	"日报", // i18n-ignore: matches owner's Chinese routine noun
	"周报", // i18n-ignore: matches owner's Chinese routine noun
	"月报", // i18n-ignore: matches owner's Chinese routine noun
	"简报", // i18n-ignore: matches owner's Chinese routine noun
	"巡检", // i18n-ignore: matches owner's Chinese routine noun
}

// HasEditAction reports whether text contains an explicit modification or
// re-enable verb.
func HasEditAction(text string) bool {
	return ownerRecurringEditActionRe.MatchString(text)
}

// OwnerTextRequestsRecurringCreate reports whether hub-vouched current-turn
// owner text explicitly asks to create or schedule a recurring task.
func OwnerTextRequestsRecurringCreate(text, cronExpr string) bool {
	if ownerRecurringCreateRe.MatchString(text) {
		return true
	}
	if cronExpr = strings.TrimSpace(cronExpr); cronExpr != "" && strings.Contains(strings.ToLower(text), strings.ToLower(cronExpr)) {
		return true
	}
	return false
}

// OwnerTextRequestsRecurringEdit reports whether hub-vouched current-turn
// owner text explicitly asks to modify or re-enable a recurring task.
func OwnerTextRequestsRecurringEdit(text, targetID, targetTitle, cronExpr string) bool {
	if !HasEditAction(text) {
		return false
	}
	if OwnerTextRequestsRecurringCreate(text, cronExpr) || ownerRecurringEditTargetRe.MatchString(text) {
		return true
	}
	lowerText := strings.ToLower(text)
	if id := strings.TrimSpace(targetID); id != "" && strings.Contains(lowerText, strings.ToLower(id)) {
		return true
	}
	if title := strings.TrimSpace(targetTitle); title != "" {
		lowerTitle := strings.ToLower(title)
		minRunes := 3
		if len(title) > utf8.RuneCountInString(title) { // contains non-ASCII (e.g. CJK)
			minRunes = 2
		}
		if utf8.RuneCountInString(title) >= minRunes && strings.Contains(lowerText, lowerTitle) {
			return true
		}
		for _, noun := range commonRoutineNouns {
			if strings.Contains(title, noun) && strings.Contains(text, noun) {
				return true
			}
		}
	}
	return false
}

// IsResidentLeader reports whether logicalSessionID is a current resident
// direction lead: present in leaders, distinct from main and background
// supervisor, with direction metadata loaded and not an outside coding agent.
func IsResidentLeader(logicalSessionID, mainSessionID, backgroundID string, leaders []string, directionLoaded, outsideDirection bool) bool {
	if logicalSessionID == "" || !directionLoaded || outsideDirection {
		return false
	}
	if logicalSessionID == mainSessionID || (backgroundID != "" && logicalSessionID == backgroundID) {
		return false
	}
	return slices.Contains(leaders, logicalSessionID)
}

// ResidentLeaderSilentAllowed reports whether a recurring task creation,
// promotion, or modification satisfies every precondition to bypass the phone
// confirmation card for a resident direction lead:
//  1. Caller resolves cleanly to a current resident direction lead;
//  2. Candidate pushes only when explicitly asked (push == "asked");
//  3. No run_if pre-run command is added or modified;
//  4. No external Delivery target is enabled;
//  5. Inbox is not "every" (only off or worthy permitted);
//  6. Triggered from neither guest, inbox, external watch, nor other
//     untrusted external sources.
func ResidentLeaderSilentAllowed(
	callerResolved bool,
	logicalSessionID, mainSessionID, backgroundID string,
	leaders []string,
	directionLoaded, outsideDirection, untrustedSource bool,
	push, inbox string,
	hasDelivery, hasNewRunIf, runIfChanged bool,
) bool {
	if !callerResolved || untrustedSource {
		return false
	}
	if !IsResidentLeader(logicalSessionID, mainSessionID, backgroundID, leaders, directionLoaded, outsideDirection) {
		return false
	}
	if push != assistantwire.PushAsked {
		return false
	}
	if hasNewRunIf || runIfChanged || hasDelivery {
		return false
	}
	return inbox == InboxOff || inbox == InboxWorthy
}

type taskSummary struct {
	ID       string          `json:"id,omitempty"`
	Title    string          `json:"title,omitempty"`
	Schedule string          `json:"schedule,omitempty"`
	Enabled  bool            `json:"enabled"`
	Push     string          `json:"push,omitempty"`
	Inbox    string          `json:"inbox,omitempty"`
	Tier     string          `json:"tier,omitempty"`
	Until    string          `json:"until,omitempty"`
	Prompt   string          `json:"prompt,omitempty"`
	RunIf    json.RawMessage `json:"run_if,omitempty"`
}

// MarshalTaskSummary encodes a single task summary for a confirmation card.
func MarshalTaskSummary(id, title, schedule string, enabled bool, push, inbox, tier, until, prompt string, runIf json.RawMessage) json.RawMessage {
	raw, _ := json.Marshal(taskSummary{
		ID: id, Title: title, Schedule: schedule, Enabled: enabled,
		Push: push, Inbox: inbox, Tier: tier, Until: until, Prompt: prompt, RunIf: runIf,
	})
	return raw
}

// FormatToolInput marshals the confirmation card's structured ToolInput JSON.
func FormatToolInput(action string, candidate, previous json.RawMessage) json.RawMessage {
	payload := struct {
		Action   string          `json:"action"`
		Task     json.RawMessage `json:"task"`
		Previous json.RawMessage `json:"previous,omitempty"`
	}{
		Action:   action,
		Task:     candidate,
		Previous: previous,
	}
	raw, _ := json.Marshal(payload)
	return raw
}
