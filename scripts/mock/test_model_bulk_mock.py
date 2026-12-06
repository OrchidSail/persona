"""The mock hub's Switch all models (MOCK_SWITCH_ALL=1, scripts/mock/model_bulk_mock.py): it changes the defaults,
and clears the conversations' own models only when the request says clear_conversation_picks."""
import unittest

import model_bulk_mock


class Reply:
    def __init__(self, lang="zh-Hans"):
        self.body, self.status = None, None
        self.headers = {"Accept-Language": lang}

    def send_json(self, body, status=200):
        self.body, self.status = body, status
        return True


class Req:
    def __init__(self, body=None):
        self._body = body

    def json(self):
        return self._body


def call(handler, body=None, lang="zh-Hans"):
    out = Reply(lang)
    handler(out, Req(body))
    return out.body


class ModelBulkMockTests(unittest.TestCase):
    def test_preview_lists_the_locks_with_role_source_time_and_launcher_change(self):
        bulk = model_bulk_mock.Bulk()
        preview = call(bulk.switch, {"provider": "launcher.codex", "dry_run": True, "clear_conversation_picks": True})
        picks = {p["session_id"]: p for p in preview["conversation_picks"]}
        self.assertEqual(picks["main-1"]["role"], "main")
        self.assertEqual(picks["lead-travel"]["role"], "supervisor")
        self.assertNotIn("role", picks["side-notes"])
        self.assertEqual(picks["main-1"]["source"], "switch")
        self.assertTrue(picks["main-1"]["picked_at"].endswith("Z"))
        self.assertTrue(picks["main-1"]["other_engine"])  # Claude Code can't continue on Codex
        self.assertNotIn("launcher_change", picks["main-1"])
        self.assertTrue(picks["lead-home"]["launcher_change"])  # another Codex launcher

    def test_switching_without_the_flag_keeps_the_locks(self):
        bulk = model_bulk_mock.Bulk()
        applied = call(bulk.switch, {"provider": "launcher.codex", "dry_run": False})
        self.assertEqual(applied["conversation_picks"], [])
        self.assertEqual(len(call(bulk.overrides)["conversation_picks"]), 4)
        # Following the new default, a conversation still on Claude Code would change launcher.
        after = {p["session_id"]: p for p in call(bulk.overrides)["conversation_picks"]}
        self.assertTrue(after["main-1"]["other_engine"])
        self.assertEqual(call(bulk.switch, {"provider": "launcher.codex", "dry_run": True})["purposes"], [])

    def test_switching_with_the_flag_and_reset_clear_them(self):
        bulk = model_bulk_mock.Bulk()
        applied = call(bulk.switch, {"provider": "launcher.codex", "dry_run": False, "clear_conversation_picks": True})
        self.assertEqual(len(applied["conversation_picks"]), 4)
        self.assertEqual(call(bulk.overrides)["conversation_picks"], [])
        bulk.reset_state()
        done = call(bulk.reset, {"clear_routine_overrides": True, "dry_run": False})
        self.assertEqual([r["task_id"] for r in done["routine_overrides"]], ["rt-brief"])
        self.assertEqual(len(call(bulk.overrides)["conversation_picks"]), 4)

    def test_the_purpose_is_named_in_the_request_language_as_the_hub_names_it(self):
        bulk = model_bulk_mock.Bulk()
        names = {lang: call(bulk.switch, {"provider": "launcher.codex", "dry_run": True}, lang=lang)["purposes"][0]["name"]
                 for lang in ("zh-Hans", "en", "ja")}
        self.assertEqual(names, {"zh-Hans": "对话默认值", "en": "Conversation defaults", "ja": "会話の既定値"})  # i18n-ignore


if __name__ == "__main__":
    unittest.main()
