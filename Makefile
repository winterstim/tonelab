.PHONY: eval-replay

eval-replay:
	go run ./cmd/tonelab-eval -replay evals/fixtures/replay-baseline.json -thresholds eval/thresholds.json -out /tmp/tonelab-eval-replay.json
