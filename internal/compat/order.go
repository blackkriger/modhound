package compat

import (
	"slices"
	"strings"
)

func (p *pack) orderProblems(add func(Problem)) {
	owners := map[string]int{}
	for i, j := range p.jars {
		for _, id := range j.Index.Mods {
			key := strings.TrimSpace(id)
			if other, ok := owners[key]; ok && other != i {
				owners[key] = -1
			} else {
				owners[key] = i
			}
		}
	}
	edges := map[string][]string{}
	for i, j := range p.jars {
		for id, specs := range j.Index.Deps {
			from := strings.TrimSpace(id)
			if own, ok := owners[from]; !ok || own != i {
				continue
			}
			for _, spec := range specs {
				for _, part := range strings.Split(spec, ";") {
					rule, target, ok := strings.Cut(strings.TrimSpace(part), ":")
					if !ok {
						continue
					}
					to, _, _ := strings.Cut(strings.TrimSpace(target), "@")
					if own, ok := owners[to]; !ok || own < 0 || to == "*" {
						continue
					}
					switch strings.TrimPrefix(rule, "required-") {
					case "before":
						edges[from] = append(edges[from], to)
					case "after":
						edges[to] = append(edges[to], from)
					}
				}
			}
		}
	}
	for _, list := range edges {
		slices.Sort(list)
	}
	for start := range edges {
		if cycle := loadCycle(edges, start); cycle != nil {
			add(Problem{Jar: p.jars[owners[start]].Name, Kind: KindOrder, Details: []string{"Load order cycle: " + strings.Join(cycle, " -> ")}})
		}
	}
}

func loadCycle(edges map[string][]string, start string) []string {
	parent := map[string]string{start: ""}
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range edges[cur] {
			if next == start {
				chain := []string{start}
				for n := cur; n != ""; n = parent[n] {
					chain = append(chain, n)
				}
				slices.Reverse(chain)
				return chain
			}
			if _, seen := parent[next]; !seen {
				parent[next] = cur
				queue = append(queue, next)
			}
		}
	}
	return nil
}
