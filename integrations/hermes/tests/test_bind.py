import json
import subprocess
import sys
from pathlib import Path

SCRIPT = (
    Path(__file__).resolve().parents[1]
    / "skills" / "yui-memory-install" / "scripts" / "bind.py"
)


def bind(tmp_path: Path, character: str, profile: str) -> tuple[list[dict], dict[str, str], str]:
    server, env = tmp_path / "server.env", tmp_path / f"{profile}.env"
    result = subprocess.run(
        [sys.executable, str(SCRIPT), character, str(env), "--server-env", str(server)],
        capture_output=True, text=True, check=True,
    )
    raw = server.read_text().split("YUI_MEMORY_API_KEYS_JSON=", 1)[1].splitlines()[0]
    values = dict(line.split("=", 1) for line in env.read_text().splitlines() if "=" in line)
    return json.loads(raw), values, result.stdout


def test_bind_gives_each_character_its_own_key(tmp_path: Path) -> None:
    (tmp_path / "a.env").write_text("OTHER=1\nYUI_MEMORY_API_KEY=stale")

    _, alice, printed = bind(tmp_path, "alice", "a")
    bindings, bob, _ = bind(tmp_path, "bob", "b")

    assert {b["character"]: b["key"] for b in bindings} == {
        "alice": alice["YUI_MEMORY_API_KEY"],
        "bob": bob["YUI_MEMORY_API_KEY"],
    }
    assert alice["YUI_MEMORY_API_KEY"] not in ("stale", bob["YUI_MEMORY_API_KEY"])
    assert alice["OTHER"] == "1"
    assert alice["YUI_MEMORY_URL"] == "http://127.0.0.1:8090"
    assert alice["YUI_MEMORY_API_KEY"] not in printed
    assert {p.stat().st_mode & 0o777 for p in tmp_path.iterdir()} == {0o600}


def test_bind_again_keeps_the_key(tmp_path: Path) -> None:
    first = bind(tmp_path, "alice", "a")
    assert bind(tmp_path, "alice", "a")[:2] == first[:2]


def test_bind_replaces_export_lines_and_follows_a_symlink(tmp_path: Path) -> None:
    real = tmp_path / "real.env"
    real.write_text("# note\nexport YUI_MEMORY_API_KEY=old\nYUI_MEMORY_API_KEY=older\n")
    (tmp_path / "a.env").symlink_to(real)

    bindings, _, _ = bind(tmp_path, "alice", "a")

    assert (tmp_path / "a.env").is_symlink()
    assert real.read_text().splitlines() == [
        "# note",
        "YUI_MEMORY_URL=http://127.0.0.1:8090",
        f"YUI_MEMORY_API_KEY={bindings[0]['key']}",
    ]
