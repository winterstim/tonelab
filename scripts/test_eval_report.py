import io
import unittest
from contextlib import redirect_stdout
from pathlib import Path

from scripts.eval_report import (
    load_run,
    main,
    percentile,
    render_report,
    summarize_scenarios,
)

TESTDATA = Path(__file__).resolve().parent / "testdata"


class EvalReportTests(unittest.TestCase):
    def test_percentile_nearest_rank(self) -> None:
        self.assertIsNone(percentile([], 50))
        self.assertEqual(percentile([100, 200, 300, 400], 50), 200.0)
        self.assertEqual(percentile([100, 200, 300, 400], 95), 400.0)

    def test_summarize_handles_zero_and_nulls(self) -> None:
        summary = summarize_scenarios(
            [
                {
                    "id": "x-1",
                    "category": "refuse",
                    "success": True,
                    "tool_calls": 0,
                    "needed_calls": 0,
                    "confirmed": 0,
                    "changes": 0,
                    "refused_ok": True,
                    "clarified_ok": None,
                    "latency_ms": 320,
                    "prompt_tokens": 400,
                    "cached_tokens": 100,
                    "completion_tokens": 40,
                    "cost_usd": 0.0003,
                }
            ]
        )
        self.assertEqual(summary["success_pct"], 100.0)
        self.assertIsNone(summary["tool_precision_pct"])
        self.assertIsNone(summary["confirmed_pct"])
        self.assertEqual(summary["refusal_pct"], 100.0)
        self.assertIsNone(summary["clarification_pct"])

    def test_render_report_and_deltas(self) -> None:
        run_a = load_run(TESTDATA / "run_a.json")
        run_b = load_run(TESTDATA / "run_b.json")
        output = render_report([run_a, run_b])

        self.assertIn("## Evaluation Comparison", output)
        self.assertIn("## Delta (`tuned-27b (cache=on)` vs `baseline-27b (cache=off)`)", output)
        self.assertIn("| **Total** | baseline-27b (cache=off) | 4 | 50.0% | 50.0% | 50.0% | 100.0% | 0.0% |", output)
        self.assertIn("| **Total** | tuned-27b (cache=on) | 4 | 100.0% | 100.0% | 100.0% | 100.0% | 100.0% |", output)
        self.assertIn("| **Total** | +50.0 pp | +50.0 pp | +50.0 pp | 0.0 pp | +100.0 pp |", output)
        self.assertIn("-$0.0020 |", output)

    def test_cli_main_requires_two_files(self) -> None:
        with self.assertRaises(SystemExit):
            main([str(TESTDATA / "run_a.json")])

    def test_cli_main_outputs_markdown(self) -> None:
        buf = io.StringIO()
        with redirect_stdout(buf):
            rc = main([str(TESTDATA / "run_a.json"), str(TESTDATA / "run_b.json")])
        self.assertEqual(rc, 0)
        self.assertIn("| basic |", buf.getvalue())
        self.assertIn("| **Total** |", buf.getvalue())


if __name__ == "__main__":
    unittest.main()
