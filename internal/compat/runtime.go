package compat

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Runtime struct {
	Forge, FML string
	Java       int
	Dedicated  bool
	logPath    string
	logTime    time.Time
}

type entryPoint struct {
	Name                   string
	Major                  int
	ClientOnly, ServerOnly bool
	ClientCalls            []string
}

func loadingPlugin(name string) bool {
	return name == "cpw/mods/fml/relauncher/IFMLLoadingPlugin" || name == "net/minecraftforge/fml/relauncher/IFMLLoadingPlugin"
}

func clientType(name string) bool {
	for _, prefix := range []string{"net/minecraft/client/", "net/minecraftforge/client/", "cpw/mods/fml/client/", "net/minecraftforge/fml/client/", "org/lwjgl/opengl/", "org/lwjgl/input/"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

var (
	loaderLog   = regexp.MustCompile("Forge Mod Loader version ([0-9.]+) for Minecraft ([^ ]+) loading")
	forgeLog    = regexp.MustCompile("MinecraftForge v([0-9.]+) Initialized")
	javaLog     = regexp.MustCompile("Java is [^\\r\\n]*?, version (?:1\\.)?([0-9]+)")
	registryLog = regexp.MustCompile("(?i)(potion|enchantment|dimension|biome)\\s*ID CONFLICT \\((-?[0-9]+)\\): (.{1,180}?)\\(class ([\\w.$]+)\\) was overridd?en by (.{1,180}?)\\(class ([\\w.$]+)\\)")
)

func prefixFile(path string, limit int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}

func DetectRuntime(root, mc string) Runtime {
	var rt Runtime
	if root == "" {
		return rt
	}
	_, errServer := os.Stat(filepath.Join(root, "server.properties"))
	rt.Dedicated = errServer == nil
	var latest time.Time
	for _, file := range []string{"logs/latest.log", "logs/fml-server-latest.log", "logs/fml-client-latest.log", "logs/debug.log", "ForgeModLoader-server-0.log", "ForgeModLoader-client-0.log"} {
		path := filepath.Join(root, file)
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || !st.ModTime().After(latest) {
			continue
		}
		data := prefixFile(path, 2<<20)
		loader := loaderLog.FindSubmatch(data)
		if loader == nil || mc != "" && string(loader[2]) != mc {
			continue
		}
		latest = st.ModTime()
		rt = Runtime{FML: string(loader[1]), Dedicated: strings.Contains(file, "-server-") || errServer == nil && !strings.Contains(file, "-client-"), logPath: path, logTime: latest}
		if m := javaLog.FindSubmatch(data); m != nil {
			rt.Java, _ = strconv.Atoi(string(m[1]))
		}
		if m := forgeLog.FindSubmatch(data); m != nil {
			rt.Forge = string(m[1])
		}
	}
	if rt.Forge == "" && mc != "" {
		versions := map[string]bool{}
		re := regexp.MustCompile("^" + regexp.QuoteMeta(mc) + "-([0-9]+(?:\\.[0-9]+){2,3})(?:-|$)")
		collect := func(s string) {
			if m := re.FindStringSubmatch(s); m != nil {
				versions[m[1]] = true
			}
		}
		if rt.Dedicated {
			files, _ := os.ReadDir(root)
			for _, f := range files {
				if strings.HasPrefix(f.Name(), "forge-") && strings.HasSuffix(f.Name(), ".jar") {
					collect(strings.TrimSuffix(strings.TrimPrefix(f.Name(), "forge-"), ".jar"))
				}
			}
		} else {
			dir := filepath.Join(root, "versions")
			dirs, _ := os.ReadDir(dir)
			lib := regexp.MustCompile("\"net\\.minecraftforge:forge:([^\"]+)\"")
			for _, d := range dirs {
				if !d.IsDir() {
					continue
				}
				data := prefixFile(filepath.Join(dir, d.Name(), d.Name()+".json"), 1<<20)
				for _, m := range lib.FindAllSubmatch(data, -1) {
					collect(string(m[1]))
				}
			}
		}
		if len(versions) == 1 {
			for v := range versions {
				rt.Forge = v
			}
		}
	}
	return rt
}

func (p *pack) registryProblems(path string, add func(Problem)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 32<<20))
	scan.Buffer(nil, 2<<20)
	byPair := map[[2]int][]string{}
	for scan.Scan() {
		if !bytes.Contains(scan.Bytes(), []byte("ID CONFLICT")) {
			continue
		}
		m := registryLog.FindStringSubmatch(scan.Text())
		if m == nil {
			continue
		}
		a, b := p.owners[strings.ReplaceAll(m[4], ".", "/")], p.owners[strings.ReplaceAll(m[6], ".", "/")]
		if len(a) != 1 || len(b) != 1 || a[0] == b[0] {
			continue
		}
		pair := [2]int{a[0], b[0]}
		byPair[pair] = append(byPair[pair], fmt.Sprintf("%s %s ID %s: %s (%s) -> %s (%s)", filepath.Base(path), m[1], m[2], m[3], m[4], m[5], m[6]))
	}
	for pair, details := range byPair {
		add(Problem{Jar: p.jars[pair[0]].Name, Cause: p.jars[pair[1]].Name, Kind: KindRegistryLog, Details: details})
	}
}

func (p *pack) runtimeProblems(rt Runtime, add func(Problem)) {
	if rt.logPath != "" {
		p.registryProblems(rt.logPath, add)
	}
	for _, j := range p.jars {
		for _, spec := range requirementSpecs(j) {
			id, rng, ok := strings.Cut(spec, "@")
			if !ok {
				continue
			}
			var v string
			switch strings.ToLower(strings.TrimSpace(id)) {
			case "forge", "minecraftforge":
				v = rt.Forge
			case "fml":
				v = rt.FML
			}
			if v == "" {
				continue
			}
			if in, parsed := fmlRangeContains(rng, v); parsed && !in && !p.depFixed(j, spec) {
				add(Problem{Jar: j.Name, Kind: KindForge, Details: []string{fmt.Sprintf("Requires %s %s, detected %s", id, rng, v)}})
			}
		}
		var java, client, side []string
		for _, e := range j.Index.Entries {
			if rt.Dedicated && e.ClientOnly {
				client = append(client, dotted(e.Name)+" is marked client-only")
				continue
			}
			if !rt.Dedicated && e.ServerOnly {
				continue
			}
			if rt.Java > 0 && e.Major > rt.Java+44 {
				java = append(java, javaMismatch(e.Name, e.Major, rt.Java))
			}
			if !rt.Dedicated {
				continue
			}
			if c := j.Index.Classes[e.Name]; c != nil {
				for _, parent := range append([]string{c.Super}, c.Ifaces...) {
					if clientType(parent) {
						side = append(side, dotted(e.Name)+" inherits from "+dotted(parent))
					}
				}
			}
			for _, call := range e.ClientCalls {
				client = append(client, dotted(e.Name)+"."+call)
			}
		}
		if len(java) > 0 {
			add(Problem{Jar: j.Name, Kind: KindJava, Details: java})
		} else if rt.Java > 0 && j.Index.MaxMajor > rt.Java+44 {
			add(Problem{Jar: j.Name, Kind: KindJavaHint, Details: []string{javaMismatch(j.Index.MaxClass, j.Index.MaxMajor, rt.Java)}})
		}
		if len(client) > 0 {
			add(Problem{Jar: j.Name, Kind: KindClientCode, Details: client})
		}
		if len(side) > 0 {
			add(Problem{Jar: j.Name, Kind: KindSide, Details: side})
		}
	}
}

func javaMismatch(name string, major, java int) string {
	return fmt.Sprintf("%s requires Java %d, detected Java %d", dotted(name), major-44, java)
}

func ServerProblems(paths []string, jars []Jar) []Problem {
	installed := map[string][]string{}
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		installed[name] = append(installed[name], path)
	}
	var problems []Problem
	for _, j := range jars {
		files := installed[strings.ToLower(j.Name)]
		if len(files) == 0 || j.SHA1 == "" {
			continue
		}
		p := pack{jars: []Jar{j}}
		var found []Problem
		p.runtimeProblems(Runtime{Dedicated: true}, func(pr Problem) {
			pr.Severe = pr.Kind.severe()
			found = append(found, pr)
		})
		if len(found) == 0 {
			continue
		}
		for _, file := range files {
			if hash, err := fileSHA1(file); err == nil && hash == j.SHA1 {
				problems = append(problems, found...)
				break
			}
		}
	}
	return sorted(problems)
}
