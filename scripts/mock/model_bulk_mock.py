"""Switch all models in the mock hub (#22934), a domain of scripts/mock/mock_domains.py.

MOCK_SWITCH_ALL=1 answers the Switch all models endpoints of docs/assistant/model-config.md with made-up data: one
purpose to change, four conversations with a model of their own (the main conversation, two resident supervisors and
one other, each with who set it and when) and one scheduled task with its own model. Switch all models changes only
the defaults; it clears the conversations' own models only when the request says clear_conversation_picks, which the
preview always sends to list them. Nothing here reaches a real conversation. Without the switch the endpoints answer
404, as on an older hub.
"""
import copy
import datetime
import json
import os
import threading

HELP = ("MOCK_SWITCH_ALL=1  Settings › Model configuration › Switch all models (#22934): defaults to change, four "
        "conversations with a model of their own and a scheduled task, and Follow defaults again")

BEFORE = {"provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6"}
CODEX_WORK = {"provider": "launcher.codex-work", "provider_name": "Codex (work)", "model": "gpt-5.4"}

# (session, machine, title, role, source, hours ago, current)
PICKS = [
    ("main-1", "m1", "Persona", "main", "switch", 3, BEFORE),
    ("lead-travel", "m1", "Trip to Kyoto", "supervisor", "switch", 26, BEFORE),
    ("lead-home", "m2", "Home renovation", "supervisor", "app", 50, CODEX_WORK),
    ("side-notes", "m1", "Reading notes", "", "chat", 5, BEFORE),
]

ROUTINES = [{"task_id": "rt-brief", "title": "Morning brief", "current": dict(BEFORE)}]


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


def fresh_picks(now=None):
    """The conversations with a model of their own, as GET /model-config/overrides lists them."""
    now = now or datetime.datetime.now(datetime.timezone.utc)
    out = []
    for sid, machine, title, role, source, hours, current in PICKS:
        row = {"session_id": sid, "machine_id": machine, "title": title, "current": dict(current), "source": source,
               "picked_at": (now - datetime.timedelta(hours=hours)).strftime("%Y-%m-%dT%H:%M:%SZ")}
        if role:
            row["role"] = role
        out.append(row)
    return out


def engine(provider):
    """The kind of agent a launcher runs: launcher.codex-work is Codex."""
    return provider.removeprefix("launcher.").split("-")[0]


def marked(picks, followed):
    """picks, each saying what following `followed` does: another launcher of its own kind of agent (the hub's
    launcher_change), or another kind it is handed off to on its next message (other_engine)."""
    out = []
    for p in picks:
        row = copy.deepcopy(p)
        cur, nxt = row["current"].get("provider", ""), followed.get("provider", "")
        if cur and nxt and cur != nxt:
            row["other_engine" if engine(cur) != engine(nxt) else "launcher_change"] = True
        out.append(row)
    return out


class Bulk:
    """What the mock hub has: the defaults and what still has a model of its own."""

    def __init__(self):
        self.lock = threading.Lock()
        self.reset_state()

    def reset_state(self):
        self.followed = dict(BEFORE)
        self.picks = fresh_picks()
        self.routines = copy.deepcopy(ROUTINES)

    def overrides(self, h, req):
        with self.lock:
            return h.send_json({"conversation_picks": marked(self.picks, self.followed),
                                "routine_overrides": copy.deepcopy(self.routines)})

    def reset(self, h, req):
        body = req.json() or {}
        dry = bool(body.get("dry_run"))
        with self.lock:
            picks = marked(self.picks, self.followed) if body.get("clear_conversation_picks") else []
            routines = copy.deepcopy(self.routines) if body.get("clear_routine_overrides") else []
            if not dry:
                if body.get("clear_conversation_picks"):
                    self.picks = []
                if body.get("clear_routine_overrides"):
                    self.routines = []
        return h.send_json({"dry_run": dry, "applied": not dry, "conversation_picks": picks, "routine_overrides": routines})

    def switch(self, h, req):
        body = req.json() or {}
        dry = bool(body.get("dry_run"))
        target = target_of(body)
        lang = lang_of(h.headers.get("Accept-Language"))
        with self.lock:
            purposes = [] if self.followed == target else [
                {"purpose_id": "assistant", "name": purpose_name(lang, "assistant"), "before": dict(self.followed),
                 "after": dict(target)}]
            # A conversation's own model is listed (and, on apply, cleared) only when the request says so.
            picks = marked(self.picks, target) if body.get("clear_conversation_picks") else []
            routines = copy.deepcopy(self.routines) if body.get("clear_routine_overrides") else []
            if not dry:
                self.followed = dict(target)
                if body.get("clear_conversation_picks"):
                    self.picks = []
                if body.get("clear_routine_overrides"):
                    self.routines = []
        return h.send_json({"dry_run": dry, "applied": not dry, "target": target, "purposes": purposes, "tiers": [],
                            "skipped": [], "conversation_picks": picks, "routine_overrides": routines,
                            "rollback_available": True, "rollback_id": "" if dry else "rb-1"})


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_SWITCH_ALL") != "1":
        return
    bulk = Bulk()
    d.route("GET", "/api/v1/model-config/overrides", bulk.overrides)
    d.route("POST", "/api/v1/model-config/reset-overrides", bulk.reset)
    d.route("POST", "/api/v1/model-config/switch-all", bulk.switch)
    d.on_reset(bulk.reset_state)
