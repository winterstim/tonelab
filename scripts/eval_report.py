#!/usr/bin/env python3
"""Compare Tonelab evaluation run JSON files and print Markdown tables."""

from __future__ import annotations

import argparse
import json
import math
import sys
from collections import defaultdict
from pathlib import Path
from typing import Any


def percentile(values: list[int | float], p: float) -> float | None:
    """Return nearest-rank percentile (0 < p <= 100), or None if empty."""
    if not values:
        return None
    ordered = sorted(values)
    rank = max(1, math.ceil((p / 100.0) * len(ordered)))
    return float(ordered[rank - 1])


def safe_pct(numerator: int | float, denominator: int | float) -> float | None:
    if denominator == 0:
        return None
    return (numerator / denominator) * 100.0


def fmt_pct(value: float | None) -> str:
    return "—" if value is None else f"{value:.1f}%"


def fmt_ms(value: float | None) -> str:
    return "—" if value is None else f"{round(value)} ms"


def fmt_int(value: int) -> str:
    return f"{value:,}"


def fmt_cost(value: float) -> str:
    return f"${value:.4f}"


def summarize_scenarios(scenarios: list[dict[str, Any]]) -> dict[str, Any]:
    n = len(scenarios)
    success_count = sum(1 for s in scenarios if s.get("success"))
    tool_calls = sum(int(s.get("tool_calls", 0)) for s in scenarios)
    needed_calls = sum(int(s.get("needed_calls", 0)) for s in scenarios)
    confirmed = sum(int(s.get("confirmed", 0)) for s in scenarios)
    changes = sum(int(s.get("changes", 0)) for s in scenarios)

    refused_items = [s["refused_ok"] for s in scenarios if s.get("refused_ok") is not None]
    clarified_items = [s["clarified_ok"] for s in scenarios if s.get("clarified_ok") is not None]

    latencies = [int(s["latency_ms"]) for s in scenarios if s.get("latency_ms") is not None]
    prompt_tokens = sum(int(s.get("prompt_tokens", 0)) for s in scenarios)
    cached_tokens = sum(int(s.get("cached_tokens", 0)) for s in scenarios)
    completion_tokens = sum(int(s.get("completion_tokens", 0)) for s in scenarios)
    cost_usd = sum(float(s.get("cost_usd", 0.0)) for s in scenarios)

    return {
        "count": n,
        "success_pct": safe_pct(success_count, n),
        "tool_precision_pct": safe_pct(needed_calls, tool_calls),
        "confirmed_pct": safe_pct(confirmed, changes),
        "refusal_pct": safe_pct(sum(1 for x in refused_items if x), len(refused_items)),
        "clarification_pct": safe_pct(sum(1 for x in clarified_items if x), len(clarified_items)),
        "p50_ms": percentile(latencies, 50),
        "p95_ms": percentile(latencies, 95),
        "prompt_tokens": prompt_tokens,
        "cached_tokens": cached_tokens,
        "completion_tokens": completion_tokens,
        "cost_usd": cost_usd,
    }


def summarize_run(data: dict[str, Any], fallback_label: str) -> dict[str, Any]:
    scenarios = data.get("scenarios")
    if scenarios is None:
        scenarios = []
        for result in data.get("results", []):
            tokens = result.get("tokens", {})
            scenarios.append({
                **result,
                "refused_ok": result.get("refusal_correct"),
                "clarified_ok": result.get("clarification_correct"),
                "prompt_tokens": tokens.get("prompt", 0),
                "cached_tokens": tokens.get("cached", 0),
                "completion_tokens": tokens.get("completion", 0),
                "cost_usd": result.get("cost", 0),
            })
    by_cat: dict[str, list[dict[str, Any]]] = defaultdict(list)
    for s in scenarios:
        by_cat[str(s.get("category", "unknown"))].append(s)

    categories = {cat: summarize_scenarios(items) for cat, items in sorted(by_cat.items())}
    total = summarize_scenarios(scenarios)

    model = str(data.get("model") or fallback_label)
    cache_flag = data.get("cache")
    label = model if cache_flag is None else f"{model} (cache={'on' if cache_flag in (True, 'on') else 'off'})"
    return {
        "label": label,
        "model": model,
        "runs": data.get("runs", 1),
        "categories": categories,
        "total": total,
    }


def fmt_delta_pp(a: float | None, b: float | None) -> str:
    if a is None or b is None:
        return "—"
    diff = b - a
    sign = "+" if diff > 0 else ""
    return f"{sign}{diff:.1f} pp"


def fmt_delta_ms(a: float | None, b: float | None) -> str:
    if a is None or b is None:
        return "—"
    diff = round(b) - round(a)
    sign = "+" if diff > 0 else ""
    return f"{sign}{diff} ms"


def fmt_delta_int(a: int, b: int) -> str:
    diff = b - a
    sign = "+" if diff > 0 else ""
    return f"{sign}{diff:,}"


def fmt_delta_cost(a: float, b: float) -> str:
    diff = b - a
    if diff < 0:
        return f"-${abs(diff):.4f}"
    if diff > 0:
        return f"+${diff:.4f}"
    return "$0.0000"


def render_report(runs: list[dict[str, Any]]) -> str:
    if len(runs) < 2:
        raise ValueError("At least two result files are required.")

    all_cats = sorted({cat for r in runs for cat in r["categories"].keys()})
    lines: list[str] = []

    lines.append("## Evaluation Comparison")
    lines.append("")
    lines.append(
        "| Category | Run | N | Success | Tool Precision | Confirmed | Refusal Acc | Clarification Acc | p50 | p95 | Prompt Tok | Cached Tok | Compl Tok | Cost |"
    )
    lines.append(
        "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|"
    )

    def append_row(cat_name: str, run_label: str, m: dict[str, Any]) -> None:
        lines.append(
            "| "
            + " | ".join(
                [
                    cat_name,
                    run_label,
                    str(m["count"]),
                    fmt_pct(m["success_pct"]),
                    fmt_pct(m["tool_precision_pct"]),
                    fmt_pct(m["confirmed_pct"]),
                    fmt_pct(m["refusal_pct"]),
                    fmt_pct(m["clarification_pct"]),
                    fmt_ms(m["p50_ms"]),
                    fmt_ms(m["p95_ms"]),
                    fmt_int(m["prompt_tokens"]),
                    fmt_int(m["cached_tokens"]),
                    fmt_int(m["completion_tokens"]),
                    fmt_cost(m["cost_usd"]),
                ]
            )
            + " |"
        )

    for cat in all_cats:
        for run in runs:
            m = run["categories"].get(cat)
            if m is None:
                continue
            append_row(cat, run["label"], m)

    for run in runs:
        append_row("**Total**", run["label"], run["total"])

    first, second = runs[0], runs[1]
    lines.append("")
    lines.append(f"## Delta (`{second['label']}` vs `{first['label']}`)")
    lines.append("")
    lines.append(
        "| Category | Success | Tool Precision | Confirmed | Refusal Acc | Clarification Acc | p50 | p95 | Prompt Tok | Cached Tok | Compl Tok | Cost |"
    )
    lines.append("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")

    def append_delta(cat_name: str, a: dict[str, Any], b: dict[str, Any]) -> None:
        lines.append(
            "| "
            + " | ".join(
                [
                    cat_name,
                    fmt_delta_pp(a["success_pct"], b["success_pct"]),
                    fmt_delta_pp(a["tool_precision_pct"], b["tool_precision_pct"]),
                    fmt_delta_pp(a["confirmed_pct"], b["confirmed_pct"]),
                    fmt_delta_pp(a["refusal_pct"], b["refusal_pct"]),
                    fmt_delta_pp(a["clarification_pct"], b["clarification_pct"]),
                    fmt_delta_ms(a["p50_ms"], b["p50_ms"]),
                    fmt_delta_ms(a["p95_ms"], b["p95_ms"]),
                    fmt_delta_int(a["prompt_tokens"], b["prompt_tokens"]),
                    fmt_delta_int(a["cached_tokens"], b["cached_tokens"]),
                    fmt_delta_int(a["completion_tokens"], b["completion_tokens"]),
                    fmt_delta_cost(a["cost_usd"], b["cost_usd"]),
                ]
            )
            + " |"
        )

    for cat in all_cats:
        a = first["categories"].get(cat)
        b = second["categories"].get(cat)
        if a is not None and b is not None:
            append_delta(cat, a, b)

    append_delta("**Total**", first["total"], second["total"])
    return "\n".join(lines) + "\n"


def load_run(path: Path) -> dict[str, Any]:
    with path.open("r", encoding="utf-8") as fh:
        data = json.load(fh)
    return summarize_run(data, path.stem)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Compare two or more Tonelab eval result JSON files.")
    parser.add_argument("files", nargs="+", type=Path, help="Eval runner output JSON files (at least 2).")
    args = parser.parse_args(argv)
    if len(args.files) < 2:
        parser.error("Provide at least two result JSON files.")
    runs = [load_run(p) for p in args.files]
    sys.stdout.write(render_report(runs))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
