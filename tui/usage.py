# Runs INSIDE an agent container (piped to `python3 -`). Prints one JSON object
# with the account identity, login state, plan-limit utilisation and local token
# usage. The OAuth access token is only used to query the usage endpoint and is
# never printed: nothing secret leaves the container.
import datetime
import glob
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request

home = os.path.expanduser("~")
out = {"identity": {}, "auth": {}, "plan": {}, "limits": {}, "usage": {}}

try:
    r = subprocess.run(["claude-identity", "--json"], capture_output=True, text=True, timeout=10)
    out["identity"] = json.loads(r.stdout)
except Exception as e:  # noqa: BLE001
    out["identity"] = {"error": str(e)[:200]}

try:
    r = subprocess.run(["claude", "auth", "status", "--json"], capture_output=True, text=True, timeout=30)
    st = json.loads(r.stdout)
    out["auth"] = {k: v for k, v in st.items()
                   if isinstance(v, (str, int, float, bool, type(None)))
                   and not any(s in k.lower() for s in ("token", "secret", "key"))}
except Exception as e:  # noqa: BLE001
    out["auth"] = {"error": str(e)[:200]}

token = None
try:
    with open(os.path.join(home, ".claude", ".credentials.json")) as f:
        oauth = (json.load(f) or {}).get("claudeAiOauth") or {}
    token = oauth.get("accessToken")
    out["plan"] = {
        "subscriptionType": oauth.get("subscriptionType"),
        "rateLimitTier": oauth.get("rateLimitTier"),
        "expiresAt": oauth.get("expiresAt"),
    }
except (OSError, ValueError, AttributeError):
    pass

if "--limits" in sys.argv:
    expires = (out["plan"].get("expiresAt") or 0) / 1000
    if not token:
        out["limits"] = {"error": "not logged in"}
    elif expires and expires < time.time():
        out["limits"] = {"error": "token expired - start claude once to refresh"}
    else:
        req = urllib.request.Request(
            "https://api.anthropic.com/api/oauth/usage",
            headers={"Authorization": "Bearer " + token,
                     "anthropic-beta": "oauth-2025-04-20",
                     "Content-Type": "application/json",
                     "User-Agent": "claude-stack-tui"})
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                data = json.load(resp)
            out["limits"] = {k: {"utilization": v.get("utilization"), "resets_at": v.get("resets_at")}
                             for k, v in data.items()
                             if isinstance(v, dict) and v.get("utilization") is not None}
        except urllib.error.HTTPError as e:
            out["limits"] = {"error": "HTTP %d" % e.code}
        except Exception as e:  # noqa: BLE001
            out["limits"] = {"error": str(e)[:200]}
token = None

# Local token usage from Claude Code transcripts (~/.claude/projects/**/*.jsonl).
now = time.time()
windows = {"5h": 5 * 3600, "24h": 86400, "7d": 7 * 86400, "30d": 30 * 86400}
agg = {w: {"input": 0, "output": 0, "cacheWrite": 0, "cacheRead": 0, "messages": 0} for w in windows}
models, sessions, seen, last = {}, set(), set(), 0.0
for path in glob.iglob(os.path.join(home, ".claude", "projects", "**", "*.jsonl"), recursive=True):
    try:
        if now - os.path.getmtime(path) > windows["30d"]:
            continue
        with open(path, errors="replace") as f:
            for line in f:
                if '"usage"' not in line:
                    continue
                try:
                    d = json.loads(line)
                except ValueError:
                    continue
                msg = d.get("message") if isinstance(d, dict) else None
                u = msg.get("usage") if isinstance(msg, dict) else None
                if not isinstance(u, dict):
                    continue
                key = (msg.get("id"), d.get("requestId"))
                if key[0]:
                    if key in seen:
                        continue
                    seen.add(key)
                try:
                    t = datetime.datetime.fromisoformat(str(d.get("timestamp")).replace("Z", "+00:00")).timestamp()
                except ValueError:
                    continue
                age = now - t
                last = max(last, t)
                for w, span in windows.items():
                    if age <= span:
                        a = agg[w]
                        a["input"] += u.get("input_tokens") or 0
                        a["output"] += u.get("output_tokens") or 0
                        a["cacheWrite"] += u.get("cache_creation_input_tokens") or 0
                        a["cacheRead"] += u.get("cache_read_input_tokens") or 0
                        a["messages"] += 1
                if age <= windows["7d"]:
                    m = msg.get("model") or "?"
                    models[m] = models.get(m, 0) + (u.get("output_tokens") or 0)
                    sessions.add(d.get("sessionId") or path)
    except OSError:
        continue

out["usage"] = {"windows": agg, "models7d": models, "sessions7d": len(sessions),
                "lastActivity": int(last) if last else None}
print(json.dumps(out))
