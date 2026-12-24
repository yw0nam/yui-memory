"""Give one character an API key: add it to the server's env file and to the Hermes profile's .env."""

import argparse
import json
import os
import re
import secrets
from pathlib import Path

KEYS = "YUI_MEMORY_API_KEYS_JSON"


def read_lines(path: Path) -> list[str]:
    return path.read_text(encoding="utf-8").splitlines() if path.exists() else []


def name_of(line: str) -> str:
    return line.split("=", 1)[0].removeprefix("export ").strip()


def write_values(path: Path, values: dict[str, str]) -> None:
    path = path.resolve()
    kept = [line for line in read_lines(path) if name_of(line) not in values]
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_name(path.name + ".tmp")
    temp.unlink(missing_ok=True)
    with os.fdopen(os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w", encoding="utf-8") as out:
        out.write("\n".join([*kept, *(f"{k}={v}" for k, v in values.items())]) + "\n")
    os.replace(temp, path)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("character")
    parser.add_argument("profile_env", type=Path)
    parser.add_argument("--url", default="http://127.0.0.1:8090")
    parser.add_argument("--server-env", type=Path, default=Path.home() / ".yui-memory" / "server.env")
    args = parser.parse_args()
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]*", args.character):
        parser.error("character: use lowercase letters, digits, _ and -")

    raw = next((line for line in reversed(read_lines(args.server_env)) if name_of(line) == KEYS), f"{KEYS}=[]")
    bindings = json.loads(raw.split("=", 1)[1])
    key = next((b["key"] for b in bindings if b["character"] == args.character), None)
    if key is None:
        key = secrets.token_hex(32)
        bindings.append({"key": key, "character": args.character})
        write_values(args.server_env, {KEYS: json.dumps(bindings)})
    write_values(args.profile_env, {"YUI_MEMORY_URL": args.url, "YUI_MEMORY_API_KEY": key})
    print("server characters:", ", ".join(b["character"] for b in bindings))
    print("profile env:", args.profile_env)


if __name__ == "__main__":
    main()
