# SPDX-License-Identifier: GPL-3.0-only
"""Synthetic cross-project queue fixture. Never loads Chat runtime configuration."""
import argparse
import asyncio
from contextlib import closing
from datetime import datetime, timezone
import json
from pathlib import Path
import sqlite3
import sys
from unittest.mock import patch

parser = argparse.ArgumentParser()
parser.add_argument("--chat-root", type=Path, required=True)
parser.add_argument("--state", type=Path, required=True)
parser.add_argument("--mode", choices=("seed", "crash", "run", "verify-partial", "verify"), required=True)
for name in ("bridge", "origin", "ca", "cert", "key", "cutoff"):
    parser.add_argument("--" + name, required=True)
a = parser.parse_args()
sys.path.insert(0, str(a.chat_root.resolve()))
from chat_erasure import ActivityGate, ErasureJournal, ErasureWorker, epoch_ns
from erasure_stores import ErasureStores
from player_feedback import PlayerFeedback
from pv_commands import PVClient
from remembered_facts import RememberedFacts
from scene_logging import SceneLog

SUBJECT = "123450987654321012"
OTHER = "987650123456789012"
a.state.mkdir(parents=True, exist_ok=True)
cutoff = epoch_ns(a.cutoff)
old, new = cutoff - 10 * 10**9, cutoff + 10**9

def stamp(ns):
    return datetime.fromtimestamp(ns / 10**9, timezone.utc).isoformat()

def snowflake(ns):
    return ((ns // 10**6) - 1420070400000) << 22

journal = ErasureJournal(a.state / "chat-erasure.sqlite3")
pv = PVClient(a.bridge, a.origin, a.ca, a.cert, a.key, a.state / "operations.sqlite3")
feedback = PlayerFeedback(a.state / "feedback.sqlite3")
facts = RememberedFacts(a.state / "facts.sqlite3")

if a.mode == "seed":
    log = SceneLog(a.state / "scenes", "production", "discord", journal=journal)
    log.prompt(snowflake(old), "Synthetic player", "C001", "ERASE_OLD_PROMPT", discord_user_id=SUBJECT)
    log.prompt(snowflake(old) + 1, "Other player", "C001", "KEEP_OTHER_PROMPT", discord_user_id=OTHER)
    log.dependencies = {SUBJECT: old, OTHER: old}
    log.model_request(snowflake(old) + 1, "C001", {"text": "ERASE_OLD_CONTEXT"})
    log.reply(snowflake(old) + 1, "C001", "Synthetic hunter", "ERASE_OLD_REPLY")
    log.prompt(snowflake(new), "Synthetic player", "C001", "KEEP_NEW_PROMPT", discord_user_id=SUBJECT)
    log.dependencies = {SUBJECT: new}
    log.reply(snowflake(new), "C001", "Synthetic hunter", "KEEP_NEW_REPLY")
    feedback.save([(stamp(old), "Synthetic player", "complaint", "neutral", "ERASE_OLD_FEEDBACK", SUBJECT)])
    with closing(sqlite3.connect(feedback.path)) as db, db:
        db.execute("UPDATE feedback SET state='closed'")
    feedback.save([(stamp(new), "Synthetic player", "feedback", "neutral", "KEEP_NEW_FEEDBACK", SUBJECT),
                   (stamp(old), "Other player", "feedback", "neutral", "KEEP_OTHER_FEEDBACK", OTHER)])
    pv.prepare(f"discord_{snowflake(old)}", SUBJECT, "PUT", "/players/me/nickname", b"ERASE_OLD_OPERATION", None)
    pv.prepare(f"discord_{snowflake(new)}", SUBJECT, "PUT", "/players/me/nickname", b"KEEP_NEW_OPERATION", None)
    print(json.dumps({"fixture": "seeded", "network_calls": 0}))
elif a.mode in ("crash", "run"):
    class SimulatedCrash(BaseException):
        pass

    async def no_export(channel, message):
        raise AssertionError("Synthetic test must never contact Discord")

    stores = ErasureStores(journal, ActivityGate(), a.state / "scenes", feedback, facts, pv,
                           lambda *_: None, no_export, lambda _: False)
    async def execute():
        if a.mode == "crash":
            # Erasure has already rewritten transcripts and feedback before this
            # operation-store boundary. BaseException bypasses retry/ack handling.
            with patch("erasure_stores.erase_operations", side_effect=SimulatedCrash):
                try:
                    await ErasureWorker(pv, stores).once()
                except SimulatedCrash:
                    return {"outcome": "simulated_crash_before_ack"}
                raise AssertionError("Fault injection was not reached")
        await ErasureWorker(pv, stores).once()
        return {"outcome": "worker_finished"}
    print(json.dumps(asyncio.run(execute())))
else:
    streams = {name: "\n".join(p.read_text(encoding="utf-8") for p in (a.state / "scenes").rglob(name))
               for name in ("user-prompts.jsonl", "agent-replies.jsonl", "model-requests.jsonl")}
    assert "ERASE_OLD_PROMPT" not in streams["user-prompts.jsonl"]
    assert "KEEP_OTHER_PROMPT" in streams["user-prompts.jsonl"]
    assert "KEEP_NEW_PROMPT" in streams["user-prompts.jsonl"]
    assert "ERASE_OLD_REPLY" not in streams["agent-replies.jsonl"]
    assert "KEEP_NEW_REPLY" in streams["agent-replies.jsonl"]
    assert "ERASE_OLD_CONTEXT" not in streams["model-requests.jsonl"]
    with closing(sqlite3.connect(feedback.path)) as db:
        rows = db.execute("SELECT original_text FROM feedback").fetchall()
        assert sorted(r[0] for r in rows) == ["KEEP_NEW_FEEDBACK", "KEEP_OTHER_FEEDBACK"]
    with closing(sqlite3.connect(pv.operation_db)) as db:
        operations = [r[0] for r in db.execute("SELECT body FROM operations")]
    with closing(sqlite3.connect(journal.path)) as db:
        states = [r[0] for r in db.execute("SELECT state FROM deliveries")]
    if a.mode == "verify-partial":
        assert b"ERASE_OLD_OPERATION" in operations and b"KEEP_NEW_OPERATION" in operations
        assert states == ["pending"]
    else:
        assert operations == [b"KEEP_NEW_OPERATION"]
        assert states == ["completed"]
        assert not journal.permitted(SUBJECT, old)
        assert journal.permitted(SUBJECT, new)
    print(json.dumps({"verified": a.mode, "other_user_preserved": True, "newer_activity_preserved": True}))
