import os
import sqlite3
import subprocess
import sys
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "yui_memory/skills/reflection/scripts/watermark.py"


def _run(home, *args):
    env = {**os.environ, "HERMES_HOME": str(home)}
    result = subprocess.run([sys.executable, str(SCRIPT), *args], env=env, capture_output=True, text=True, check=True)
    return result.stdout


def test_reads_each_yui_turn_once(tmp_path) -> None:
    with sqlite3.connect(tmp_path / "state.db") as db:
        db.execute("create table sessions (id text, source text)")
        db.execute("create table messages (session_id text, role text, content text, timestamp real)")
        db.executemany("insert into sessions values (?, ?)", [("s1", "yui"), ("s2", "cron")])
        db.executemany(
            "insert into messages values (?, ?, ?, ?)",
            [
                ("s1", "user", "<observation>\nsignal [ci @ 09:00]: build passed\n</observation>\nI like tea.", 1000.0),
                ("s1", "tool", "tool output", 1001.0),
                ("s1", "user", "<client_context>\nbody: standing\n</client_context>\nI like coffee.", 1001.5),
                ("s1", "assistant", "Noted.", 1002.5),
                ("s2", "user", "cron prompt", 1003.0),
            ],
        )

    assert _run(tmp_path, "read") == (
        "watermark: (none)\n"
        "\n=== session s1\n"
        "[1970-01-01T00:16:40+00:00] user: I like tea.\n[signal] ci: build passed\n"
        "[1970-01-01T00:16:41+00:00] user: I like coffee.\n"
        "[1970-01-01T00:16:42+00:00] assistant: Noted.\n"
        "\nlast: 1970-01-01T00:16:42.500000+00:00\n"
    )
    _run(tmp_path, "advance", "1970-01-01T00:16:42.500000+00:00")
    assert _run(tmp_path, "read") == (
        "watermark: 1970-01-01T00:16:42.500000+00:00\n\nlast: (no new messages)\n"
    )
