package faceai

import (
	"context"
	"fmt"
	"sort"
)

type CalibrationSample struct {
	Identity         string
	Neutral, Smiling []byte
}
type CalibrationReport struct {
	Profile            string  `json:"profile"`
	Dataset            string  `json:"dataset"`
	Identities         int     `json:"identities"`
	TrainIdentities    int     `json:"trainIdentities"`
	TestIdentities     int     `json:"testIdentities"`
	Images             int     `json:"images"`
	Detected           int     `json:"detected"`
	Threshold          float64 `json:"threshold"`
	Margin             float64 `json:"margin"`
	TrainNegativePairs int     `json:"trainNegativePairs"`
	TestNegativePairs  int     `json:"testNegativePairs"`
	FalseMatches       int     `json:"falseMatches"`
	TrueMatches        int     `json:"trueMatches"`
	TestPositivePairs  int     `json:"testPositivePairs"`
	DetectionRate      float64 `json:"detectionRate"`
	Recall             float64 `json:"recall"`
	Limitations        string  `json:"limitations"`
}

func Calibrate(ctx context.Context, n *Network, samples []CalibrationSample) (CalibrationReport, error) {
	report := CalibrationReport{Profile: Profile, Dataset: "https://doi.org/10.6084/m9.figshare.5047666.v5", Margin: 0.08, Limitations: "Consented adult controlled frontal neutral/smiling research images only; this is not a guarantee of accuracy on children, occlusion, other populations, RAW crops or uncontrolled user photos. Suggestions always require confirmation; no demographic inference is performed."}
	if len(samples) < 80 || len(samples) > 102 {
		return report, fmt.Errorf("calibration requires 80-102 paired consented identities")
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].Identity < samples[j].Identity })
	type pair struct{ a, b []float32 }
	var train, test []pair
	seen := map[string]bool{}
	for i, s := range samples {
		if s.Identity == "" || seen[s.Identity] {
			return report, fmt.Errorf("calibration identity overlap")
		}
		seen[s.Identity] = true
		report.Identities++
		report.Images += 2
		a, err := n.Analyze(ctx, Request{JPEG: s.Neutral, Recognition: true})
		if err != nil {
			return report, err
		}
		b, err := n.Analyze(ctx, Request{JPEG: s.Smiling, Recognition: true})
		if err != nil {
			return report, err
		}
		if len(a.Faces) == 1 {
			report.Detected++
		}
		if len(b.Faces) == 1 {
			report.Detected++
		}
		if len(a.Faces) != 1 || len(b.Faces) != 1 {
			continue
		}
		p := pair{a.Faces[0].Embedding, b.Faces[0].Embedding}
		if i%2 == 0 {
			train = append(train, p)
		} else {
			test = append(test, p)
		}
	}
	report.DetectionRate = float64(report.Detected) / float64(report.Images)
	report.TrainIdentities, report.TestIdentities = len(train), len(test)
	if report.DetectionRate < 0.95 || len(train) < 35 || len(test) < 35 {
		return report, fmt.Errorf("consented detection coverage below acceptance")
	}
	threshold := 0.5
	for i, a := range train {
		for j, b := range train {
			if i == j {
				continue
			}
			score, err := Cosine(a.a, b.b)
			if err != nil {
				return report, err
			}
			report.TrainNegativePairs++
			if score+0.05 > threshold {
				threshold = score + 0.05
			}
		}
	}
	report.Threshold = threshold
	if report.Threshold != MatchThreshold || report.Margin != MatchMargin {
		return report, fmt.Errorf("calibration differs from pinned suggestion policy; review profile and thresholds")
	}
	if threshold >= 0.95 {
		return report, fmt.Errorf("fixture identities cannot be separated conservatively")
	}
	for i, p := range test {
		best, second := -2.0, -2.0
		bestIndex := -1
		for j, other := range test {
			score, err := Cosine(p.b, other.a)
			if err != nil {
				return report, err
			}
			if i != j {
				report.TestNegativePairs++
				if score >= threshold {
					report.FalseMatches++
				}
			}
			if score > best {
				second = best
				best = score
				bestIndex = j
			} else if score > second {
				second = score
			}
		}
		report.TestPositivePairs++
		if bestIndex == i && best >= threshold && best-second >= report.Margin {
			report.TrueMatches++
		}
	}
	report.Recall = float64(report.TrueMatches) / float64(report.TestPositivePairs)
	if report.FalseMatches != 0 || report.Recall < 0.9 {
		return report, fmt.Errorf("held-out recognition acceptance failed")
	}
	return report, nil
}
