package workspace

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/graph"
)

// need is one name in the depends_on of a config.
type need struct {
	Field[string]
	config string
}

// cycles refuses a file when some combination of configs makes a cycle. It
// looks at the needs of all the configs together, as if each service had all of
// its configs at once. That finds exactly these combinations: a cycle passes
// through each of its services once, so it uses one need of each, and therefore
// one config.
func (d *decoder) cycles(names []string, needs map[string][]need) {
	_, cycles := graph.Sort(names, func(name string) []string {
		var all []string
		for _, n := range needs[name] {
			if !slices.Contains(all, n.Value) {
				all = append(all, n.Value)
			}
		}
		return all
	})
	for _, cycle := range cycles {
		// The problem is shown on the entry that closes the cycle. Inside a config
		// when there is one, because the base works without it.
		path := cycle[:len(cycle)-1]
		step := func(i int) need { // Default comes first in needs
			to := path[(i+1)%len(path)]
			return needs[path[i]][slices.IndexFunc(needs[path[i]], func(n need) bool { return n.Value == to })]
		}
		last := len(path) - 1
		for i := range path {
			if step(i).config != Default {
				last = i
			}
		}
		closing := step(last).Pos
		path = slices.Concat(path[last+1:], path[:last+1])

		var steps, configs []string
		for i, name := range path {
			steps = append(steps, name+" needs "+step(i).Value)
			if config := step(i).config; config != Default {
				configs = append(configs, fmt.Sprintf("%s has the config %q", name, config))
			}
		}
		reason := "depends_on makes a cycle"
		switch {
		case len(steps) == 1:
			reason = "a service cannot depend on itself"
		case len(configs) > 0:
			reason += " when " + strings.Join(configs, " and ")
		}
		d.add(closing, "%s: %s", reason, strings.Join(steps, ", "))
	}
}
