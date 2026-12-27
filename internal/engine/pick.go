package engine

import (
	"cmp"
	"slices"

	"github.com/devalier/brainline/internal/config"
)

// Pick decides who does each step. Your choices always win. For the rest it
// uses fixed rules: the right skill, a different company for checking, then
// the preference you set.
func Pick(s Spec, c *config.Config, ready func(string) bool) (map[string][]string, map[string]string) {
	picks, why := map[string][]string{}, map[string]string{}
	made, checked := []string{}, []string{} // companies
	for _, st := range s.Active() {
		if st.Type != config.Work && st.Type != config.Review {
			continue
		}
		ids := []string{}
		for _, id := range st.Agents {
			if _, ok := c.Agent(id); ok && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			why[st.ID] = "You chose this."
		} else {
			ids, why[st.ID] = auto(s, st, c, ready, made, checked)
		}
		picks[st.ID] = ids
		for _, id := range ids {
			a, _ := c.Agent(id)
			if st.Type == config.Review {
				checked = append(checked, a.Company)
			} else if !st.Lead {
				made = append(made, a.Company)
			}
		}
	}
	return picks, why
}

func auto(s Spec, st config.Step, c *config.Config, ready func(string) bool, made, checked []string) ([]string, string) {
	var fit []config.Agent
	for _, a := range c.Agents {
		if a.Enabled && ready(a.ID) && (st.Skill == "" || slices.Contains(a.GoodAt, st.Skill)) && (s.Pick != "local" || a.Local || a.Type == config.Practice) {
			fit = append(fit, a)
		}
	}
	if len(fit) == 0 {
		return []string{}, "No agent that is ready can do this. Connect one, or tick this skill on an agent."
	}
	why := map[string]string{"fit": "Best fit among your agents", "cost": "Cheapest agent that can do this", "local": "Runs on your computer"}[s.Pick]
	if st.Type == config.Review {
		// Prefer a company that neither made nor checked the work, then one that didn't make it.
		for _, avoid := range [][]string{append(slices.Clone(made), checked...), made} {
			other := slices.DeleteFunc(slices.Clone(fit), func(a config.Agent) bool { return slices.Contains(avoid, a.Company) })
			if len(other) > 0 {
				if len(made) > 0 {
					why += ", from a different company than the maker"
				}
				fit = other
				break
			}
		}
	}
	cost := func(a config.Agent) float64 {
		switch a.Billing() {
		case "free":
			return 0
		case "plan":
			return 0.001
		}
		if a.PriceIn+a.PriceOut == 0 {
			return 1e6 // unknown price: last
		}
		return a.PriceIn + a.PriceOut
	}
	slices.SortStableFunc(fit, func(a, b config.Agent) int {
		if s.Pick == "cost" {
			return cmp.Or(cmp.Compare(cost(a), cost(b)), cmp.Compare(b.Fit, a.Fit))
		}
		return cmp.Or(cmp.Compare(b.Fit, a.Fit), cmp.Compare(cost(a), cost(b)))
	})
	ids := []string{fit[0].ID}
	if st.Mode == "versions" {
		for _, a := range fit[1:] {
			if a.Company != fit[0].Company {
				return append(ids, a.ID), why + "."
			}
		}
		if len(fit) > 1 {
			ids = append(ids, fit[1].ID)
		}
	}
	return ids, why + "."
}
