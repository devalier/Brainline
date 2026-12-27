package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/devalier/brainline/internal/config"
)

func short(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "\n[the rest was cut]"
}

const verdictForm = `Finish your answer with this block, filled in:
` + "```json" + `
{"verdict":"pass or fail","problems":["one sentence per problem, with where to see it"]}
` + "```" + `
Use fail if there is any real problem, and also if you could not check something important.`

// prompt gives an agent what earlier steps concluded, never how they reasoned.
func prompt(l *Line, st config.Step, dir string, fix, notes []string, changed string) string {
	var b strings.Builder
	sec := func(title, body string) {
		if body = strings.TrimSpace(body); body != "" {
			fmt.Fprintf(&b, "%s\n%s\n\n", title, body)
		}
	}
	sec("OBJECTIVE", l.Spec.Objective)
	sec("IT IS DONE WHEN", l.Spec.Done)
	sec("YOUR STEP: "+strings.ToUpper(st.Name), st.Instructions)
	if len(l.Notes) > 0 || len(notes) > 0 {
		sec("NOTES FROM THE PERSON IN CHARGE (these come first)", "- "+strings.Join(append(append([]string{}, l.Notes...), notes...), "\n- "))
	}
	if len(fix) > 0 {
		sec("PROBLEMS TO FIX\nA checker found these. Fix them and keep what already works. If one is wrong, say why with proof.", "- "+strings.Join(fix, "\n- "))
	}
	for _, s := range l.Spec.Active() {
		if s.ID == st.ID {
			break
		}
		var last []*Run
		for _, r := range l.Runs {
			if r.Step == s.ID && r.Round == l.Round && r.Status == "done" {
				last = append(last, r)
			}
		}
		if len(last) == 0 {
			continue
		}
		pass := last[len(last)-1].Pass
		for _, r := range last {
			if r.Pass != pass || l.Chosen != "" && s.Mode == "versions" && r.Agent != l.Chosen {
				continue
			}
			sec("RESULT OF STEP "+strings.ToUpper(s.Name)+", by "+r.AgentName, short(r.Output, 24000))
		}
	}
	if st.Type == config.Review {
		var old []string
		for _, r := range l.Runs {
			if r.Round == l.Round && r.Verdict == "fail" {
				old = append(old, r.Problems...)
			}
		}
		if len(old) > 0 {
			sec("EARLIER PROBLEMS\nThese were reported before. Check that each one is really solved.", "- "+strings.Join(old, "\n- "))
		}
	}
	if st.Type == config.Review && l.Round > 1 {
		for i := len(l.Runs) - 1; i >= 0; i-- {
			if r := l.Runs[i]; r.Step == st.ID && r.Round < l.Round && r.Status == "done" {
				sec("YOUR LAST LOOK", short(r.Output, 12000))
				break
			}
		}
	}
	sec("FILES CHANGED SO FAR", short(changed, 6000))
	place := "You are working in " + dir + ". It is a private copy, so the original is safe. Stay inside it. Don't commit or push; Brainline saves your changes."
	if st.Type == config.Review {
		place += " You may run things to check them, but any file you change will be put back."
	}
	sec("WHERE YOU ARE", place)
	if st.Type == config.Review {
		sec("HOW TO ANSWER", "Explain briefly what you checked and what you saw. "+verdictForm)
	} else {
		sec("HOW TO ANSWER", "Finish with a short account of the result for the next agent: what you did, what you tested, and what is still uncertain. Never claim something you did not check.")
	}
	return strings.TrimSpace(b.String()) + "\n"
}

var loose = regexp.MustCompile(`(?i)\bverdict\b\W{1,6}(pass|fail)\b(\s*(?:or|/|\|)\s*fail)?`)

// verdict reads the checker's decision. Anything unclear is no verdict at all.
func verdict(s string) (string, []string) {
	for i := strings.LastIndex(s, "{"); i >= 0; i = strings.LastIndex(s[:i], "{") {
		var v struct {
			Verdict  string `json:"verdict"`
			Problems []any  `json:"problems"`
		}
		if json.NewDecoder(strings.NewReader(s[i:])).Decode(&v) != nil {
			continue
		}
		w := strings.ToLower(strings.TrimSpace(v.Verdict))
		if w != "pass" && w != "fail" {
			continue
		}
		var out []string
		for _, p := range v.Problems {
			t, ok := p.(string)
			if !ok {
				b, _ := json.Marshal(p)
				t = string(b)
			}
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, t)
			}
		}
		if w == "fail" && len(out) == 0 {
			out = []string{short(s[:i], 2000)}
		}
		return w, out
	}
	if m := loose.FindAllStringSubmatch(s, -1); len(m) > 0 {
		if m[len(m)-1][2] != "" {
			return "", nil // it only repeated the form
		}
		if w := strings.ToLower(m[len(m)-1][1]); w == "fail" {
			return w, []string{short(s, 2000)}
		} else if len(m) == 1 {
			return w, nil
		}
	}
	return "", nil
}
