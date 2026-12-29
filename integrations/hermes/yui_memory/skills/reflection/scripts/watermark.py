"""Print the YUI conversation after the reflection watermark, or move the watermark.

read           messages after the watermark, then `last: <time>`
advance TIME   set the watermark to TIME (ISO 8601 with an offset)
"""

import argparse
import os
import re
import sqlite3
from datetime import datetime, timezone
from pathlib import Path

HOME = Path(os.environ["HERMES_HOME"])
MARK = HOME / "workspace" / "reflection" / "watermark"
EPOCH = datetime.fromtimestamp(0, timezone.utc)
# Stored messages carry either block name.
STATE_BLOCK = re.compile(r"<(observation|client_context)>.*?</\1>\s*", re.S)
SIGNAL = re.compile(r"^signal \[([^ \]]+)[^\]]*\]: (.*)$", re.M)
SIGNAL_CHARS = 400
QUERY = """
select m.timestamp, m.session_id, m.role, m.content
from messages m join sessions s on s.id = m.session_id
where s.source = 'yui' and m.role in ('user', 'assistant') and coalesce(m.content, '') != ''
order by m.timestamp
"""


def watermark():
    return datetime.fromisoformat(MARK.read_text().strip()) if MARK.exists() else EPOCH


def visible_text(content):
    signals = [
        f"[signal] {source}: {payload[:SIGNAL_CHARS]}"
        for block in STATE_BLOCK.finditer(content)
        for source, payload in SIGNAL.findall(block.group(0))
    ]
    return "\n".join([STATE_BLOCK.sub("", content).strip(), *signals]).strip()


def read():
    mark, last, session = watermark(), None, None
    print(f"watermark: {mark.isoformat() if mark != EPOCH else '(none)'}")
    db = sqlite3.connect(f"file:{HOME / 'state.db'}?mode=ro", uri=True)
    for timestamp, session_id, role, content in db.execute(QUERY):
        time = datetime.fromtimestamp(timestamp, mark.tzinfo)
        text = visible_text(content)
        if time <= mark or not text:
            continue
        if session_id != session:
            print(f"\n=== session {session_id}")
            session = session_id
        print(f"[{time.isoformat(timespec='seconds')}] {role}: {text}")
        last = time
    print(f"\nlast: {last.isoformat() if last else '(no new messages)'}")


def advance(value):
    time = datetime.fromisoformat(value)
    if time.tzinfo is None:
        raise SystemExit("TIME needs a UTC offset")
    MARK.parent.mkdir(parents=True, exist_ok=True)
    MARK.write_text(time.isoformat())
    print(f"watermark: {time.isoformat()}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("read")
    commands.add_parser("advance").add_argument("time")
    args = parser.parse_args()
    read() if args.command == "read" else advance(args.time)
