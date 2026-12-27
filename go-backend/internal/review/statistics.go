package review

import "math"

// 只对冻结的有序量表使用二次距离。分类标签不暗示顺序。
func QuadraticKappa(matrix [][]int) (*float64, string) {
	size := len(matrix)
	row, col := make([]float64, size), make([]float64, size)
	var n, observed, expected float64
	for i, r := range matrix {
		if len(r) != size {
			return nil, "INVALID_MATRIX"
		}
		for j, count := range r {
			if count < 0 {
				return nil, "INVALID_MATRIX"
			}
			x := float64(count)
			row[i] += x
			col[j] += x
			n += x
			observed += x * float64((i-j)*(i-j))
		}
	}
	if n < 2 {
		return nil, "INSUFFICIENT_PAIRS"
	}
	for i, x := range row {
		for j, y := range col {
			expected += x * y * float64((i-j)*(i-j))
		}
	}
	if expected == 0 {
		return nil, "ZERO_EXPECTED_DISAGREEMENT"
	}
	k := 1 - n*observed/expected
	return &k, ""
}

func (a *Agreement) finish() {
	a.Missing = map[string]string{}
	tp, tn, fp, fn := a.TruePositive, a.TrueNegative, a.FalsePositive, a.FalseNegative
	n := tp + tn + fp + fn
	a.Accuracy = Ratio(tp+tn, n)
	a.FalsePassRate = Ratio(fp, fp+tn)
	a.FalseRejectRate = Ratio(fn, tp+fn)
	a.FalseDiscoveryRate = Ratio(fp, tp+fp)
	a.HumanAgreement = Ratio(a.HumanMatches, a.HumanPairs)
	a.UndecidableRate = Ratio(a.N-a.PairedDecidable, a.N)
	a.Kappa, _ = QuadraticKappa([][]int{{tn, fp}, {fn, tp}})
	for key, v := range map[string]*float64{"Accuracy": a.Accuracy, "Precision": a.Precision, "Recall": a.Recall, "F1": a.F1, "FalsePassRate": a.FalsePassRate, "FalseRejectRate": a.FalseRejectRate, "FalseDiscoveryRate": a.FalseDiscoveryRate, "HumanAgreement": a.HumanAgreement, "AgreementRate": a.AgreementRate} {
		if v == nil {
			a.Missing[key] = "ZERO_DENOMINATOR"
		}
	}
	if a.Kappa == nil {
		a.Missing["Kappa"] = "ZERO_EXPECTED_DISAGREEMENT"
		if n < 2 {
			a.Missing["Kappa"] = "INSUFFICIENT_PAIRS"
		}
	}
}

// 同一冻结样本的配对扰动实验。交换次序时调用方先把标签映射回原候选。
type Contrast struct {
	N, Paired, Changed                         int
	ChangeRate, Agreement, MeanDelta, RMSDelta *float64
}

func PairedContrast(pairs [][2]*float64) Contrast {
	c := Contrast{N: len(pairs)}
	var sum, squares float64
	for _, pair := range pairs {
		if pair[0] == nil || pair[1] == nil {
			continue
		}
		d := *pair[1] - *pair[0]
		c.Paired++
		sum += d
		squares += d * d
		if d != 0 {
			c.Changed++
		}
	}
	c.ChangeRate = Ratio(c.Changed, c.Paired)
	c.Agreement = Ratio(c.Paired-c.Changed, c.Paired)
	if c.Paired > 0 {
		avg, rms := sum/float64(c.Paired), math.Sqrt(squares/float64(c.Paired))
		c.MeanDelta = &avg
		c.RMSDelta = &rms
	}
	return c
}
