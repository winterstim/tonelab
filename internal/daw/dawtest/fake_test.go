package dawtest_test

import (
	"testing"

	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestFakeMeetsTheClientContract(t *testing.T) {
	f := dawtest.NewFake()
	dawtest.AssertClientContract(t, f)
	dawtest.AssertStateContract(t, f)
}
