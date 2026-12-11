package assistant

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	readonlyModeKey = "assistant.readonly_mode"
	readonlySandbox = "sandbox"
	readonlyPrompt  = "prompt"
)

func validReadonlyMode(mode string) bool {
	return mode == readonlySandbox || mode == readonlyPrompt
}

func readonlyModeOf(v Settings) string {
	if v.ReadonlyMode == readonlyPrompt {
		return readonlyPrompt
	}
	return readonlySandbox
}

// readonlyModeSetting is assistant.readonly_mode in persona_settings.
func (s *Service) readonlyModeSetting(actions []string) ownSetting {
	return s.modeSetting(readonlyModeKey, actions, readonlyModeOf, func(v *Settings) *string { return &v.ReadonlyMode },
		func(raw json.RawMessage) (mode string, err error) {
			if err = json.Unmarshal(raw, &mode); err != nil || !validReadonlyMode(mode) {
				return "", i18n.Err("assistant-profile.bad_readonly_mode")
			}
			return mode, nil
		}, func(l i18n.Lang, before, after string) string {
			return i18n.T(l, "assistant-settings_tool.change_readonly_mode", i18n.Args{"before": before, "after": after})
		}, func(mode string) string { return readonlyModeKey + " is " + mode + " for new task starts and retries" })
}

// modeSetting is a string setting of Settings that the owner changes on a card: of reads it, field is where it is
// saved, parse checks a new value, card says the change and applied what it did.
func (s *Service) modeSetting(key string, actions []string, of func(Settings) string, field func(*Settings) *string,
	parse func(json.RawMessage) (string, error), card func(l i18n.Lang, before, after string) string, applied func(string) string) ownSetting {
	set := func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
		after, err := parse(raw)
		if err != nil {
			return nil, err
		}
		before := of(s.settings(ctx))
		if after == before {
			return &ownChange{summary: key + " is unchanged"}, nil
		} else if s.store() == nil {
			return nil, fmt.Errorf("no database on this manager")
		}
		return &ownChange{cardText: func(l i18n.Lang) string { return card(l, before, after) }, apply: func(ctx context.Context) (string, error) {
			if _, err := s.updateSettings(ctx, func(v *Settings) error { *field(v) = after; return nil }); err != nil {
				return "", err
			}
			s.settingsChanged(ctx)
			return applied(after), nil
		}}, nil
	}
	return ownSetting{Setting: settings.ManagerEntry(key, actions), set: set,
		get: func(ctx context.Context) (string, error) { return of(s.settings(ctx)), nil }}
}

// orchestrationPolicySetting is assistant.orchestration_policy's persona_settings entry. A write of the retired
// model_led is not an error: it is stored as guided, and its card and result say so.
func (s *Service) orchestrationPolicySetting(actions []string) ownSetting {
	o := s.modeSetting(orchestrationPolicyKey, actions, orchestrationPolicyOf, func(v *Settings) *string { return &v.OrchestrationPolicy },
		settings.ValidateOrchestrationPolicyToolWrite, settings.OrchestrationPolicyCardText, settings.OrchestrationPolicyAppliedSummary)
	set := o.set
	o.set = func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
		ch, err := set(ctx, raw)
		if err != nil || ch == nil || settings.OrchestrationPolicyNotice(raw) == "" {
			return ch, err
		}
		ch.summary += settings.ModelLedRetiredToolNote
		if card := ch.cardText; card != nil {
			ch.cardText = func(l i18n.Lang) string { return card(l) + i18n.T(l, "assistant-settings_tool.model_led_retired_note") }
		}
		if apply := ch.apply; apply != nil {
			ch.apply = func(ctx context.Context) (string, error) {
				out, err := apply(ctx)
				return out + settings.ModelLedRetiredToolNote, err
			}
		}
		return ch, nil
	}
	return o
}
