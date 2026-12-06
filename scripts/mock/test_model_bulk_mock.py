"""The mock hub's Switch all models (MOCK_SWITCH_ALL=1, scripts/mock/model_bulk_mock.py): the preview lists the
conversations, an apply switches only the ones the request includes, and a batch switches back."""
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
    def __init__(self, body=None, match=None):
        self._body, self.match = body, match or {}

    def json(self):
        return self._body


def call(handler, body=None, match=None, lang="zh-Hans"):
    out = Reply(lang)
    handler(out, Req(body, match))
    return out


class ModelBulkMockTests(unittest.TestCase):
    def test_preview_lists_conversations_and_apply_without_them_switches_none(self):
        bulk = model_bulk_mock.Bulk()
        preview = call(bulk.switch, {"provider": "launcher.codex", "dry_run": True}).body
        self.assertTrue(preview["conversations_supported"])
        self.assertEqual([c["outcome"] for c in preview["conversations"]], ["ready", "ready", "unchanged"])
        self.assertEqual(preview["conversations"][0]["level"], "handoff")
        applied = call(bulk.switch, {"provider": "launcher.codex", "dry_run": False}).body
        self.assertEqual(applied["conversations"], [])
        self.assertNotIn("conversation_batch_id", applied)

    def test_the_purpose_is_named_in_the_request_language_as_the_hub_names_it(self):
        bulk = model_bulk_mock.Bulk()
        names = {lang: call(bulk.switch, {"provider": "launcher.codex", "dry_run": True}, lang=lang).body["purposes"][0]["name"]
                 for lang in ("zh-Hans", "en", "ja")}
        self.assertEqual(names, {"zh-Hans": "对话默认值", "en": "Conversation defaults", "ja": "会話の既定値"})  # i18n-ignore

    def test_apply_with_conversations_honours_exclusions_and_restores(self):
        bulk = model_bulk_mock.Bulk()
        applied = call(bulk.switch, {"provider": "launcher.codex", "dry_run": False, "include_conversations": True,
                                     "exclude_conversations": [{"machine_id": "m1", "session_id": "lead-travel"}]}).body
        self.assertEqual([c["outcome"] for c in applied["conversations"]], ["switched", "excluded", "unchanged"])
        batch = applied["conversation_batch_id"]
        self.assertEqual(call(bulk.batch, match={"batch": batch}).body["batch_id"], batch)
        back = call(bulk.restore, {"batch_id": batch}).body
        self.assertEqual(back["restore_of"], batch)
        self.assertEqual([c["session_id"] for c in back["conversations"]], ["main-1"])
        self.assertEqual(call(bulk.restore, {"batch_id": "nope"}).status, 404)


if __name__ == "__main__":
    unittest.main()
