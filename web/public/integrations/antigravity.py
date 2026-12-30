#!/usr/bin/env python3
"""Send Antigravity CLI generation metadata to ai-usage from a Stop hook."""

import json
import re
import sqlite3
import subprocess
import sys
import time
import urllib.parse
import urllib.request
import uuid
from pathlib import Path


def varint(data, pos):
    value = 0
    for shift in range(0, 70, 7):
        byte = data[pos]
        pos += 1
        value |= (byte & 127) << shift
        if byte < 128:
            return value, pos
    raise ValueError("invalid varint")


def fields(data):
    """Read scalar protobuf fields without descending into unrelated messages."""
    pos, result = 0, {}
    while pos < len(data):
        tag, pos = varint(data, pos)
        number, wire = divmod(tag, 8)
        if wire == 0:
            result[number], pos = varint(data, pos)
        elif wire == 2:
            size, pos = varint(data, pos)
            result[number] = data[pos:pos + size]
            pos += size
        elif wire in (1, 5):
            pos += 8 if wire == 1 else 4
        else:
            raise ValueError("unsupported protobuf field")
        if pos > len(data):
            raise ValueError("truncated message")
    return result


def attribute(key, value):
    kind = "intValue" if isinstance(value, int) else "stringValue"
    return {"key": key, "value": {kind: str(value)}}


def duration_ns(data):
    parts = fields(data)
    seconds, nanos = parts.get(1, 0), parts.get(2, 0)
    if not isinstance(seconds, int) or not isinstance(nanos, int) or nanos >= 1_000_000_000:
        raise ValueError("invalid duration")
    return seconds * 1_000_000_000 + nanos


def git_context(cwd):
    if not isinstance(cwd, str) or not Path(cwd).is_absolute():
        return {}
    try:
        # Use local names only. Remote URLs may contain credentials.
        def git(*args):
            return subprocess.run(
                ["git", "-C", cwd, *args], capture_output=True,
                text=True, timeout=1, check=True,
            ).stdout.rstrip("\n")

        root, common = git("rev-parse", "--show-toplevel", "--git-common-dir").splitlines()
        git_dir = Path(cwd, common).resolve()
        repo = git_dir.parent.name if git_dir.name == ".git" else Path(root).name
        attrs = {"git.repository": repo}
        try:
            attrs["git.branch"] = git("symbolic-ref", "--quiet", "--short", "HEAD")
        except subprocess.CalledProcessError:
            pass  # Detached HEAD.
        return attrs
    except (OSError, ValueError, subprocess.SubprocessError):
        return {}


def hook_context(hook, config):
    attrs = {}
    root = hook.get("rootConversationId")
    if root:
        attrs["gen_ai.agent.name"] = "main" if root == hook["conversationId"] else "subagent"
    if config.get("include_git") is True:
        attrs.update(git_context(hook.get("cwd")))
    return attrs


def record(data, session, timestamp, context):
    # agy 1.6.6 GeneratorMetadata.chatModel. Never serialize the raw message.
    model = fields(fields(data)[1])
    usage = fields(model[4])
    for key in (2, 3, 4, 5, 9):
        count = usage.get(key, 0)
        if not isinstance(count, int) or count > 1_000_000_000:
            raise ValueError("invalid token count")
    if usage.get(9, 0) > usage.get(3, 0):
        raise ValueError("invalid thinking count")
    if not any(usage.get(k) for k in (2, 3, 4, 5)):
        return None
    if not model[19] or not usage[11]:
        raise ValueError("missing generation identity")
    attrs = {
        **context,
        "event.name": "antigravity.generation",
        "session.id": session,
        "request_id": usage[11].decode(),
        "model": model[19].decode(),
        "input_tokens": usage.get(2, 0),
        "output_tokens": usage.get(3, 0),
        "cache_creation_tokens": usage.get(4, 0),
        "cache_read_tokens": usage.get(5, 0),
        "reasoning_tokens": usage.get(9, 0),
    }
    label = model.get(21)
    if isinstance(label, bytes):
        match = re.search(rb"\((none|low|medium|high|xhigh|max)\)$", label, re.I)
        if match:
            attrs["effort"] = match[1].decode().lower()

    # Fields 11 and 12 cover start to first token and first token to completion.
    if isinstance(model.get(11), bytes) and isinstance(model.get(12), bytes):
        try:
            ms = (duration_ns(model[11]) + duration_ns(model[12])) // 1_000_000
            if 0 < ms <= 1_000_000_000:
                attrs["duration_ms"] = ms
        except (ValueError, TypeError, IndexError):
            pass
    return {"timeUnixNano": str(timestamp),
            "attributes": [attribute(k, v) for k, v in attrs.items()]}


def conversation_directory(home, hook, session):
    # ACP hosts can give each chat its own app data directory.
    transcript = hook.get("transcriptPath")
    if isinstance(transcript, str) and transcript:
        path = Path(transcript).expanduser()
        suffix = ("brain", session, ".system_generated", "logs", path.name)
        if (path.is_absolute() and path.name in ("transcript.jsonl", "transcript_full.jsonl")
                and path.parts[-len(suffix):] == suffix):
            return path.parents[len(suffix) - 1] / "conversations"
    return home / ".gemini/antigravity-cli/conversations"


def collect(state, directory, session, context):
    path = directory / (session + ".db")
    source = sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=1)
    try:
        with state:
            state.execute("BEGIN IMMEDIATE")
            row = state.execute("SELECT idx FROM positions WHERE session=?", (session,)).fetchone()
            last = row[0] if row else -1
            timestamp = time.time_ns()
            for idx, data in source.execute(
                    "SELECT idx, data FROM gen_metadata WHERE idx > ? ORDER BY idx", (last,)):
                try:
                    log = record(data, session, timestamp, context)
                except (KeyError, ValueError, IndexError, TypeError, AttributeError):
                    print("ai-usage: unsupported generation metadata", file=sys.stderr)
                    continue
                if log:
                    state.execute("INSERT INTO pending(log) VALUES (?)", (json.dumps(log),))
                last = idx
            state.execute("INSERT OR REPLACE INTO positions VALUES (?, ?)", (session, last))
    finally:
        source.close()


def flush(state, config):
    endpoint = config["endpoint"]
    url = urllib.parse.urlsplit(endpoint)
    if url.scheme != "https" and not (
            url.scheme == "http" and url.hostname in ("localhost", "127.0.0.1", "::1")):
        raise ValueError("use HTTPS for remote receivers")
    headers = {"Content-Type": "application/json"}
    if config.get("token"):
        headers["Authorization"] = "Bearer " + config["token"]
    # A slow receiver must not hold up the CLI indefinitely.
    opener = urllib.request.build_opener(NoRedirect)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        rows = state.execute("SELECT id,log FROM pending ORDER BY id LIMIT 100").fetchall()
        if not rows:
            return
        payload = {"resourceLogs": [{
            "resource": {"attributes": [attribute("service.name", "antigravity-cli")]},
            "scopeLogs": [{"logRecords": [json.loads(log) for _, log in rows]}],
        }]}
        req = urllib.request.Request(endpoint, json.dumps(payload).encode(), headers)
        with opener.open(req, timeout=2) as response:
            result = json.loads(response.read() or b"{}")
            if int((result.get("partialSuccess") or {}).get("rejectedLogRecords", 0)):
                raise ValueError("partial export")
        with state:
            state.execute("DELETE FROM pending WHERE id <= ?", (rows[-1][0],))


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def main():
    home = Path.home()
    folder = home / ".config/ai-usage"
    config = json.loads((folder / "antigravity.json").read_text())
    state = sqlite3.connect(folder / "antigravity.sqlite", timeout=1)
    try:
        state.execute("CREATE TABLE IF NOT EXISTS positions(session TEXT PRIMARY KEY, idx INTEGER)")
        state.execute("CREATE TABLE IF NOT EXISTS pending(id INTEGER PRIMARY KEY AUTOINCREMENT, log TEXT)")
        if sys.argv[1:] != ["--flush"]:
            hook = json.load(sys.stdin)
            session = str(uuid.UUID(hook["conversationId"]))
            directory = conversation_directory(home, hook, session)
            collect(state, directory, session, hook_context(hook, config))
        flush(state, config)
    finally:
        state.close()


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("ai-usage: export failed (" + type(error).__name__ + ")", file=sys.stderr)
        if sys.argv[1:] == ["--flush"]:
            sys.exit(1)
