#!/usr/bin/env python3
"""Deterministic validator for a OneDrop drop directory (~/.onedrop/drops/<id>/)."""

from __future__ import annotations

import ast
import os
import re
import subprocess
import sys
from typing import Optional

VALID_ENGINES = {"", "default", "shell", "claude", "codex", "grok", "agy", "workflow"}
VALID_MODES = {"", "quick", "verified"}
VALID_OUTPUTS = {"", "card", "sticky", "copy", "file"}
VALID_PERMS = {"", "readonly", "controlled", "full"}
VALID_SESSIONS = {"", "ephemeral", "keep", "continue"}
VALID_HISTORY = {"", "all", "latest"}
VALID_MISSED = {"", "skip", "run_once"}
VALID_NOTIFY = {"", "change", "alert", "always"}
VALID_STICKY_SIZE = {"", "mini", "compact", "wide", "board"}
VALID_STICKY_POS = {"", "top-right", "bottom-right", "top-left", "bottom-left", "right-center", "remember"}
VALID_STICKY_TAB = {"", "summary", "detail"}
VALID_CARD_PRESETS = {"", "auto", "dashboard", "reply", "briefing", "diff", "alert", "mini", "quote"}
VALID_CARD_BLOCKS = {
    "metrics", "bars", "table", "kv", "snippet", "links",
    "callout", "timeline", "checklist", "diff", "image", "actions", "markdown", "quote",
}
VALID_ACTION_KINDS = {"shell", "rerun", "run_drop", "copy", "copy_checked", "copy_unchecked", "open"}
VALID_LIVE_TRIGGERS = {"open", "interval", "manual"}
VALID_LIVE_PLACES = {"", "replace", "top", "bottom"}
FORBIDDEN_LIVE_BINARIES = {"claude", "codex", "grok", "agy", "antigravity"}
DURATION_RE = re.compile(r"^(?:(\d+(?:\.\d+)?)h)?(?:(\d+(?:\.\d+)?)m)?(?:(\d+(?:\.\d+)?)s)?(?:(\d+(?:\.\d+)?)ms)?$")
VALID_DAY_TOKENS = {
    "sun", "sunday", "mon", "monday", "tue", "tuesday", "wed", "wednesday",
    "thu", "thursday", "fri", "friday", "sat", "saturday",
    "daily", "everyday", "weekday", "weekdays", "workday", "workdays", "weekend", "weekends",
}
HARDCODED_USER_PATH_RE = re.compile(r"(?:^|[\s\"'])(/Users/[^/\s\"']+|/home/[^/\s\"']+)")
UNQUOTED_TEMPLATE_SCALAR_RE = re.compile(r"^[a-zA-Z0-9_-]+\s*:\s*\{\{")


def fail(errors: list[str]) -> int:
    for e in errors:
        sys.stderr.write(f"FAIL: {e}\n")
    return 1


def strip_inline_comment(val: str) -> str:
    in_single = False
    in_double = False
    for i, ch in enumerate(val):
        if ch == "'" and not in_double:
            in_single = not in_single
        elif ch == '"' and not in_single:
            in_double = not in_double
        elif ch == "#" and not in_single and not in_double:
            if i == 0 or val[i - 1].isspace():
                return val[:i].strip()
    return val.strip()


def parse_frontmatter(raw: str) -> tuple[str, str]:
    norm = raw.replace("\r\n", "\n").strip()
    if not norm.startswith("---\n"):
        raise ValueError("DROP.md must start with YAML frontmatter (---)")
    rest = norm[4:]
    idx = rest.find("\n---")
    if idx < 0:
        raise ValueError("DROP.md frontmatter missing closing ---")
    fm = rest[:idx]
    body = rest[idx + 4 :].strip()
    return fm, body


def _parse_yaml_scalar_or_list(raw: str):
    v = raw.strip()
    if v.startswith("[") and v.endswith("]"):
        return [x.strip().strip("\"'") for x in v[1:-1].split(",") if x.strip()]
    return v.strip("\"'")


def _parse_duration_seconds(raw: str) -> Optional[float]:
    s = raw.strip().lower()
    if not s:
        return None
    m = DURATION_RE.match(s)
    if not m or not any(m.groups()):
        return None
    h, mins, sec, ms = (float(g) if g else 0.0 for g in m.groups())
    return h * 3600.0 + mins * 60.0 + sec + ms / 1000.0


def parse_simple_yaml(fm: str) -> dict:
    """Use PyYAML if installed; otherwise parse nested sections cleanly."""
    try:
        import yaml  # type: ignore

        data = yaml.safe_load(fm)
        return data if isinstance(data, dict) else {}
    except ImportError:
        pass

    data: dict = {}
    section = ""
    cur_sub = ""
    for line in fm.splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        indent = len(line) - len(line.lstrip(" "))
        stripped = strip_inline_comment(line.strip())
        if not stripped:
            continue
        if indent == 0:
            section = ""
            cur_sub = ""
            if ":" in stripped:
                k, v = stripped.split(":", 1)
                k = k.strip()
                v = v.strip().strip("\"'")
                if v == "":
                    section = k
                    data[k] = [] if k in {"card_blocks", "relays", "live_blocks"} else {}
                else:
                    if k == "card_blocks" and v.startswith("[") and v.endswith("]"):
                        data[k] = _parse_yaml_scalar_or_list(stripped.split(":", 1)[1].strip())
                    else:
                        data[k] = v
        elif section == "card_blocks" and indent >= 2 and stripped.startswith("- "):
            item = stripped[2:].strip().strip("\"'")
            if isinstance(data.get("card_blocks"), list) and item:
                data["card_blocks"].append(item)
        elif section in {"relays", "live_blocks"} and indent >= 2:
            if stripped.startswith("- "):
                entry: dict = {}
                rest_item = stripped[2:].strip()
                if ":" in rest_item:
                    rk, rv = rest_item.split(":", 1)
                    entry[rk.strip()] = _parse_yaml_scalar_or_list(rv)
                if isinstance(data.get(section), list):
                    data[section].append(entry)
            elif ":" in stripped and isinstance(data.get(section), list) and data[section]:
                rk, rv = stripped.split(":", 1)
                data[section][-1][rk.strip()] = _parse_yaml_scalar_or_list(rv)
        elif section in {"watch", "sticky", "match"} and indent >= 2 and ":" in stripped:
            k, v = stripped.split(":", 1)
            if isinstance(data.get(section), dict):
                data[section][k.strip()] = v.strip().strip("\"'")
        elif section in {"agents", "actions"}:
            if indent == 2 and stripped.endswith(":"):
                cur_sub = stripped[:-1].strip()
                data[section][cur_sub] = {}
            elif indent >= 4 and cur_sub and ":" in stripped:
                k, v = stripped.split(":", 1)
                data[section][cur_sub][k.strip()] = v.strip().strip("\"'")
    return data


def validate_session_policy(session_val: str, reset_val: str, prefix: str, errors: list[str]) -> None:
    s = session_val.strip().lower()
    if s not in VALID_SESSIONS:
        errors.append(f"{prefix}invalid session {s!r}; allowed: ephemeral, keep, continue")
    r = reset_val.strip().lower()
    if r and r not in {"never", "daily", "weekly"}:
        if not r.isdigit() or int(r) <= 0:
            errors.append(f"{prefix}invalid session_reset {r!r}; allowed: never, daily, weekly, or positive integer")


def validate_watch_at(spec: str, errors: list[str]) -> None:
    for clause in spec.split(";"):
        clause = clause.strip()
        if not clause:
            continue
        toks = clause.split()
        if len(toks) == 1:
            time_spec = toks[0]
        elif len(toks) == 2:
            for dtok in toks[0].lower().split(","):
                if dtok.strip() not in VALID_DAY_TOKENS:
                    errors.append(f"invalid watch.at day {dtok!r}")
            time_spec = toks[1]
        else:
            errors.append(f"invalid watch.at clause {clause!r}")
            continue
        for hm in time_spec.split(","):
            m = re.match(r"^(\d{1,2}):(\d{2})$", hm.strip())
            if not m or not (0 <= int(m.group(1)) <= 23 and 0 <= int(m.group(2)) <= 59):
                errors.append(f"invalid watch.at time {hm!r} (want HH:MM)")


def validate_drop_dir(drop_dir: str) -> list[str]:
    errors: list[str] = []
    drop_dir = os.path.abspath(os.path.expanduser(drop_dir))
    if not os.path.isdir(drop_dir):
        return [f"directory does not exist: {drop_dir}"]

    drop_md = os.path.join(drop_dir, "DROP.md")
    if not os.path.isfile(drop_md):
        return [f"missing DROP.md in {drop_dir}"]

    raw = open(drop_md, "r", encoding="utf-8").read()
    try:
        fm_raw, body = parse_frontmatter(raw)
    except ValueError as e:
        return [str(e)]

    for lineno, line in enumerate(fm_raw.splitlines(), start=2):
        stripped = strip_inline_comment(line.strip())
        if UNQUOTED_TEMPLATE_SCALAR_RE.match(stripped):
            errors.append(f"frontmatter line {lineno}: YAML scalar starting with '{{{{' must be quoted: {stripped!r}")

    meta = parse_simple_yaml(fm_raw)
    cwd_val = str(meta.get("cwd", "")).strip()
    if cwd_val and HARDCODED_USER_PATH_RE.search(cwd_val):
        errors.append(f"cwd hardcodes personal user path {cwd_val!r}; use \"{{{{vars.<key>}}}}\" from ~/.onedrop/config.yaml")
    name = str(meta.get("name", "")).strip()
    if name and not re.match(r"^[a-z0-9][a-z0-9_-]*$", name):
        errors.append(f"name must be kebab-case, got {name!r}")

    engine = str(meta.get("engine", "")).strip().lower()
    if engine not in VALID_ENGINES:
        errors.append(f"invalid engine {engine!r}; allowed: {sorted(VALID_ENGINES - {''})}")

    mode = str(meta.get("mode", "")).strip().lower()
    if mode not in VALID_MODES:
        errors.append(f"invalid mode {mode!r}; allowed: quick, verified")

    output = str(meta.get("output", "")).strip().lower()
    if output not in VALID_OUTPUTS:
        errors.append(f"invalid output {output!r}; allowed: card, sticky, copy, file")

    perm = str(meta.get("permission", "")).strip().lower()
    if perm not in VALID_PERMS:
        errors.append(f"invalid permission {perm!r}; allowed: readonly, controlled, full")

    confirm_policy = str(meta.get("confirm_policy", "")).strip().lower()
    if confirm_policy not in {"", "always", "agent", "never"}:
        errors.append(f"invalid confirm_policy {confirm_policy!r}; allowed: always, agent, never")

    relays = meta.get("relays")
    if relays is not None:
        if not isinstance(relays, list):
            errors.append("relays must be a list of {drop, when?, return?} mappings")
        else:
            for idx, r_item in enumerate(relays):
                if not isinstance(r_item, dict):
                    errors.append(f"relays[{idx}] must be an object with 'drop'")
                    continue
                r_drop = str(r_item.get("drop", "")).strip()
                if not r_drop or not re.match(r"^[a-z0-9][a-z0-9_-]*$", r_drop):
                    errors.append(f"relays[{idx}].drop must be non-empty kebab-case, got {r_drop!r}")
                elif name and r_drop == name:
                    errors.append(f"relays[{idx}].drop cannot reference self ({name!r})")
                if "return" in r_item and r_item.get("return") is not None:
                    rv = r_item.get("return")
                    if not isinstance(rv, bool) and str(rv).strip().lower() not in {"true", "false"}:
                        errors.append(f"relays[{idx}].return must be boolean (true|false), got {rv!r}")

    validate_session_policy(str(meta.get("session", "")), str(meta.get("session_reset", "")), "", errors)
    hist_val = str(meta.get("history", "")).strip().lower()
    if hist_val not in VALID_HISTORY:
        errors.append(f"invalid history {hist_val!r}; allowed: all, latest")

    agents = meta.get("agents")
    if isinstance(agents, dict):
        for role, cfg in agents.items():
            if not isinstance(cfg, dict):
                errors.append(f"agents.{role} must be a mapping")
                continue
            ae = str(cfg.get("engine", "")).strip().lower()
            if ae and ae not in {"claude", "codex", "grok", "agy"}:
                errors.append(f"agents.{role}.engine invalid: {ae!r}")
            validate_session_policy(
                str(cfg.get("session", "")),
                str(cfg.get("session_reset", "")),
                f"agents.{role}: ",
                errors,
            )

    watch = meta.get("watch")
    if isinstance(watch, dict):
        at_val = str(watch.get("at", "")).strip()
        if at_val:
            validate_watch_at(at_val, errors)
        cron_val = str(watch.get("cron", "")).strip()
        if cron_val and len(cron_val.split()) != 5:
            errors.append(f"watch.cron must have 5 fields, got {cron_val!r}")
        missed_val = str(watch.get("missed", "")).strip().lower()
        if missed_val not in VALID_MISSED:
            errors.append(f"invalid watch.missed {missed_val!r}; allowed: skip, run_once")
        notify_val = str(watch.get("notify_on", "")).strip().lower()
        if notify_val not in VALID_NOTIFY:
            errors.append(f"invalid watch.notify_on {notify_val!r}; allowed: change, alert, always")

    sticky = meta.get("sticky")
    if isinstance(sticky, dict):
        sz = str(sticky.get("size", "")).strip().lower()
        if sz not in VALID_STICKY_SIZE:
            errors.append(f"invalid sticky.size {sz!r}; allowed: mini, compact, wide, board")
        pos = str(sticky.get("position", "")).strip().lower()
        if pos not in VALID_STICKY_POS:
            errors.append(f"invalid sticky.position {pos!r}; allowed: {sorted(VALID_STICKY_POS - {''})}")
        tab = str(sticky.get("default_tab", "")).strip().lower()
        if tab not in VALID_STICKY_TAB:
            errors.append(f"invalid sticky.default_tab {tab!r}; allowed: summary, detail")

    card_preset = str(meta.get("card", "")).strip().lower()
    if card_preset not in VALID_CARD_PRESETS:
        errors.append(f"invalid card {card_preset!r}; allowed: auto, dashboard, reply, briefing, diff, alert, mini, quote")
    if "suggest_next" in meta and meta.get("suggest_next") is not None:
        sn = meta.get("suggest_next")
        if not isinstance(sn, bool) and str(sn).strip().lower() not in {"true", "false"}:
            errors.append(f"suggest_next must be a boolean (true|false), got {sn!r}")
    card_blocks = meta.get("card_blocks")
    if isinstance(card_blocks, list):
        for blk in card_blocks:
            bt = str(blk).strip().lower()
            if bt and bt not in VALID_CARD_BLOCKS:
                errors.append(f"invalid card_blocks item {bt!r}")
    actions = meta.get("actions")
    if isinstance(actions, dict):
        for aid, cfg in actions.items():
            if not isinstance(cfg, dict):
                errors.append(f"actions.{aid} must be an object")
                continue
            ak = str(cfg.get("kind", "")).strip().lower()
            if ak == "" and str(cfg.get("command", "")).strip():
                ak = "shell"
            if ak not in VALID_ACTION_KINDS:
                errors.append(f"actions.{aid} invalid kind {ak!r}")
            elif ak == "shell" and not str(cfg.get("command", "")).strip():
                errors.append(f"actions.{aid} (kind=shell) requires non-empty command")
            elif ak == "shell" and HARDCODED_USER_PATH_RE.search(str(cfg.get("command", ""))):
                errors.append(
                    f"actions.{aid}.command hardcodes personal user path; place scripts in scripts/ (auto on PATH) or use {{{{vars.<key>}}}}"
                )
            elif ak == "run_drop" and not str(cfg.get("drop", "")).strip():
                errors.append(f"actions.{aid} (kind=run_drop) requires drop")

    live_blocks = meta.get("live_blocks")
    if live_blocks is not None:
        if not isinstance(live_blocks, list):
            errors.append("live_blocks must be a list of slot mappings")
        else:
            seen_live_ids: set[str] = set()
            real_drop_dir = os.path.realpath(drop_dir)
            for idx, lb in enumerate(live_blocks):
                if not isinstance(lb, dict):
                    errors.append(f"live_blocks[{idx}] must be an object")
                    continue
                lid = str(lb.get("id", "")).strip()
                if not lid or not re.match(r"^[a-z0-9][a-z0-9_-]*$", lid):
                    errors.append(f"live_blocks[{idx}].id must match ^[a-z0-9][a-z0-9_-]*$, got {lid!r}")
                    continue
                if lid in seen_live_ids:
                    errors.append(f"duplicate live_blocks.id {lid!r}")
                seen_live_ids.add(lid)

                blocks_val = lb.get("blocks")
                if not isinstance(blocks_val, list) or not blocks_val:
                    errors.append(f"live_blocks[{lid}].blocks must be a non-empty list")
                else:
                    for b in blocks_val:
                        bt = str(b).strip().lower()
                        if bt and bt not in VALID_CARD_BLOCKS:
                            errors.append(f"live_blocks[{lid}] invalid block type {bt!r}")

                src = str(lb.get("source", "")).strip()
                if not src:
                    errors.append(f"live_blocks[{lid}] requires relative source script")
                elif os.path.isabs(src) or src.startswith("~") or any(ch in src for ch in " \t;|&$`"):
                    errors.append(f"live_blocks[{lid}].source must be a drop-local relative script path, got {src!r}")
                elif os.path.basename(src).lower() in FORBIDDEN_LIVE_BINARIES:
                    errors.append(f"live_blocks[{lid}].source cannot invoke an LLM CLI ({src!r})")
                else:
                    norm_rel = os.path.normpath(src)
                    if norm_rel in {".", ".."} or norm_rel.startswith(".." + os.sep):
                        errors.append(f"live_blocks[{lid}].source escapes drop dir: {src!r}")
                    else:
                        cand = os.path.realpath(os.path.join(real_drop_dir, norm_rel))
                        if not cand.startswith(real_drop_dir + os.sep):
                            errors.append(f"live_blocks[{lid}].source escapes drop dir: {src!r}")
                        elif not os.path.isfile(cand):
                            errors.append(f"live_blocks[{lid}].source does not exist: {src}")
                        elif not os.access(cand, os.X_OK):
                            errors.append(f"live_blocks[{lid}].source not executable (chmod +x): {src}")

                trigs = lb.get("trigger")
                if trigs is None:
                    trigs_norm = ["open", "manual"]
                elif not isinstance(trigs, list) or not trigs:
                    errors.append(f"live_blocks[{lid}].trigger must be a non-empty list of open|interval|manual")
                    trigs_norm = []
                else:
                    trigs_norm = []
                    for tr in trigs:
                        t_val = str(tr).strip().lower()
                        if t_val not in VALID_LIVE_TRIGGERS:
                            errors.append(f"live_blocks[{lid}] invalid trigger {t_val!r}; allowed: open, interval, manual")
                        elif t_val not in trigs_norm:
                            trigs_norm.append(t_val)

                iv_raw = str(lb.get("interval", "")).strip()
                if "interval" in trigs_norm and not iv_raw:
                    errors.append(f"live_blocks[{lid}] trigger 'interval' requires interval >= 5s")
                elif iv_raw:
                    sec = _parse_duration_seconds(iv_raw)
                    if sec is None or sec < 5.0:
                        errors.append(f"live_blocks[{lid}].interval {iv_raw!r} must parse to >= 5s")

                if "timeout_sec" in lb and lb.get("timeout_sec") is not None and str(lb.get("timeout_sec")).strip() != "":
                    try:
                        tsec = int(str(lb.get("timeout_sec")).strip())
                        if tsec <= 0 or tsec > 30:
                            errors.append(f"live_blocks[{lid}].timeout_sec must be in 1..30, got {tsec}")
                    except ValueError:
                        errors.append(f"live_blocks[{lid}].timeout_sec must be an integer, got {lb.get('timeout_sec')!r}")

                place = str(lb.get("place", "")).strip().lower()
                if place not in VALID_LIVE_PLACES:
                    errors.append(f"live_blocks[{lid}].place invalid {place!r}; allowed: replace, top, bottom")

    if mode == "verified":
        if not re.search(r"(?m)^-\s*\[V\d+\]", body):
            errors.append("mode: verified requires at least one `- [V1] ...` item in ## Verification")

    # Check scripts/
    scripts_dir = os.path.join(drop_dir, "scripts")
    wf_py = os.path.join(scripts_dir, "workflow.py")
    run_script = str(meta.get("run_script", "")).strip()
    if run_script:
        resolved = os.path.join(drop_dir, run_script) if not os.path.isabs(run_script) else run_script
        if not os.path.isfile(resolved):
            errors.append(f"run_script does not exist: {run_script}")
        if resolved.endswith(".py"):
            wf_py = resolved

    verify_script = str(meta.get("verify_script", "")).strip()
    if verify_script:
        resolved = os.path.join(drop_dir, verify_script) if not os.path.isabs(verify_script) else verify_script
        if not os.path.isfile(resolved):
            errors.append(f"verify_script does not exist: {verify_script}")

    is_workflow = engine == "workflow" or os.path.isfile(wf_py)
    if is_workflow:
        if not os.path.isfile(wf_py):
            errors.append("engine: workflow requires scripts/workflow.py (or run_script pointing to .py)")
        else:
            src = open(wf_py, "r", encoding="utf-8").read()
            try:
                compile(src, wf_py, "exec", flags=ast.PyCF_ALLOW_TOP_LEVEL_AWAIT)
            except SyntaxError as e:
                errors.append(f"workflow.py syntax error at line {e.lineno}: {e.msg}")
            if "finish(" not in src:
                errors.append("workflow.py must call finish(...) to deliver a structured DropResult")

    if os.path.isdir(scripts_dir):
        for fname in sorted(os.listdir(scripts_dir)):
            fpath = os.path.join(scripts_dir, fname)
            if not os.path.isfile(fpath):
                continue
            if fname.endswith(".sh"):
                if not os.access(fpath, os.X_OK):
                    errors.append(f"shell script not executable (run chmod +x): scripts/{fname}")
                res = subprocess.run(["bash", "-n", fpath], capture_output=True, text=True)
                if res.returncode != 0:
                    errors.append(f"bash -n failed on scripts/{fname}: {res.stderr.strip()}")

    return errors


def validate_dispatch_file(dispatch_path: str) -> list[str]:
    """Validate ~/.onedrop/DISPATCH.md (optional YAML frontmatter + Markdown body, or pure Markdown)."""
    errors: list[str] = []
    dispatch_path = os.path.abspath(os.path.expanduser(dispatch_path))
    if not os.path.isfile(dispatch_path):
        return [f"DISPATCH.md file does not exist: {dispatch_path}"]

    raw = open(dispatch_path, "r", encoding="utf-8").read()
    trimmed = raw.replace("\r\n", "\n").strip()
    if not trimmed:
        return []  # Empty DISPATCH.md cleanly falls back to built-in universal default

    sibling_drops_dir = os.path.join(os.path.dirname(dispatch_path), "drops")
    known_ids: set[str] = set()
    if os.path.isdir(sibling_drops_dir):
        for entry in os.listdir(sibling_drops_dir):
            if os.path.isfile(os.path.join(sibling_drops_dir, entry, "DROP.md")):
                known_ids.add(entry)

    if not trimmed.startswith("---\n") and trimmed != "---":
        return []  # Pure Markdown natural-language DISPATCH.md is valid

    try:
        fm_raw, _ = parse_frontmatter(trimmed)
    except ValueError as e:
        return [str(e)]

    try:
        import yaml  # type: ignore

        meta = yaml.safe_load(fm_raw) or {}
    except ImportError:
        meta = parse_simple_yaml(fm_raw)
    except Exception as e:
        return [f"invalid YAML in DISPATCH.md: {e}"]

    if not isinstance(meta, dict):
        return ["DISPATCH.md frontmatter must be a YAML mapping"]

    allowed_keys = {"manual_only", "confirm_only", "flows"}
    for k in meta:
        if k not in allowed_keys:
            errors.append(f"unknown DISPATCH.md frontmatter key {k!r}; allowed: {sorted(allowed_keys)}")

    for list_key in ("manual_only", "confirm_only"):
        val = meta.get(list_key)
        if val is None:
            continue
        if not isinstance(val, list):
            errors.append(f"{list_key} must be a list of node IDs")
            continue
        for item in val:
            nid = str(item).strip()
            if known_ids and nid and nid not in known_ids:
                errors.append(f"{list_key} references unknown node ID {nid!r}")

    flows = meta.get("flows")
    if flows is not None:
        if not isinstance(flows, dict):
            errors.append("flows must be a mapping of flow_id -> flow spec")
        else:
            for fid, fcfg in flows.items():
                if not isinstance(fcfg, dict):
                    errors.append(f"flows.{fid} must be an object")
                    continue
                for rx_key in ("match", "url_regex"):
                    rx = str(fcfg.get(rx_key, "")).strip()
                    if rx:
                        try:
                            re.compile(rx)
                        except re.error as e:
                            errors.append(f"flows.{fid}.{rx_key} invalid regex {rx!r}: {e}")
                stages = fcfg.get("stages")
                if not isinstance(stages, list) or not stages:
                    errors.append(f"flows.{fid}.stages must be a non-empty list of stage lists (e.g. [[a], [b]])")
                else:
                    for s_idx, st in enumerate(stages):
                        if not isinstance(st, list) or not st:
                            errors.append(f"flows.{fid}.stages[{s_idx}] must be a non-empty list of node IDs")
                            continue
                        for item in st:
                            nid = str(item).strip()
                            if known_ids and nid and nid not in known_ids:
                                errors.append(f"flows.{fid}.stages[{s_idx}] references unknown node ID {nid!r}")
    return errors


def validate_output_payload(raw_payload: str, drop_dir: str = "") -> list[str]:
    """Universal contract check for an Agent or Shell JSON output payload."""
    import json

    errors: list[str] = []
    src = raw_payload.strip()
    if os.path.isfile(src):
        src = open(src, "r", encoding="utf-8").read().strip()
    try:
        obj = json.loads(src)
    except Exception as e:
        return [f"output payload is not valid JSON: {e}"]
    if not isinstance(obj, dict):
        return ["output payload root must be a JSON object"]

    headline = str(obj.get("headline", "")).strip()
    if not headline:
        errors.append("output payload missing non-empty 'headline'")
    elif headline.startswith("{"):
        errors.append(f"output payload 'headline' looks like raw unparsed JSON: {headline[:60]!r}")

    status = str(obj.get("status", "pass")).strip().lower()
    if status not in {"pass", "warn", "fail"}:
        errors.append(f"invalid status {status!r}; want pass|warn|fail")

    declared_actions: dict = {}
    if drop_dir:
        drop_md = os.path.join(os.path.abspath(os.path.expanduser(drop_dir)), "DROP.md")
        if os.path.isfile(drop_md):
            fm_raw, _ = parse_frontmatter(open(drop_md, "r", encoding="utf-8").read())
            meta = parse_simple_yaml(fm_raw)
            if isinstance(meta.get("actions"), dict):
                declared_actions = meta["actions"]

    blocks = obj.get("blocks")
    if blocks is not None:
        if not isinstance(blocks, list):
            errors.append("'blocks' must be a JSON array")
        else:
            for idx, blk in enumerate(blocks):
                if not isinstance(blk, dict):
                    errors.append(f"blocks[{idx}] must be an object")
                    continue
                btype = str(blk.get("type", "")).strip().lower()
                if btype not in VALID_CARD_BLOCKS:
                    errors.append(f"blocks[{idx}] unknown block type {btype!r}")
                if btype == "actions" and isinstance(blk.get("actions"), list):
                    for act in blk["actions"]:
                        if isinstance(act, dict) and str(act.get("kind", "")).lower() == "shell":
                            aid = str(act.get("id", "")).strip()
                            if declared_actions and aid not in declared_actions:
                                errors.append(f"blocks[{idx}] shell action {aid!r} not declared in DROP.md actions")

    suggestions = obj.get("suggestions")
    if suggestions is not None:
        if not isinstance(suggestions, list):
            errors.append("'suggestions' must be a JSON array")
        else:
            for idx, sug in enumerate(suggestions):
                if not isinstance(sug, dict):
                    errors.append(f"suggestions[{idx}] must be an object")
                    continue
                if not str(sug.get("drop", "")).strip():
                    errors.append(f"suggestions[{idx}] missing non-empty 'drop'")
                if not str(sug.get("title", "")).strip():
                    errors.append(f"suggestions[{idx}] missing non-empty 'title'")
    return errors


def main() -> int:
    import argparse

    parser = argparse.ArgumentParser(description="Validate OneDrop DROP.md rules and structured output payloads.")
    parser.add_argument("drop_dirs", nargs="+", help="One or more drop directories (~/.onedrop/drops/<id>)")
    parser.add_argument("--verify-output", dest="verify_output", default="", help="Optional JSON file or JSON string to validate against OneDrop card output contract")
    args = parser.parse_args()

    all_errors: list[str] = []
    for target in args.drop_dirs:
        abs_t = os.path.abspath(os.path.expanduser(target))
        if os.path.isfile(abs_t) or os.path.basename(abs_t).upper() == "DISPATCH.MD":
            errs = validate_dispatch_file(abs_t)
        else:
            errs = validate_drop_dir(abs_t)
        for e in errs:
            all_errors.append(f"[{os.path.basename(abs_t)}] {e}")
    if args.verify_output:
        ref_dir = args.drop_dirs[0] if len(args.drop_dirs) == 1 else ""
        for e in validate_output_payload(args.verify_output, ref_dir):
            all_errors.append(f"[output] {e}")
    if all_errors:
        return fail(all_errors)
    print(f"OK: validated {len(args.drop_dirs)} OneDrop rule(s)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
