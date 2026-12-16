// Package graph orders things that need each other. It knows nothing about
// them: the caller gives names, and a function that says what each one needs at
// this moment.
package graph

import "slices"

// Sort returns the names and everything that they need, directly or not, each
// one after what it needs. A need that closes a cycle is left out of the order,
// and the path of that cycle is returned, such as [a b a].
func Sort(names []string, needs func(name string) []string) (order []string, cycles [][]string) {
	var path []string
	done := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		if done[name] {
			return
		}
		if start := slices.Index(path, name); start >= 0 {
			cycles = append(cycles, append(slices.Clone(path[start:]), name))
			return
		}
		path = append(path, name)
		for _, need := range needs(name) {
			visit(need)
		}
		path = path[:len(path)-1]
		done[name] = true
		order = append(order, name)
	}
	for _, name := range names {
		visit(name)
	}
	return order, cycles
}
