"""OneDrop Workflow SDK & Top-Level Await Runner (zero external dependencies)."""

import ast
import asyncio
import inspect
import json
import os
import sys
import traceback
from types import SimpleNamespace


class _OneDropFinished(BaseException):
    """Internal control-flow signal raised by finish() to exit a workflow cleanly."""


RESULT_SCHEMA = {
    "type": "object",
    "properties": {
        "headline": {"type": "string"},
        "metric": {"type": "string"},
        "summary": {"type": "array", "items": {"type": "string"}},
        "content": {"type": "string"},
        "output_files": {"type": "array", "items": {"type": "string"}},
        "links": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "label": {"type": "string"},
                    "value": {"type": "string"},
                },
                "required": ["label", "value"],
            },
        },
        "blocks": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "type": {"type": "string"},
                    "title": {"type": "string"},
                },
                "required": ["type"],
            },
        },
        "suggestions": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "drop": {"type": "string"},
                    "title": {"type": "string"},
                    "input": {"type": "string"},
                    "hint": {"type": "string"},
                    "why": {"type": "string"},
                    "confirm": {"type": "boolean"},
                },
                "required": ["drop", "title"],
            },
        },
    },
    "required": ["headline", "summary"],
}


class _RPCClient:
    def __init__(self, sock_path: str):
        self.sock_path = sock_path

    async def call_async(self, method: str, params: dict):
        reader, writer = await asyncio.open_unix_connection(self.sock_path)
        try:
            payload = json.dumps({"method": method, "params": params}, ensure_ascii=False) + "\n"
            writer.write(payload.encode("utf-8"))
            await writer.drain()
            raw = await reader.readline()
            if not raw:
                raise RuntimeError(f"onedrop RPC {method}: host closed connection")
            resp = json.loads(raw.decode("utf-8"))
            if resp.get("error"):
                raise RuntimeError(resp["error"])
            return resp.get("result")
        finally:
            writer.close()
            try:
                await writer.wait_closed()
            except Exception:
                pass

    def call_sync(self, method: str, params: dict):
        import socket

        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
            s.connect(self.sock_path)
            payload = json.dumps({"method": method, "params": params}, ensure_ascii=False) + "\n"
            s.sendall(payload.encode("utf-8"))
            buf = bytearray()
            while True:
                chunk = s.recv(65536)
                if not chunk:
                    break
                buf.extend(chunk)
                if b"\n" in chunk:
                    break
            if not buf:
                raise RuntimeError(f"onedrop RPC {method}: empty response")
            resp = json.loads(buf.decode("utf-8").splitlines()[0])
            if resp.get("error"):
                raise RuntimeError(resp["error"])
            return resp.get("result")


def _build_namespace(rpc: _RPCClient, ctx_data: dict) -> dict:
    input_ns = SimpleNamespace(
        kind=ctx_data.get("kind", "text"),
        files=list(ctx_data.get("files") or []),
        file=ctx_data.get("input_file", ""),
        text=ctx_data.get("input_text", ""),
        prev_output=ctx_data.get("prev_output", ""),
        prev_file=ctx_data.get("prev_file", ""),
        out_dir=ctx_data.get("out_dir", ""),
        work_dir=ctx_data.get("work_dir", ""),
        drop_dir=ctx_data.get("drop_dir", ""),
        references=[SimpleNamespace(name=r.get("name", ""), path=r.get("path", "")) for r in (ctx_data.get("references") or [])],
        summary=ctx_data.get("summary", ""),
        source=ctx_data.get("source", ""),
        params=dict(ctx_data.get("params") or {}),
        vars=dict(ctx_data.get("vars") or {}),
        registry_path=ctx_data.get("registry_path", ""),
        registry=[
            SimpleNamespace(
                id=r.get("id", ""),
                title=r.get("title", ""),
                description=r.get("description", ""),
                trigger=r.get("trigger", ""),
                kinds=list(r.get("kinds") or []),
                permission=r.get("permission", ""),
                path=r.get("path", ""),
            )
            for r in (ctx_data.get("registry") or [])
        ],
    )
    current_phase = [""]

    def phase(name: str):
        current_phase[0] = str(name)
        rpc.call_sync("phase", {"name": current_phase[0]})

    def log(*args):
        msg = " ".join(str(a) for a in args).strip()
        if msg:
            rpc.call_sync("log", {"text": msg})

    def agent(
        prompt: str,
        schema=None,
        engine=None,
        model=None,
        role=None,
        permission: str = "",
        keep_session=None,
        session=None,
        session_reset=None,
        cwd=None,
        timeout_sec: int = 120,
    ):
        async def _run():
            schema_str = ""
            if isinstance(schema, dict):
                schema_str = json.dumps(schema, ensure_ascii=False)
            elif isinstance(schema, str):
                schema_str = schema.strip()
            params = {
                "phase": current_phase[0],
                "prompt": str(prompt),
                "schema": schema_str,
                "engine": str(engine or ""),
                "model": str(model or ""),
                "role": str(role or ""),
                "permission": str(permission or ""),
                "session": str(session or ""),
                "session_reset": str(session_reset or ""),
                "cwd": str(cwd or ""),
                "timeout_sec": int(timeout_sec or 120),
            }
            if keep_session is not None:
                params["keep_session"] = bool(keep_session)
            return await rpc.call_async("agent", params)

        return _run()

    def shell(cmd: str, cwd=None, timeout_sec: int = 30):
        async def _run():
            return await rpc.call_async(
                "shell",
                {
                    "cmd": str(cmd),
                    "cwd": str(cwd or ""),
                    "timeout_sec": int(timeout_sec or 30),
                },
            )

        return _run()

    async def parallel(items, fn):
        items_list = list(items)
        if not items_list:
            return []
        tasks = [asyncio.create_task(_ensure_coro(fn(it))) for it in items_list]
        try:
            return await asyncio.gather(*tasks)
        except BaseException:
            for t in tasks:
                if not t.done():
                    t.cancel()
            await asyncio.gather(*tasks, return_exceptions=True)
            raise

    async def pipeline(items, fn):
        results = []
        for it in items:
            res = await _ensure_coro(fn(it))
            results.append(res)
        return results

    def finish(
        headline: str = "",
        metric: str = "",
        summary=None,
        content: str = "",
        output_files=None,
        links=None,
        blocks=None,
        suggestions=None,
    ):
        if isinstance(summary, str):
            summary = [summary] if summary.strip() else []
        elif summary is None:
            summary = []
        if isinstance(output_files, str):
            output_files = [output_files] if output_files.strip() else []
        elif output_files is None:
            output_files = []
        rpc.call_sync(
            "finish",
            {
                "headline": str(headline or ""),
                "metric": str(metric or ""),
                "summary": [str(x) for x in summary],
                "content": str(content or ""),
                "output_files": [str(x) for x in output_files],
                "links": list(links or []),
                "blocks": list(blocks or []),
                "suggestions": list(suggestions or []),
            },
        )
        raise _OneDropFinished()

    return {
        "__name__": "__onedrop_workflow__",
        "INPUT": input_ns,
        "RESULT_SCHEMA": RESULT_SCHEMA,
        "phase": phase,
        "log": log,
        "agent": agent,
        "shell": shell,
        "parallel": parallel,
        "pipeline": pipeline,
        "finish": finish,
        "os": os,
        "json": json,
        "asyncio": asyncio,
    }


async def _ensure_coro(val):
    if inspect.isawaitable(val):
        return await val
    return val


# ---------------------------------------------------------------------------
# Lightweight Shell Card Builders (`from onedrop_sdk import emit, table, ...`)
# Usable directly inside `engine: shell` scripts without hand-crafting JSON.
# ---------------------------------------------------------------------------


def get_var(key: str, default: str = "") -> str:
    """Read a global user variable from config.yaml `vars:` (`ONEDROP_VAR_<KEY>`)."""
    ident = "".join(ch if ch.isalnum() else "_" for ch in str(key).strip().upper()).strip("_")
    if not ident:
        return default
    val = os.environ.get(f"ONEDROP_VAR_{ident}", "")
    return val if val != "" else default


def get_registry() -> list:
    """Return installed enabled sibling nodes (`[{id, title, description, trigger, kinds, permission}, ...]`)."""
    raw = os.environ.get("ONEDROP_NEIGHBOR_NODES", "").strip()
    if not raw:
        return []
    try:
        parsed = json.loads(raw)
        return parsed if isinstance(parsed, list) else []
    except Exception:
        return []


def suggest(
    drop: str,
    title: str,
    *,
    input: str = "",
    hint: str = "",
    why: str = "",
    confirm: bool = False,
    auto: bool = False,
) -> dict:
    """Build a post-run next-step node suggestion pill for `emit(..., suggestions=[...])` or `finish(...)`."""
    item = {"drop": str(drop).strip(), "title": str(title).strip()}
    if input:
        item["input"] = str(input)
    if hint:
        item["hint"] = str(hint)
    if why:
        item["why"] = str(why)
    if confirm:
        item["confirm"] = True
    if auto:
        item["auto"] = True
    return item


def metric(label: str, value, tone: str = "", hint: str = "") -> dict:
    item = {"label": str(label), "value": str(value)}
    if tone:
        item["tone"] = str(tone)
    if hint:
        item["hint"] = str(hint)
    return item


def metrics_block(*items: dict) -> dict:
    flat = []
    for it in items:
        if isinstance(it, (list, tuple)):
            flat.extend(it)
        elif isinstance(it, dict):
            flat.append(it)
    return {"type": "metrics", "metrics": flat}


def callout(title: str, text: str = "", tone: str = "default") -> dict:
    return {"type": "callout", "tone": str(tone or "default"), "title": str(title), "text": str(text)}


def table(columns, rows) -> dict:
    norm_rows = []
    for r in rows:
        cells = []
        for c in r:
            if isinstance(c, dict):
                cells.append(c)
            elif isinstance(c, (list, tuple)) and len(c) >= 2:
                cells.append({"text": str(c[0]), "tone": str(c[1])})
            else:
                cells.append({"text": str(c)})
        norm_rows.append(cells)
    return {"type": "table", "columns": [str(x) for x in columns], "rows": norm_rows}


def kv(items) -> dict:
    norm = []
    if isinstance(items, dict):
        items = list(items.items())
    for it in items:
        if isinstance(it, dict):
            norm.append(it)
        elif isinstance(it, (list, tuple)) and len(it) >= 2:
            entry = {"key": str(it[0]), "value": str(it[1])}
            if len(it) >= 3 and isinstance(it[2], bool):
                entry["copy"] = it[2]
            norm.append(entry)
    return {"type": "kv", "items": norm}


def snippet(code: str, title: str = "", language: str = "text", copy: bool = True) -> dict:
    blk = {"type": "snippet", "language": str(language or "text"), "code": str(code), "copy": bool(copy)}
    if title:
        blk["title"] = str(title)
    return blk


def checklist(items) -> dict:
    norm = []
    for idx, it in enumerate(items):
        if isinstance(it, dict):
            norm.append(it)
        elif isinstance(it, (list, tuple)):
            entry = {"id": f"item-{idx+1}", "text": str(it[0]), "checked": bool(it[1]) if len(it) > 1 else False}
            if len(it) > 2 and it[2]:
                entry["hint"] = str(it[2])
            norm.append(entry)
        else:
            norm.append({"id": f"item-{idx+1}", "text": str(it), "checked": False})
    return {"type": "checklist", "checklist": norm}


def action(
    action_id: str,
    title: str = "",
    kind: str = "",
    drop: str = "",
    target: str = "",
    tone: str = "",
    confirm: bool = False,
) -> dict:
    item = {"id": str(action_id)}
    if title:
        item["title"] = str(title)
    if kind:
        item["kind"] = str(kind)
    if drop:
        item["drop"] = str(drop)
    if target:
        item["target"] = str(target)
    if tone:
        item["tone"] = str(tone)
    if confirm:
        item["confirm"] = True
    return item


def actions_block(*items: dict) -> dict:
    flat = []
    for it in items:
        if isinstance(it, (list, tuple)):
            flat.extend(it)
        elif isinstance(it, dict):
            flat.append(it)
    return {"type": "actions", "actions": flat}


def emit(
    headline: str,
    *,
    status: str = "pass",
    failure_reason: str = "",
    metric: str = "",
    summary=None,
    content: str = "",
    blocks=None,
    links=None,
    output_files=None,
    suggestions=None,
) -> None:
    if isinstance(summary, str):
        summary = [summary] if summary.strip() else []
    elif summary is None:
        summary = []
    if isinstance(output_files, str):
        output_files = [output_files] if output_files.strip() else []
    elif output_files is None:
        output_files = []
    payload = {
        "status": str(status or "pass"),
        "failure_reason": str(failure_reason or ""),
        "headline": str(headline or ""),
        "metric": str(metric or ""),
        "summary": [str(x) for x in summary],
        "content": str(content or ""),
        "output_files": [str(x) for x in output_files],
        "links": list(links or []),
        "blocks": list(blocks or []),
        "suggestions": list(suggestions or []),
    }
    sys.stdout.write(json.dumps(payload, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def main():
    if len(sys.argv) < 2:
        sys.stderr.write("usage: onedrop_sdk.py <workflow.py>\n")
        sys.exit(2)
    script_path = sys.argv[1]
    sock_path = os.environ.get("ONEDROP_RPC_SOCK", "")
    ctx_raw = os.environ.get("ONEDROP_WORKFLOW_CTX", "{}")
    if not sock_path:
        sys.stderr.write("missing ONEDROP_RPC_SOCK\n")
        sys.exit(2)

    rpc = _RPCClient(sock_path)
    ctx_data = json.loads(ctx_raw)
    ns = _build_namespace(rpc, ctx_data)
    ns["__file__"] = script_path

    with open(script_path, "r", encoding="utf-8") as f:
        src = f.read()

    code = compile(src, script_path, "exec", flags=ast.PyCF_ALLOW_TOP_LEVEL_AWAIT)
    try:
        res = eval(code, ns)
        if inspect.iscoroutine(res):
            asyncio.run(res)
    except _OneDropFinished:
        return
    except Exception:
        traceback.print_exc(file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
