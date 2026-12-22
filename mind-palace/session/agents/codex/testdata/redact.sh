#!/usr/bin/env bash
# redact.sh SRC_DIR DST_DIR
#
# Copies the raw Codex recordings under SRC_DIR (rollouts/, hooks/, environment/)
# to DST_DIR with the machine- and account-specific values removed. Every file
# is JSON or JSONL; JSONL lines are re-serialized compactly in key order, which
# reproduces what codex-cli writes byte for byte, so only redacted values
# change. Text files (*.txt) get the plain string replacements only.
#
# Replaced:
#   $REDACT_SCRATCH (the scratch folder the sessions ran in)  -> /tmp/scratch
#   $HOME                                                      -> /home/user
#   $USER                                                      -> user
#   $(hostname)                                                -> host
#   creator_user_id, *account_id, *org_id, *email values       -> fixed placeholders
#   encrypted_content values, Fernet blobs ("gAAAAA..."),
#   JWTs ("eyJ..."), "sk-..." keys                             -> "<redacted:...>"
# Kept: session/thread/turn/call ids and timestamps (they are structure).
#
# Redaction shortens paths, so a forked rollout's
# session_meta.history_base.end_byte_offset (a byte offset into the parent
# rollout) is recomputed against the redacted parent when the parent is in
# DST_DIR; the original value is kept as end_byte_offset_unredacted.
set -euo pipefail
src=${1:?usage: redact.sh SRC_DIR DST_DIR}
dst=${2:?usage: redact.sh SRC_DIR DST_DIR}
export REDACT_HOME="${REDACT_HOME:-$HOME}"
export REDACT_USER="${REDACT_USER:-$USER}"
export REDACT_HOST="${REDACT_HOST:-$(hostname)}"
export REDACT_SCRATCH="${REDACT_SCRATCH:-}"
exec python3 -I - "$src" "$dst" <<'PY'
import json, os, re, sys

src, dst = sys.argv[1], sys.argv[2]
pairs = []
if os.environ["REDACT_SCRATCH"]:
    pairs.append((os.environ["REDACT_SCRATCH"].rstrip("/"), "/tmp/scratch"))
pairs += [
    (os.environ["REDACT_HOME"].rstrip("/"), "/home/user"),
    (os.environ["REDACT_HOST"], "host"),
    (os.environ["REDACT_USER"], "user"),
]
FERNET = re.compile(r"gAAAAA[A-Za-z0-9_\-=]{20,}")
JWT = re.compile(r"eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]*")
SKKEY = re.compile(r"\bsk-[A-Za-z0-9_\-]{20,}")
EMAIL = re.compile(r"[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}")

def text(s):
    for old, new in pairs:
        s = s.replace(old, new)
    s = FERNET.sub("<redacted:encrypted>", s)
    s = JWT.sub("<redacted:jwt>", s)
    s = SKKEY.sub("<redacted:key>", s)
    return EMAIL.sub("<redacted:email>", s)

def walk(v, key=""):
    k = key.lower()
    if isinstance(v, dict):
        return {text(kk): walk(vv, kk) for kk, vv in v.items()}
    if isinstance(v, list):
        return [walk(x, key) for x in v]
    if isinstance(v, str):
        if k == "encrypted_content":
            return "<redacted:encrypted>"
        if k == "creator_user_id":
            return "user-REDACTED"
        if k.endswith("account_id") or k.endswith("org_id") or k.endswith("organization_id"):
            return "00000000-0000-0000-0000-000000000000"
        if k == "email" or k.endswith("_email"):
            return "<redacted:email>"
        return text(v)
    return v

def dump(o):
    return json.dumps(o, separators=(",", ":"), ensure_ascii=False)

written = []
for root, _, files in os.walk(src):
    for name in sorted(files):
        ip = os.path.join(root, name)
        op = os.path.join(dst, os.path.relpath(ip, src))
        os.makedirs(os.path.dirname(op), exist_ok=True)
        raw = open(ip, encoding="utf-8").read()
        if name.endswith(".jsonl"):
            out = "".join(dump(walk(json.loads(l))) + "\n" for l in raw.splitlines() if l.strip())
        elif name.endswith(".json"):
            out = json.dumps(walk(json.loads(raw)), indent=2, ensure_ascii=False) + "\n"
        else:
            out = text(raw)
        open(op, "w", encoding="utf-8").write(out)
        written.append(op)

# Recompute history_base.end_byte_offset against the redacted parent rollout.
firsts = {}
for p in written:
    if p.endswith(".jsonl"):
        with open(p, encoding="utf-8") as f:
            first = json.loads(f.readline())
        if first.get("type") == "session_meta" and first["payload"].get("history_base") is None:
            firsts.setdefault(first["payload"]["id"], p)
for p in written:
    if not p.endswith(".jsonl"):
        continue
    lines = open(p, encoding="utf-8").read().splitlines(keepends=True)
    first = json.loads(lines[0])
    hb = first.get("payload", {}).get("history_base") if first.get("type") == "session_meta" else None
    if not hb or hb.get("thread_id") not in firsts:
        continue
    parent = open(firsts[hb["thread_id"]], encoding="utf-8").read().splitlines(keepends=True)
    n = sum(1 for l in parent if json.loads(l).get("ordinal", 0) < hb["end_ordinal_exclusive"])
    hb.setdefault("end_byte_offset_unredacted", hb["end_byte_offset"])
    hb["end_byte_offset"] = len("".join(parent[:n]).encode("utf-8"))
    lines[0] = dump(first) + "\n"
    open(p, "w", encoding="utf-8").write("".join(lines))
print(f"redacted {len(written)} files into {dst}")
PY
