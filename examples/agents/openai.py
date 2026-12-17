#!/usr/bin/env python3
"""An agent for any OpenAI-style API: OpenAI, OpenRouter, Ollama, llama.cpp, ...

Its only tool is fixus, started without a shell, so there is nothing else it could run. In fixus.toml:

  agent = "/path/to/openai.py"
  agent_secrets = ["AGENT_API_KEY"]        # not needed for a local model
  [env]
  AGENT_URL = "http://127.0.0.1:11434/v1"
  AGENT_MODEL = "a model that can use tools"
"""
import json, os, shlex, subprocess, sys, urllib.request

TOOL = {"type": "function", "function": {
    "name": "fixus", "description": "Run one fixus command, such as: home logs jellyfin",
    "parameters": {"type": "object", "properties": {"args": {"type": "string"}}, "required": ["args"]}}}


def ask(messages):
    body = {"model": os.environ["AGENT_MODEL"], "messages": messages, "tools": [TOOL]}
    request = urllib.request.Request(os.environ["AGENT_URL"].rstrip("/") + "/chat/completions", json.dumps(body).encode(), {
        "Content-Type": "application/json", "Authorization": "Bearer " + os.environ.get("AGENT_API_KEY", "none")})
    with urllib.request.urlopen(request, timeout=600) as answer:
        return json.load(answer)["choices"][0]["message"]


def fixus(call):
    try:
        args = shlex.split(json.loads(call["function"]["arguments"])["args"])
    except (ValueError, KeyError, TypeError, AttributeError) as e:
        return f"bad arguments: {e}"
    args = args[1:] if args[:1] == ["fixus"] else args
    print("fixus", *args, file=sys.stderr)
    r = subprocess.run(["fixus", *args], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    return (r.stdout or f"(exit code {r.returncode})")[-30000:]


messages = [{"role": "user", "content": sys.stdin.read()}]
for _ in range(80):
    message = ask(messages)
    messages.append(message)
    if not message.get("tool_calls"):
        print(message.get("content") or "")
        break
    for call in message["tool_calls"]:
        messages.append({"role": "tool", "tool_call_id": call["id"], "content": fixus(call)})
else:
    sys.exit("no answer after 80 steps")
