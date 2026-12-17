package transfer

import (
	"crypto/ed25519"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type Attempt struct {
	Run, Model, Effort, Session, Receipt, Artifact string
	Fresh, Isolated, HardPass, Assisted            bool
	Scores                                         []float64
	USD                                            *float64
}
type Trial struct {
	ID, Level, BriefHash, Reviewer, QA, Evidence string
	Blind, Independent, DesktopVerified          bool
	Baseline, Taught, Teacher                    Attempt
}
type Report struct {
	Binding                                                  string
	N, Passed                                                int
	Mean, Gain, Gap, UpperGap, Worst, StudentUSD, TeacherUSD float64
	Pass                                                     bool
	Problems                                                 []string
}

func signed(binding, signature string) bool {
	h, e := home()
	if e != nil {
		return false
	}
	b, e := os.ReadFile(filepath.Join(h, "reviewer.pub"))
	if e != nil {
		return false
	}
	k, e := hex.DecodeString(strings.TrimSpace(string(b)))
	if e != nil || len(k) != ed25519.PublicKeySize {
		return false
	}
	sig, e := hex.DecodeString(signature)
	return e == nil && ed25519.Verify(k, []byte(binding), sig)
}
func evaluate(r Request) Report {
	p := Report{Binding: hash([]any{"transfer-v1", r.Scope, r.Digest, r.Suite, r.Trials}), Worst: 100}
	reject := func(reason string) { p.Problems = append(p.Problems, reason) }
	seen := map[string]bool{}
	unique := func(k string, v string) bool {
		if !complete(v) || seen[k+v] {
			return false
		}
		seen[k+v] = true
		return true
	}
	levels := map[string]int{}
	var squares float64
	if r.Suite == "" {
		reject("missing frozen suite")
	}
	for _, t := range r.Trials {
		if !unique("id/", t.ID) || !unique("brief/", t.BriefHash) || !complete(t.Reviewer, t.QA, t.Evidence) || t.Reviewer == t.QA || !t.Blind || !t.Independent || !t.DesktopVerified {
			reject("missing blind review or duplicate task")
		}
		levels[t.Level]++
		var scores [3]float64
		for i, x := range []Attempt{t.Baseline, t.Taught, t.Teacher} {
			model, effort := r.Model, r.Effort
			if i == 2 {
				model = "gpt-6.3-astra"
				effort = "high"
			}
			if simulated(x.Receipt) || simulated(x.Session) || x.Model != model || x.Effort != effort || !x.Fresh || !x.Isolated || x.Assisted || !unique("run/", x.Run) || !unique("session/", x.Session) || !unique("receipt/", x.Receipt) || !complete(x.Artifact) || x.Session == t.Reviewer || x.Session == t.QA {
				reject("unverified arm or reused session")
			}
			if i != 0 && !x.HardPass {
				reject("hard gate")
			}
			if len(x.Scores) != 8 {
				reject("missing dimensions")
				continue
			}
			for j, w := range []float64{20, 20, 15, 10, 10, 10, 10, 5} {
				v := x.Scores[j]
				if v < 0 || v > 100 || i == 1 && j < 7 && v < 85 {
					reject("dimension floor")
				}
				scores[i] += w * v / 100
			}
			if x.USD == nil || *x.USD < 0 {
				reject("unknown cost")
			} else if i == 1 {
				p.StudentUSD += *x.USD
			} else if i == 2 {
				p.TeacherUSD += *x.USD
			}
		}
		switch t.Level {
		case "L1", "L2", "L4", "repeat":
			if scores[1] < 90 {
				reject("replay, variation or control failed")
			}
		case "L3":
			p.N++
			p.Mean += scores[1]
			p.Worst = math.Min(p.Worst, scores[1])
			p.Gain += scores[1] - scores[0]
			d := scores[2] - scores[1]
			p.Gap += d
			squares += d * d
			if scores[1] >= 90 {
				p.Passed++
			}
		default:
			reject("unknown level")
		}
	}
	for _, v := range []string{"L1", "L2", "L4", "repeat"} {
		if levels[v] == 0 {
			reject("missing " + v)
		}
	}
	if p.N < 20 {
		reject("need 20 unseen tasks")
	}
	if p.N > 1 {
		n := float64(p.N)
		p.Mean /= n
		p.Gain /= n
		p.Gap /= n
		p.UpperGap = p.Gap + 2.093*math.Sqrt(math.Max(0, squares-n*p.Gap*p.Gap)/(n*(n-1)))
		if p.Mean < 90 || p.Gain < 5 || p.UpperGap > 5 || float64(p.Passed)/n < .95 {
			reject("quality, paired gain or confidence gate")
		}
	}
	if p.Passed == 0 || p.StudentUSD*float64(p.N) >= p.TeacherUSD*float64(p.Passed) {
		reject("cost per pass")
	}
	p.Pass = len(p.Problems) == 0
	return p
}
