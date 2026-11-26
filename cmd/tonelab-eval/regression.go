package main

import "fmt"

func checkRegression(rep report, minimum float64) error {
	if minimum < 0 || minimum > 1 {
		return fmt.Errorf("invalid regression threshold %g", minimum)
	}
	regression, ok := rep.Tiers["regression"]
	if !ok {
		return fmt.Errorf("%s report has no regression runs", rep.Mode)
	}
	if success := regression.Success; success < minimum {
		return fmt.Errorf("%s regression success %.3f below threshold %.3f", rep.Mode, success, minimum)
	}
	return nil
}
