#!/usr/bin/env python3
"""Compare two tonelab-eval JSON reports."""
import json
import sys

if len(sys.argv) != 3:
    raise SystemExit('usage: eval_report.py A.json B.json')
with open(sys.argv[1], encoding='utf-8') as f:
    a = json.load(f)
with open(sys.argv[2], encoding='utf-8') as f:
    b = json.load(f)
print('| Metric | ' + a['model'] + ' / ' + a['cache'] + ' | ' + b['model'] + ' / ' + b['cache'] + ' |')
print('|---|---:|---:|')
for key in ('count', 'success', 'tool_call_precision', 'confirmed_fraction', 'refusal_accuracy', 'clarification_accuracy', 'p50_ms', 'p95_ms', 'cost'):
    print(f"| {key} | {a['total'].get(key)} | {b['total'].get(key)} |")
for key in ('prompt', 'cached', 'completion', 'calls'):
    print(f"| tokens {key} | {a['total']['tokens'][key]} | {b['total']['tokens'][key]} |")
