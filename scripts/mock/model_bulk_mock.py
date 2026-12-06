"""Switch all models in the mock hub (#22934), a domain of scripts/mock/mock_domains.py.

MOCK_SWITCH_ALL=1 answers the Switch all models endpoints of docs/assistant/model-config.md with made-up data: one
purpose to change, the main conversation and two resident supervisors (one already on the target), and two task
Agents at work. The preview lists the conversations; an apply switches only those the request includes
(include_conversations, minus exclude_conversations) and reports each, and the batch can be switched back.
Nothing here reaches a real conversation. Without the switch the endpoints answer 404, as on an older hub.
"""
import json
import os
import threading

HELP = ("MOCK_SWITCH_ALL=1  Settings › Model configuration › Switch all models (#22934): a preview with the main "
        "conversation and two resident supervisors, an apply that switches only the included ones, and a batch restore")

BEFORE = {"provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6"}

CONVERSATIONS = [
    {"machine_id": "m1", "session_id": "main-1", "role": "main", "title": "Persona"},
    {"machine_id": "m1", "session_id": "lead-travel", "role": "supervisor", "title": "Trip to Kyoto"},
    {"machine_id": "m2", "session_id": "lead-home", "role": "supervisor", "title": "Home renovation"},
]


# The hub names a built-in use in the request's language (assistant-models name_<id>, server/internal/i18n): read the
# same files so the mock never shows a name the hub would not.
LOCALES = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "server", "internal", "i18n", "locales")


def lang_of(accept):
    """The hub language an Accept-Language header asks for: en, ja, else zh-Hans."""
    first = (accept or "").split(",")[0].strip().lower()
    return "en" if first.startswith("en") else "ja" if first.startswith("ja") else "zh-Hans"


def purpose_name(lang, purpose_id):
    """A built-in use's name as the hub gives it in lang."""
    with open(os.path.join(LOCALES, lang, "assistant-models.json"), encoding="utf-8") as f:
        return json.load(f)["name_" + purpose_id.replace(".", "_")]


def target_of(body):
    """The binding a request asks for, as the hub's preview names it."""
    provider = str(body.get("provider") or "launcher.codex")
    name = {"launcher.codex": "Codex", "launcher.claude": "Claude Code"}.get(provider, provider)
    out = {"provider": provider, "provider_name": name}
    if body.get("model"):
        out["model"] = str(body["model"])
    if body.get("effort"):
        out["effort"] = str(body["effort"])
    return out


class Bulk:
    """The batches an apply started, by id."""

    def __init__(self):
        self.lock = threading.Lock()
        self.batches = {}
        self.seq = 0

    def plan(self, target):
        rows = []
        for c in CONVERSATIONS:
            # The last supervisor already runs the target: nothing to switch there.
            before = dict(target) if c["session_id"] == "lead-home" else dict(BEFORE)
            row = dict(c, before=before, after=dict(target))
            if before == target:
                row["outcome"] = "unchanged"
            else:
                row.update(outcome="ready", launcher_change=before["provider"] != target["provider"])
                if row["launcher_change"]:
                    row["level"] = "handoff"
            rows.append(row)
        return rows

    def overrides(self, h, req):
        return h.send_json({"conversation_picks": [], "routine_overrides": []})

    def reset(self, h, req):
        body = req.json() or {}
        return h.send_json({"dry_run": bool(body.get("dry_run")), "applied": False,
                            "conversation_picks": [], "routine_overrides": []})

    def switch(self, h, req):
        body = req.json() or {}
        dry = bool(body.get("dry_run"))
        target = target_of(body)
        rows = self.plan(target)
        res = {"dry_run": dry, "applied": not dry, "target": target,
               "purposes": [{"purpose_id": "assistant", "name": purpose_name(lang_of(h.headers.get("Accept-Language")), "assistant"), "before": dict(BEFORE), "after": dict(target)}],
               "tiers": [], "skipped": [], "conversation_picks": [], "routine_overrides": [],
               "rollback_available": not dry, "conversations_supported": True, "active_agents": 2, "conversations": rows}
        if dry or not body.get("include_conversations"):
            if not dry:
                res["conversations"] = []
            return h.send_json(res)
        out = {(e.get("machine_id"), e.get("session_id")) for e in body.get("exclude_conversations") or []}
        for row in rows:
            if row["outcome"] == "unchanged":
                continue
            row["outcome"] = "excluded" if (row["machine_id"], row["session_id"]) in out else "switched"
        with self.lock:
            self.seq += 1
            batch = "batch-%d" % self.seq
            self.batches[batch] = {"batch_id": batch, "settled": True, "conversations": rows}
        res.update(conversation_batch_id=batch, conversations_settled=True)
        return h.send_json(res)

    def batch(self, h, req):
        with self.lock:
            found = self.batches.get(req.match["batch"])
        if not found:
            return h.send_json({"error": "no such batch"}, 404)
        return h.send_json(found)

    def restore(self, h, req):
        batch = str((req.json() or {}).get("batch_id") or "")
        with self.lock:
            found = self.batches.get(batch)
            if not found:
                return h.send_json({"error": "no such batch"}, 404)
            self.seq += 1
            back = "batch-%d" % self.seq
            rows = [dict(r, before=r["after"], after=r["before"], outcome="switched")
                    for r in found["conversations"] if r["outcome"] == "switched"]
            self.batches[back] = {"batch_id": back, "restore_of": batch, "settled": True, "conversations": rows}
            report = self.batches[back]
        return h.send_json(report)


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_SWITCH_ALL") != "1":
        return
    bulk = Bulk()
    d.route("GET", "/api/v1/model-config/overrides", bulk.overrides)
    d.route("POST", "/api/v1/model-config/reset-overrides", bulk.reset)
    d.route("POST", "/api/v1/model-config/switch-all", bulk.switch)
    d.route("GET", r"/api/v1/model-config/switch-all/conversations/(?P<batch>[^/]+)", bulk.batch)
    d.route("POST", "/api/v1/model-config/switch-all/restore-conversations", bulk.restore)
    d.on_reset(lambda: bulk.batches.clear())
