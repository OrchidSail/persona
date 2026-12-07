package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
)

func directionPromptSettingKey(id string) string         { return settings.DirectionPromptKey(id) }
func directionPromptSettingID(key string) (string, bool) { return settings.DirectionPromptID(key) }

// directionOwnSettings adds the current directions to the ordinary settings catalog. Reads stay available to every
// assistant conversation; toolPersonaSettings enforces the main-only write boundary before dispatch.
func (s *Service) directionOwnSettings(ctx context.Context) []ownSetting {
	cfg := s.settings(ctx)
	ids := make([]string, 0, len(cfg.Leaders))
	for _, id := range cfg.Leaders {
		if id != "" && id != cfg.Main && s.directionOf(id) != nil {
			ids = append(ids, id)
		}
	}
	names := s.leaderNames(ctx, ids)
	out := make([]ownSetting, 0, len(ids))
	for _, id := range ids {
		id, name := id, names[id]
		if name == "" {
			name = id
		}
		out = append(out, ownSetting{Setting: settings.DirectionPromptEntry(id, name),
			cardTitle: func(l i18n.Lang) string {
				return i18n.T(l, "assistant-settings_tool.title_direction_prompt", i18n.Args{"name": name})
			},
			get: func(ctx context.Context) (string, error) {
				if d := s.directionOf(id); d != nil {
					return orNone(d.Notes), nil
				}
				return "", errNoDirection
			},
			set: func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
				return s.setDirectionPromptSetting(ctx, id, name, raw)
			},
		})
	}
	return out
}

func directionPromptEdit(before string, raw json.RawMessage) (string, error) {
	return settings.DirectionPromptEdit(before, raw, cleanDirectionNotes)
}

// setDirectionPromptSetting prepares a card against the exact notes_at read. Approval applies that same computed edit,
// not a fresh edit against newer text, and setCurrentDirectionNotes serializes Leaders changes and checks the baseline
// under the direction lock.
func (s *Service) setDirectionPromptSetting(ctx context.Context, id, name string, raw json.RawMessage) (*ownChange, error) {
	d := s.directionOf(id)
	if d == nil || !slices.Contains(s.settings(ctx).Leaders, id) {
		return nil, errNoDirection
	}
	before, beforeAt := d.Notes, d.NotesAt
	after, err := directionPromptEdit(before, raw)
	if err != nil {
		return nil, err
	}
	key := directionPromptSettingKey(id)
	if after == before {
		return &ownChange{summary: key + " is unchanged"}, nil
	}
	if s.store() == nil {
		return nil, errors.New("no database on this hub")
	}
	shownBefore, shownAfter := settings.ChangedExcerpt(before, after)
	return &ownChange{
		applyChecksProposal: true,
		preview:             &settingChangePreview{before: before, after: after},
		proposalDigest:      settingProposalDigest(key, "set", before, after),
		cardText: func(l i18n.Lang) string {
			return i18n.T(l, "assistant-settings_tool.change_direction_prompt", i18n.Args{
				"name": name, "before": clipped(l, shownBefore), "after": clipped(l, shownAfter),
			})
		},
		apply: func(ctx context.Context) (string, error) {
			saved, _, err := s.setCurrentDirectionNotes(ctx, id, after, &notesFrom{At: beforeAt})
			var changed *notesChanged
			switch {
			case errors.As(err, &changed), errors.Is(err, errNoDirection):
				return "", fmt.Errorf("%w: %v", approvalops.ErrStale, err)
			case err != nil:
				return "", err
			case settings.NoteSelfTunePrompt(ctx, key, before, saved): // a card-free change is journaled or undone
				if _, err := s.updateSettings(ctx, func(*Settings) error { return nil }); err != nil {
					_, _, _ = s.setCurrentDirectionNotes(ctx, id, before, nil)
					return "", fmt.Errorf("%w: the self-tune journal entry was not saved, so the prompt was restored: %v", approvalops.ErrNotApplied, err)
				}
			}
			return key + " updated; the lead takes it on its next idle send and new direction Agents receive it.", nil
		},
	}, nil
}
