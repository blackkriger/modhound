package compat

import (
	"archive/zip"
	"bytes"
	"encoding/gob"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const indexVersion = 9

type Class struct {
	Super   string
	Ifaces  []string
	Members []string
	Flags   []uint16
	Access  uint16
	Calls   []call
}

type DepDecl struct {
	Artifact string
	Version  string
	MinJava  int
	MaxJava  int
}

type Index struct {
	Version      int
	Classes      map[string]*Class
	Refs         []ref
	Uses         []string
	ModIDs       []string
	Mods         []string
	GameRanges   []string
	Deps         map[string][]string
	Versions     map[string]string
	Jvmdg        []string
	Decls        []DepDecl
	Fixes        []Fix
	AccessRules  []accessRule
	Mixins       []mixin
	Transformed  []string
	Guarded      []call
	Unreadable   []string
	InvalidFixes bool
	Entries      []entryPoint
	MaxMajor     int
	MaxClass     string
}

type Fix struct {
	Classes []string `json:"classes"`
	Refs    []string `json:"refs"`
	Deps    []string `json:"deps"`
}

const fixesFile = "META-INF/modhound-fixes.json"

const jvmdgPrefix = "xyz/wagyourtail/jvmdg/"

func (x *Index) has(className, m string) bool {
	c := x.Classes[className]
	return c != nil && slices.Contains(c.Members, m)
}

func Load(path, sha1, cacheDir string) (*Index, error) {
	cachePath := ""
	if cacheDir != "" && sha1 != "" {
		cachePath = filepath.Join(cacheDir, "compat", sha1+".gob")
		if f, err := os.Open(cachePath); err == nil {
			var x Index
			err := gob.NewDecoder(f).Decode(&x)
			f.Close()
			if err == nil && x.Version == indexVersion {
				if st, err := os.Stat(cachePath); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
					now := time.Now()
					os.Chtimes(cachePath, now, now)
				}
				return &x, nil
			}
		}
	}
	x, err := build(path)
	if err != nil {
		return nil, err
	}
	if cachePath != "" {
		var buf bytes.Buffer
		if gob.NewEncoder(&buf).Encode(x) == nil && os.MkdirAll(filepath.Dir(cachePath), 0o755) == nil {
			tmp := cachePath + ".tmp"
			if os.WriteFile(tmp, buf.Bytes(), 0o644) == nil {
				os.Rename(tmp, cachePath)
			}
		}
	}
	return x, nil
}

var depsJSON = regexp.MustCompile(`^META-INF/\w+\.json$`)

func build(path string) (*Index, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	x := &Index{Version: indexVersion, Classes: map[string]*Class{}, Deps: map[string][]string{}, Versions: map[string]string{}}
	var parsed []*class
	x.AccessRules = readAccessRules(z.File)
	var mappings map[string]map[string]string
	for _, f := range z.File {
		switch {
		case strings.HasSuffix(f.Name, ".class") && !strings.HasPrefix(f.Name, "META-INF/versions/"):
			data, err := read(f)
			if err != nil {
				x.Unreadable = append(x.Unreadable, f.Name)
				continue
			}
			c, err := parseClass(data)
			if err != nil {
				x.Unreadable = append(x.Unreadable, f.Name)
				continue
			}
			info := c.Class
			x.Classes[c.Name] = &info
			if c.Major > x.MaxMajor && c.Name != "module-info" && !strings.HasPrefix(f.Name, "META-INF/") {
				x.MaxMajor, x.MaxClass = c.Major, c.Name
			}
			if c.Mod != "" || slices.ContainsFunc(c.Ifaces, loadingPlugin) {
				x.Entries = append(x.Entries, entryPoint{c.Name, c.Major, c.ClientOnly, c.ServerOnly, c.ClientCalls})
			}
			x.Transformed = append(x.Transformed, c.Transforms...)
			x.Guarded = append(x.Guarded, c.Guarded...)
			if len(c.Targets) > 0 && len(c.Mixins) > 0 {
				x.Mixins = append(x.Mixins, mixin{Name: c.Name, Targets: c.Targets, Selectors: c.Mixins})
			}
			parsed = append(parsed, c)
		case strings.HasSuffix(f.Name, "refmap.json"):
			if data, err := read(f); err == nil {
				var refmap struct{ Mappings map[string]map[string]string }
				if json.Unmarshal(data, &refmap) == nil {
					if mappings == nil {
						mappings = map[string]map[string]string{}
					}
					for name, values := range refmap.Mappings {
						mappings[name] = values
					}
				}
			}
		case f.Name == fixesFile:
			data, err := read(f)
			var root struct {
				Fixes []Fix `json:"fixes"`
			}
			if err != nil || json.Unmarshal(data, &root) != nil || root.Fixes == nil {
				x.InvalidFixes = true
			} else {
				x.Fixes = append(x.Fixes, root.Fixes...)
			}
		case f.Name == "version.properties":
			if data, err := read(f); err == nil {
				for _, line := range strings.Split(string(data), "\n") {
					if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && strings.HasSuffix(k, ".version") {
						id := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(k, ".version")))
						if x.Versions[id] == "" {
							x.Versions[id] = strings.TrimSpace(v)
						}
					}
				}
			}
		case depsJSON.MatchString(f.Name):
			if data, err := read(f); err == nil {
				x.Decls = append(x.Decls, parseDecls(data)...)
			}
		}
	}
	for _, m := range x.Mixins {
		m.remap(mappings[m.Name])
	}
	refs := map[ref]bool{}
	uses := map[string]bool{}
	jvmdg := map[string]bool{}
	for _, c := range parsed {
		x.ModIDs = append(x.ModIDs, c.ModIDs...)
		if c.Mod != "" {
			x.Mods = append(x.Mods, c.Mod)
			if c.GameRange != "" && !slices.Contains(x.GameRanges, c.GameRange) {
				x.GameRanges = append(x.GameRanges, c.GameRange)
			}
		}
		for id, v := range c.Versions {
			x.Versions[id] = v
		}
		if c.Mod != "" && len(c.Deps) > 0 {
			id := c.Mod
			x.Deps[id] = append(x.Deps[id], c.Deps...)
		}
		for _, name := range c.Classes {
			switch {
			case strings.HasPrefix(name, jvmdgPrefix):
				if x.Classes[name] == nil {
					jvmdg[name] = true
				}
			case x.Classes[name] == nil:
				uses[name] = true
			}
		}
		for _, r := range c.Refs {
			if strings.HasPrefix(r.Owner, jvmdgPrefix) || x.has(r.Owner, member(r.Kind, r.Name, r.Desc)) {
				continue
			}
			refs[r] = true
		}
	}
	for r := range refs {
		x.Refs = append(x.Refs, r)
	}
	for name := range uses {
		x.Uses = append(x.Uses, name)
	}
	for name := range jvmdg {
		x.Jvmdg = append(x.Jvmdg, name)
	}
	return x, nil
}

func read(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, 16<<20))
}

func parseDecls(data []byte) []DepDecl {
	var root struct {
		Identifier   string                         `json:"identifier"`
		MinJava      int                            `json:"minJava"`
		MaxJava      int                            `json:"maxJava"`
		Dependencies map[string]map[string][]string `json:"dependencies"`
	}
	if json.Unmarshal(data, &root) != nil || root.Identifier != "falsepatternlib_dependencies" {
		return nil
	}
	var out []DepDecl
	for _, sides := range root.Dependencies {
		for _, list := range sides {
			for _, spec := range list {
				parts := strings.Split(spec, ":")
				if len(parts) < 3 {
					continue
				}
				out = append(out, DepDecl{Artifact: parts[0] + ":" + parts[1], Version: parts[2], MinJava: root.MinJava, MaxJava: root.MaxJava})
			}
		}
	}
	return out
}

func PruneCache(cacheDir string, unused time.Duration) {
	dir := filepath.Join(cacheDir, "compat")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".gob") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > unused {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func coveredRefs(path string, repairs map[string]map[string]bool) map[string]bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil
	}
	defer z.Close()
	out := map[string]bool{}
	record := func(key string, covered bool) {
		if previous, ok := out[key]; !ok || previous {
			out[key] = covered
		}
	}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".class") || strings.HasPrefix(f.Name, "META-INF/versions/") {
			continue
		}
		data, err := read(f)
		if err != nil {
			return nil
		}
		c, err := parseClass(data)
		if err != nil {
			return nil
		}
		fixed := repairs[c.Name]
		for _, r := range c.Refs {
			name := r.Owner + "." + r.Name
			record(name+" "+r.Desc, fixed[name] || fixed[name+" "+r.Desc])
		}
		for _, name := range c.Classes {
			record(name, fixed[name])
		}
	}
	return out
}
