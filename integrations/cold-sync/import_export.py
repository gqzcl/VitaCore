#!/usr/bin/env python3
"""Import ChatGPT or Claude conversations into VitaCore, with a read-only preview."""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from http.client import HTTPException
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


DEFAULT_ENDPOINT = "http://127.0.0.1:8080/internal/ingest"
EPHEMERAL_TAG = re.compile(
    r"""</?vitacore_ephemeral(?:\s+(?:"[^"]*"|'[^']*'|[^"'<>])*)?\s*/?>""",
    re.IGNORECASE,
)


def strip_ephemeral(text):
    """Remove transient blocks, including nested blocks and unclosed tails."""
    chunks = []
    depth = start = 0
    for match in EPHEMERAL_TAG.finditer(text):
        tag = match.group()
        if depth == 0:
            if tag.startswith("</"):
                continue
            chunks.append(text[start:match.start()])
        if tag.startswith("</"):
            depth -= 1
        elif not tag.endswith("/>"):
            depth += 1
        start = match.end()
    if depth == 0:
        chunks.append(text[start:])
    return "".join(chunks)


def text_parts(parts):
    if not isinstance(parts, list):
        return ""
    texts = []
    for part in parts:
        if isinstance(part, dict) and part.get("type", "text") == "text":
            part = part.get("text")
        if isinstance(part, str) and part.strip():
            texts.append(part)
    return "\n".join(texts)


def chatgpt_messages(conversation):
    mapping = conversation.get("mapping")
    if not isinstance(mapping, dict):
        raise ValueError("expected a ChatGPT mapping object")

    branch = []
    seen = set()
    node_id = conversation.get("current_node")
    while node_id is not None:
        if not isinstance(node_id, str) or not isinstance(mapping.get(node_id), dict):
            raise ValueError("invalid node on the ChatGPT active branch")
        if node_id in seen:
            raise ValueError("cycle on the ChatGPT active branch")
        seen.add(node_id)
        node = mapping[node_id]
        branch.append(node.get("message"))
        node_id = node.get("parent")

    for message in reversed(branch):
        if not isinstance(message, dict):
            continue
        author = message.get("author")
        content = message.get("content")
        if isinstance(author, dict) and isinstance(content, dict):
            yield author.get("role"), text_parts(content.get("parts"))


def claude_messages(conversation):
    messages = conversation.get("chat_messages")
    if not isinstance(messages, list):
        raise ValueError("expected a Claude chat_messages array")
    for message in messages:
        if not isinstance(message, dict) or message.get("sender") not in ("human", "assistant"):
            continue
        role = "user" if message["sender"] == "human" else "assistant"
        text = message.get("text")
        if not isinstance(text, str) or not text.strip():
            text = message.get("content")
            if not isinstance(text, str):
                text = text_parts(text)
        yield role, text


def normalize(conversation, source, scope):
    if not isinstance(conversation, dict):
        raise ValueError("expected a conversation object")
    if source == "auto":
        if "mapping" in conversation and "chat_messages" not in conversation:
            source = "chatgpt"
        elif "chat_messages" in conversation and "mapping" not in conversation:
            source = "claude"
        else:
            raise ValueError("could not detect the archive source; use --source")

    messages, id_keys = {
        "chatgpt": (chatgpt_messages, ("id", "conversation_id")),
        "claude": (claude_messages, ("uuid", "id")),
    }[source]
    turns = []
    for role, text in messages(conversation):
        if role in ("user", "assistant"):
            cleaned = strip_ephemeral(text).strip()
            if cleaned:
                turns.append({"role": role, "content": cleaned})
    if not turns:
        return None

    source_id = next((conversation[key] for key in id_keys
                      if isinstance(conversation.get(key), str) and conversation[key].strip()), None)
    if source_id is None:
        content = json.dumps(turns, sort_keys=True).encode("ascii")
        source_id = "sha256:" + hashlib.sha256(content).hexdigest()

    return {
        "session_id": f"{source}:{source_id}",
        "scope_domain": scope,
        "channel": source,
        "turns": turns,
    }


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def submit(batch, args):
    payload = json.dumps(batch, ensure_ascii=False).encode("utf-8")
    if args.mode == "cli":
        subprocess.run(
            [args.pavo_bin, "ingest", "--stdin"], input=payload, check=True, timeout=30,
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
    else:
        headers = {"Content-Type": "application/json"}
        token = os.environ.get("PAVO_MEMORY_API_KEY", "")
        if token:
            headers["Authorization"] = f"Bearer {token}"
        request = Request(args.endpoint, data=payload, headers=headers, method="POST")
        with build_opener(NoRedirect()).open(request, timeout=10):
            pass


def nonnegative_int(value):
    number = int(value)
    if number < 0:
        raise argparse.ArgumentTypeError("must be zero or greater")
    return number


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--input", required=True, type=Path, help="path to conversations.json")
    parser.add_argument("--source", choices=("auto", "chatgpt", "claude"), default="auto")
    parser.add_argument("--scope", default="general", help="scope domain for imported turns")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--mode", choices=("dry-run", "cli", "http"), default="dry-run")
    mode.add_argument("--dry-run", dest="mode", action="store_const", const="dry-run")
    default_bin = "./bin/pavo" if os.access("./bin/pavo", os.X_OK) else "pavo"
    parser.add_argument("--pavo-bin", default=os.environ.get("PAVO_BIN") or default_bin)
    parser.add_argument("--endpoint", default=DEFAULT_ENDPOINT)
    parser.add_argument("--limit", type=nonnegative_int, help="maximum input conversations to read")
    args = parser.parse_args(argv)
    if not args.scope.strip():
        parser.error("--scope must be non-empty")
    if args.mode == "http":
        try:
            endpoint = urlsplit(args.endpoint)
            valid_endpoint = endpoint.scheme in ("http", "https") and endpoint.hostname
        except ValueError:
            valid_endpoint = False
        if not valid_endpoint:
            parser.error("--endpoint must be an HTTP or HTTPS URL")

    try:
        with args.input.open(encoding="utf-8-sig") as archive:
            conversations = json.load(archive)
    except (OSError, ValueError, RecursionError):
        print("Could not read the input as a UTF-8 JSON archive.", file=sys.stderr)
        return 1
    if not isinstance(conversations, list):
        print("Expected a top-level conversations array.", file=sys.stderr)
        return 1

    selected = conversations[:args.limit]
    batches = []
    for index, conversation in enumerate(selected, 1):
        try:
            batch = normalize(conversation, args.source, args.scope)
        except ValueError as error:
            print(f"Conversation {index}: {error}", file=sys.stderr)
            return 1
        if batch is not None:
            batches.append((index, batch))

    count = sum(len(batch["turns"]) for _, batch in batches)
    if args.mode == "dry-run":
        print(f"Dry run: {len(batches)} of {len(selected)} conversations, {count} turns ready to import.")
        return 0

    for sent, (index, batch) in enumerate(batches):
        try:
            submit(batch, args)
        except HTTPError as error:
            error.close()
            detail = f"HTTP {error.code}"
        except subprocess.CalledProcessError as error:
            detail = f"pavo exited with status {error.returncode}"
        except (HTTPException, URLError, OSError, ValueError, subprocess.TimeoutExpired):
            detail = f"{args.mode} request failed or timed out"
        else:
            continue
        print(f"Conversation {index}: {detail}. Previously submitted: {sent}.", file=sys.stderr)
        return 1

    print(f"Submitted {len(batches)} conversations, {count} turns via {args.mode}.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
