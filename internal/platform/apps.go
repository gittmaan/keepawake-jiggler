package platform

import (
	"sort"
	"strings"

	"keepawake-jiggler/internal/core"
)

// appNames returns the distinct application names of the given windows,
// sorted without regard to case. It is what the menu bar app offers as the
// list of apps that can be kept alive.
func appNames(targets []core.Target) []string {
	seen := map[string]bool{}
	var names []string
	for _, t := range targets {
		name := strings.TrimSpace(t.App)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	return names
}
