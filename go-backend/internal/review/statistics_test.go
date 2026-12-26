package review

import (
	"math"
	"testing"
)

func TestAgreementDenominators(t *testing.T) {
	a := Agreement{N: 12, PairedDecidable: 10, TruePositive: 4, TrueNegative: 3, FalsePositive: 1, FalseNegative: 2}
	a.finish()
	if *a.Accuracy != .7 || *a.FalsePassRate != .25 || *a.FalseRejectRate != 1.0/3 || *a.FalseDiscoveryRate != .2 || math.Abs(*a.Kappa-.4) > 1e-12 {
		t.Fatal(a)
	}
	if k, r := QuadraticKappa([][]int{{3, 0}, {0, 0}}); k != nil || r == "" {
		t.Fatal("degenerate")
	}
	if k, _ := QuadraticKappa([][]int{{1, 0, 0}, {0, 2, 0}, {0, 0, 1}}); k == nil || *k != 1 {
		t.Fatal("ordinal")
	}
	x, y := 0., 1.
	c := PairedContrast([][2]*float64{{&x, &y}, {&y, &y}, {nil, &x}})
	if c.N != 3 || *c.ChangeRate != .5 || *c.MeanDelta != .5 {
		t.Fatal(c)
	}
}
