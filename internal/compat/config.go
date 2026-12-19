package compat

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type setting struct {
	Type     string
	Registry string
	ID       int
	toggle   string
}

type configVersion struct {
	Jar               string
	Current, Previous map[string]setting
}

func normalized(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

var jarVersion = regexp.MustCompile("(?i)[_. -]+(?:mc)?v?[0-9].*$")

func configOwners(jars []Jar) map[string]int {
	owners := map[string]int{}
	for i, j := range jars {
		names := append(slices.Clone(j.Index.Mods), j.ModIDs...)
		names = append(names, jarVersion.ReplaceAllString(strings.TrimSuffix(j.Name, filepath.Ext(j.Name)), ""))
		for _, s := range names {
			n := normalized(s)
			if len(n) < 2 || slices.Contains(builtinMods, n) {
				continue
			}
			if old, ok := owners[n]; ok && old != i {
				owners[n] = -1
			} else {
				owners[n] = i
			}
		}
	}
	return owners
}

func configOwner(owners map[string]int, file string) int {
	parts := strings.Split(strings.TrimSuffix(file, filepath.Ext(file)), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if j, ok := owners[normalized(parts[i])]; ok {
			return j
		}
	}
	return -1
}

func registry(category, key string) string {
	cat, name := normalized(category), normalized(key)
	if strings.HasSuffix(name, "startid") || strings.HasSuffix(name, "endid") {
		return ""
	}
	for _, skip := range []string{"blacklist", "whitelist", "weight", "chance", "allowed", "disabled", "excluded", "ignore", "spawn", "multiplier", "rarity", "maximum", "minimum", "offset", "range", "limit", "radius", "targetdimension", "defaultdimension", "destination", "providerid"} {
		if strings.Contains(cat, skip) || strings.Contains(name, skip) {
			return ""
		}
	}
	for _, kind := range []string{"biome", "dimension", "potion", "enchantment", "enchant"} {
		if strings.Contains(name, kind+"id") || strings.HasPrefix(name, "id"+kind) || strings.Contains(cat, kind+"id") || strings.Contains(cat, kind+"sid") ||
			(strings.Contains(cat, kind) || strings.Contains(name, kind)) && (strings.HasSuffix(name, "id") || strings.HasPrefix(name, "id")) {
			if kind == "enchant" {
				return "enchantment"
			}
			return kind
		}
	}
	return ""
}

func readSettings(file string, scanner *bufio.Scanner, out map[string]setting) error {
	var sections []string
	var list, kind string
	number := 0
	for scanner.Scan() {
		s := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if len(sections) == 0 && len(out) == 0 && (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) {
			return nil
		}
		if list != "" {
			if s == ">" {
				list = ""
				continue
			}
			if kind != "" {
				if n, err := strconv.Atoi(s); err == nil {
					number++
					out[fmt.Sprintf("%s[%d]", list, number)] = setting{Type: "I", Registry: kind, ID: n}
				}
			}
			continue
		}
		if s == "}" {
			if len(sections) > 0 {
				sections = sections[:len(sections)-1]
			}
			continue
		}
		if strings.HasSuffix(s, "{") && !strings.Contains(s, "=") {
			sections = append(sections, strings.Trim(strings.TrimSuffix(s, "{"), " \""))
			continue
		}
		if len(s) < 4 || s[1] != ':' || !strings.ContainsRune("IBDS", rune(s[0])) {
			continue
		}
		key, value, scalar := strings.Cut(s[2:], "=")
		if !scalar && !strings.HasSuffix(key, "<") {
			continue
		}
		key = strings.Trim(strings.TrimSuffix(key, "<"), " \"")
		category := strings.Join(sections, ".")
		path := file + " / " + strings.TrimPrefix(category+"."+key, ".")
		set := setting{Type: s[:1]}
		if set.Type == "I" {
			set.Registry = registry(category, key)
		}
		if !scalar {
			list, kind, number = path, set.Registry, 0
			set.Type += "[]"
			set.Registry = ""
		} else if set.Type == "B" {
			if _, duplicate := out[path]; !duplicate {
				set.toggle = strings.ToLower(strings.TrimSpace(value))
			}
		} else if set.Registry != "" {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				continue
			}
			set.ID = n
		}
		out[path] = set
	}
	if list != "" || len(sections) != 0 {
		return fmt.Errorf("incomplete config")
	}
	return scanner.Err()
}

func configChanges(file string, jars []Jar, current map[int]map[string]setting, problems *[]Problem) error {
	history := map[string]configVersion{}
	if data, err := os.ReadFile(file); err == nil {
		if json.Unmarshal(data, &history) != nil || history == nil {
			return fmt.Errorf("invalid history")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	next := map[string]configVersion{}
	for i, values := range current {
		j := jars[i]
		if j.SHA1 == "" {
			continue
		}
		ids := slices.Clone(j.Index.Mods)
		if len(ids) == 0 {
			ids = slices.Clone(j.ModIDs)
		}
		if len(ids) == 0 {
			continue
		}
		slices.Sort(ids)
		key := strings.Join(ids, "|")
		prev := history[key]
		base := prev.Previous
		if prev.Jar != j.SHA1 {
			base = prev.Current
		}
		next[key] = configVersion{j.SHA1, values, base}
		var details []string
		for path, was := range base {
			now, ok := values[path]
			switch {
			case !ok && was.Registry != "":
				details = append(details, path+" is no longer present")
			case ok && was.Type != now.Type:
				details = append(details, path+" changed type from "+was.Type+" to "+now.Type)
			case ok && was.Registry != "" && now.Registry == was.Registry && was.ID != now.ID:
				details = append(details, fmt.Sprintf("%s changed from %d to %d", path, was.ID, now.ID))
			}
		}
		if len(details) > 0 {
			*problems = append(*problems, Problem{Jar: j.Name, Kind: KindConfigDiff, Details: details})
		}
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), file)
}

func ConfigProblems(root, cacheDir, mc string, jars []Jar) []Problem {
	return configProblems(root, cacheDir, mc, jars, nil)
}

func configProblems(root, cacheDir, mc string, jars []Jar, toggles configToggles) []Problem {
	if minor, err := strconv.Atoi(gameMinor(mc)); root == "" || err != nil || minor > 12 {
		return nil
	}
	dir := filepath.Join(root, "config")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	owners := configOwners(jars)
	current := map[int]map[string]setting{}
	var partial []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, path)
		file := filepath.ToSlash(rel)
		if err != nil {
			partial = append(partial, file)
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".cfg") {
			return nil
		}
		i := configOwner(owners, file)
		options := toggles[strings.ToLower(file)]
		if i < 0 && options == nil {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			partial = append(partial, file)
			return nil
		}
		defer f.Close()
		values := map[string]setting{}
		input := &io.LimitedReader{R: f, N: 2<<20 + 1}
		scan := bufio.NewScanner(input)
		scan.Buffer(nil, 2<<20)
		if readSettings(file, scan, values) != nil || input.N == 0 {
			partial = append(partial, file)
			return nil
		}
		for name := range options {
			options[name] = values[file+" / "+name].toggle
		}
		if len(values) == 0 || i < 0 {
			return nil
		}
		if current[i] == nil {
			current[i] = map[string]setting{}
		}
		for k, v := range values {
			current[i][k] = v
		}
		return nil
	})
	if err != nil {
		partial = append(partial, "config/")
	}
	type match struct {
		mod  int
		path string
	}
	slots := map[string][]match{}
	for i, values := range current {
		for path, s := range values {
			if s.Registry == "" || s.ID <= 0 && s.Registry != "dimension" {
				continue
			}
			key := s.Registry + " ID " + strconv.Itoa(s.ID)
			slots[key] = append(slots[key], match{i, path})
		}
	}
	issues := map[int][]string{}
	for key, uses := range slots {
		if len(uses) < 2 {
			continue
		}
		var paths []string
		affected := map[int]bool{}
		sections := map[string]bool{}
		for _, m := range uses {
			paths = append(paths, m.path)
			affected[m.mod] = true
			section, _, _ := strings.Cut(m.path, " / ")
			if idx := strings.LastIndex(m.path, "."); idx > len(section) {
				section = m.path[:idx]
			}
			sections[section] = true
		}
		if len(affected) == 1 && len(sections) == len(uses) {
			continue
		}
		slices.Sort(paths)
		for i := range affected {
			issues[i] = append(issues[i], key+" in "+strings.Join(paths, ", "))
		}
	}
	var problems []Problem
	for i, details := range issues {
		problems = append(problems, Problem{Jar: jars[i].Name, Kind: KindConfigID, Details: details})
	}
	if len(partial) == 0 && cacheDir != "" {
		key := fmt.Sprintf("%x.json", sha256.Sum256([]byte(filepath.Clean(root)+"|"+mc)))
		if err := configChanges(filepath.Join(cacheDir, "compat-config", key), jars, current, &problems); err != nil {
			partial = append(partial, "Could not read or save config history")
		}
	}
	if len(partial) > 0 {
		problems = append(problems, Problem{Kind: KindPartial, Details: partial})
	}
	return sorted(problems)
}
