package compat

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func checkBriefAdvice(t *testing.T, a Advice) {
	t.Helper()
	for _, sentence := range []string{a.Impact, a.Action} {
		if !strings.HasSuffix(sentence, ".") || strings.Contains(sentence, ". ") {
			t.Errorf("expected a single sentence, got %q", sentence)
		}
	}
}

func TestReviewCoverage(t *testing.T) {
	kinds := []Kind{KindAPI, KindJvmdg, KindMissing, KindDuplicate, KindGame, KindVersion, KindLinkage, KindAbstract,
		KindShadow, KindMixin, KindRuntime, KindUnreadable, KindPatch, KindOrder, KindTransform, KindForge, KindJava,
		KindJavaHint, KindSide, KindClientCode, KindConfigID, KindRegistryLog, KindConfigDiff, KindPartial}
	var problems []Problem
	for _, kind := range kinds {
		problems = append(problems, Problem{Jar: "a.jar", Kind: kind, Cause: "b.jar", Details: []string{"example"}, Severe: kind.severe()})
	}
	got := (Env{}).Review("", "", nil, problems)
	if len(got) != len(kinds) {
		t.Fatal(len(got))
	}
	for _, p := range got {
		if len(p.Advice) != 1 || p.Severe != p.Kind.severe() || len(p.Details) != 1 || p.Details[0] != "example" {
			t.Fatal(p)
		}
		a := p.Advice[0]
		checkBriefAdvice(t, a)
		if a.Risk == "" || a.Impact == (review{}).explain(Problem{}).Impact {
			t.Fatalf("no specific guidance for %s", p.Kind)
		}
	}
}

func TestReviewEvidence(t *testing.T) {
	env := Env{Platform: &Platform{Name: "LWJGL 2"}}
	jars := []Jar{{Name: "a.jar"}, {Name: "b.jar"}}
	for _, tc := range []struct {
		kind          Kind
		cause, detail string
		severe        bool
		risk, phrase  string
	}{
		{KindAPI, "b.jar", "Item.render()", false, possible, "Item.render()"},
		{KindAPI, "b.jar", "Item.render()", true, high, "undo the library update"},
		{KindAPI, "LWJGL 2", "GL.method()", false, possible, "profile's LWJGL"},
		{KindJvmdg, "", "missing class", true, high, "JvmDowngrader"},
		{KindMissing, "core", "", true, high, "core"},
		{KindShadow, "b.jar", "addon.A uses lib.Item.run() (void)", false, possible, "Item.run()"},
		{KindTransform, "b.jar", "Both transformers reference net.minecraft.world.World", false, low, "World"},
		{KindPatch, "", "Target class is absent (b.C)", false, low, "optional"},
		{KindPatch, "", "Cannot read rules", false, unknownRisk, "rule file"},
		{KindPatch, "", "No matching reference", false, possible, "no longer match"},
		{KindJavaHint, "", "b.C requires Java 17, detected Java 8", false, low, "Java 17"},
		{KindConfigID, "", "potion ID 25 in one.cfg, two.cfg", false, possible, "potion ID 25"},
		{KindUnreadable, "", "", true, unknownRisk, "open this archive"},
		{KindUnreadable, "", "example.class", true, unknownRisk, "Java classes"},
	} {
		p := Problem{Jar: "a.jar", Kind: tc.kind, Cause: tc.cause, Severe: tc.severe}
		if tc.detail != "" {
			p.Details = []string{tc.detail}
		}
		a := env.Review("", "", jars, []Problem{p})[0].Advice[0]
		checkBriefAdvice(t, a)
		if a.Risk != tc.risk || !strings.Contains(a.Impact+" "+a.Action+" "+strings.Join(a.Targets, ", "), tc.phrase) {
			t.Errorf("%s %q: %+v", tc.kind, tc.detail, a)
		}
	}
}

func TestReviewReport(t *testing.T) {
	ps := (Env{}).Review("", "", nil, []Problem{
		{Kind: KindAPI, Jar: "addon.jar", Cause: "lib.jar", Severe: true, Details: []string{"Item.use()"}},
		{Kind: KindAPI, Jar: "second.jar", Cause: "lib.jar", Severe: true, Details: []string{"Item.get()"}},
		{Kind: KindMissing, Jar: "other.jar", Cause: "core", Severe: true},
		{Kind: KindTransform, Jar: "addon.jar", Cause: "lib.jar"},
	})
	for _, file := range []string{"addon.jar", "lib.jar"} {
		summary, body, ok := strings.Cut(Summary(file, ps), "\n")
		if !ok || summary == "" || strings.Count(body, ps[0].Advice[0].Action) != 1 || strings.Contains(body, "core") || strings.Contains(body, low) ||
			!strings.Contains(body, "addon.jar + lib.jar  Item.use()") || strings.Contains(body, "second.jar + lib.jar  Item.get()") != (file == "lib.jar") {
			t.Fatalf("%s: %s", summary, body)
		}
	}
}

func TestReviewPastLog(t *testing.T) {
	root := t.TempDir()
	path := testWrite(t, root, "logs/latest.log", "Forge Mod Loader version 7.99.40.1614 for Minecraft 1.7.10 loading\n")
	when := time.Date(2024, 2, 12, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	env := Env{Runtime: DetectRuntime(root, "1.7.10")}
	ps := []Problem{{Kind: KindRegistryLog, Jar: "a.jar", Cause: "b.jar", Details: []string{"latest.log Potion ID 71: a -> b", "latest.log Potion ID 73: c -> d"}}}
	a := env.Review(root, "", nil, ps)[0].Advice[0]
	if !strings.Contains(a.Impact, "12 Feb 2024") || !slices.Equal(a.Targets, []string{"Potion IDs 71, 73"}) || a.Risk == high {
		t.Fatal(a)
	}
}

func TestMixinSettings(t *testing.T) {
	root := t.TempDir()
	env := Env{MCVersion: "1.7.10"}
	makeMod := func(file, name string) Jar {
		j := jar(file, nil, nil)
		j.Index.Mixins = []mixin{{Name: name, Targets: []string{"net/minecraft/block/Block"}, Selectors: []selector{{Annotation: "Overwrite", Member: "Mfunc_149729_e (I)Lnet/minecraft/block/Block;"}}}}
		return j
	}
	bug, hodge := makeMod("one.jar", bugtorchBlock), makeMod("two.jar", hodgepodgeBlock)
	run := func(a, b Jar) Advice {
		t.Helper()
		jars := []Jar{a, b}
		ps := env.Review(root, "", jars, Merge(Check(jars, env), nil))
		for _, p := range ps {
			if p.Kind == KindMixin && len(p.Advice) == 1 && len(p.Details) == 1 && !p.Severe {
				checkBriefAdvice(t, p.Advice[0])
				return p.Advice[0]
			}
		}
		t.Fatalf("missing mixin review: %+v", ps)
		return Advice{}
	}
	const filename = "config/bugtorch/mixins.cfg"
	const prefix = "\"performance improvements\" {\n B:fasterGetBlockByIdForAirBlocks="
	testWrite(t, root, "config/hodgepodge.cfg", "speedups {\n B:fastBlockLookup=true\n}\n")
	for _, v := range []string{"", "unknown", "false\n B:fasterGetBlockByIdForAirBlocks=true", "false\n B:fasterGetBlockByIdForAirBlocks=false"} {
		testWrite(t, root, filename, prefix+v+"\n}\n")
		if a := run(bug, hodge); !strings.Contains(a.Impact, "could not verify") {
			t.Fatal(a)
		}
	}
	testWrite(t, root, filename, prefix+"false\n")
	if a := run(hodge, bug); !strings.Contains(a.Impact, "could not verify") {
		t.Fatal(a)
	}
	testWrite(t, root, filename, prefix+"true\n}\n")
	if a := run(hodge, bug); a.Risk != possible || !strings.Contains(a.Action, "fasterGetBlockByIdForAirBlocks=false") ||
		!strings.Contains(strings.Join(a.Details, " "), filename) {
		t.Fatal(a)
	}
	testWrite(t, root, filename, prefix+"false\n}\n")
	if a := run(bug, hodge); a.Risk != "Off in config" || !strings.Contains(strings.Join(a.Details, " "), filename) || !strings.Contains(a.Action, "No change") {
		t.Fatal(a)
	}
	env.MCVersion = "1.20.1"
	if a := run(bug, hodge); a.Risk == "Off in config" {
		t.Fatal(a)
	}
}

func TestMixinSettingDetails(t *testing.T) {
	for _, f := range []mixinFinding{
		{left: bugtorchBlock, right: hodgepodgeBlock, bothOverwrite: true},
		{left: bugtorchPotion, right: hodgepodgePotion},
		{left: bugtorchSnow, right: angelicaSnow, bothOverwrite: true},
		{left: angelicaFont, right: "b/M"},
	} {
		f.detail = "method signature"
		a := (configToggles{}).mixinAdvice(Problem{mixins: []mixinFinding{f}})[0]
		checkBriefAdvice(t, a)
		if len(a.Details) != 1 || !strings.Contains(a.Details[0], mixinOptions[f.left].location()) || !strings.Contains(a.Details[0], f.detail) {
			t.Fatal(a)
		}
	}
}

func TestMixinMixedEvidence(t *testing.T) {
	f := mixinFinding{left: bugtorchBlock, right: hodgepodgeBlock, target: "minecraft/Block", bothOverwrite: true}
	g := mixinFinding{left: "a/M", right: "b/N", target: "minecraft/World", bothOverwrite: true}
	p := Problem{Kind: KindMixin, mixins: []mixinFinding{f, g, g, {left: "c/M", target: "api/Item"}}}
	root := t.TempDir()
	testWrite(t, root, "config/hodgepodge.cfg", "speedups {\n B:fastBlockLookup=false\n}\n")
	as := (Env{MCVersion: "1.7.10"}).Review(root, "", nil, []Problem{p})[0].Advice
	for _, a := range as {
		checkBriefAdvice(t, a)
	}
	if len(as) != 3 || as[0].Risk != "Off in config" || as[1].Risk != possible || !strings.Contains(as[2].Impact, "missing member") {
		t.Fatal(as)
	}
}

func TestSharedAdviceKeepsOverloads(t *testing.T) {
	ref1 := ref{Kind: refMethod, Owner: "lib/Item", Name: "run", Desc: "(I)V"}
	ref2 := ref1
	ref2.Desc = "(Z)V"
	p := apiProblem("a", "b", []ref{ref1, ref1})
	q := apiProblem("a", "b", []ref{ref2, {Owner: "lib/Missing"}})
	merged := (Env{}).Review("", "", nil, Merge([]Problem{p}, []Problem{q}))[0]
	if !merged.Severe || !slices.Equal(merged.Details, []string{"Item.run()", "lib.Missing"}) ||
		!slices.Equal(merged.Advice[0].Targets, []string{"Item.run()", "Missing"}) ||
		!slices.Equal(merged.Advice[0].Details, []string{"lib.Item.run(boolean) (void)", "lib.Item.run(int) (void)", "lib.Missing"}) {
		t.Fatal(merged)
	}
}

func TestSharedAdviceKeepsTargets(t *testing.T) {
	ps := (Env{}).Review("", "", nil, []Problem{
		{Kind: KindTransform, Jar: "a", Cause: "b", Details: []string{"Both transformers reference mod.A", "addon.Mixin and a transformer reference mod.A", "Both transformers reference mod.B"}},
		{Kind: KindTransform, Jar: "c", Cause: "d", Details: []string{"Both transformers reference mod.C"}},
		{Kind: KindShadow, Jar: "c", Cause: "d", Details: []string{"a.A uses pkg.Item.run(int) (void)", "b.B uses pkg.Item.run(int) (void)", "b.B uses pkg.Item.name (String)"}},
	})
	a, b, c := ps[0].Advice[0], ps[1].Advice[0], ps[2].Advice[0]
	if a.Impact != b.Impact || a.Action != b.Action || !slices.Equal(a.Targets, []string{"A", "B"}) || !slices.Equal(b.Targets, []string{"C"}) {
		t.Fatal(ps)
	}
	if !slices.Equal(c.Targets, []string{"Item.run()", "Item.name"}) || len(ps[2].Details) != 3 {
		t.Fatal(ps[2])
	}
}

func TestMixinAdviceLinksToItsOwnDetails(t *testing.T) {
	p := Problem{Kind: KindMixin, Details: []string{"A", "B", "C"}, mixins: []mixinFinding{
		{left: "a", right: "b", member: "Class.x()", detail: "C", bothOverwrite: true},
		{left: "a", right: "b", member: "Class.y()", detail: "B", bothOverwrite: true, sameBody: true},
		{left: "a", right: "b", member: "Class.z()", detail: "A"},
	}}
	as := (Env{}).Review("", "", nil, []Problem{p})[0].Advice
	for _, a := range as {
		checkBriefAdvice(t, a)
	}
	if len(as) != 2 || as[0].Risk != possible || as[1].Risk != low ||
		!strings.Contains(as[0].Impact, "override") || !strings.Contains(as[0].Impact, "fail") ||
		!slices.Equal(as[0].Targets, []string{"Class.x()", "Class.z()"}) || !slices.Equal(as[0].Details, []string{"A", "C"}) || !slices.Equal(as[1].Details, []string{"B"}) {
		t.Fatal(as)
	}
}

func TestCompareSimpleOverwrites(t *testing.T) {
	body := func(pool []entry, code ...byte) string {
		var b classBytes
		b.u4(0)
		b.u4(len(code))
		b.Write(code)
		b.u2(0, 0)
		return simpleBody(b.Bytes(), pool, 10)
	}
	pool := []entry{{}, {tag: 3, a: 92821}, {tag: 3, a: 92821}, {tag: 3, a: 92822}}
	key := body(pool, 30, 136, 18, 1, 104, 172)
	if key == "" || key != body(pool, 30, 136, 18, 2, 104, 172) || key == body(pool, 30, 136, 18, 3, 104, 172) {
		t.Fatal("constant pool resolution")
	}
	for _, code := range [][]byte{{184, 0, 1, 172}, {18, 99, 172}, {167, 0, 1, 172}, {18}} {
		if body(pool, code...) != "" {
			t.Fatal(code)
		}
	}
	a, b := jar("a.jar", nil, nil), jar("b.jar", nil, nil)
	for _, j := range []Jar{a, b} {
		j.Index.Mixins = []mixin{{Name: j.Name, Targets: []string{"net/minecraft/util/Map"}, Selectors: []selector{{Annotation: "Overwrite", Member: "Mkey (J)I", Body: key}}}}
	}
	jars := []Jar{a, b}
	for _, risk := range []string{low, possible} {
		ps := (Env{}).Review("", "", jars, Check(jars, Env{}))
		if len(ps) != 1 || ps[0].Advice[0].Risk != risk {
			t.Fatal(ps)
		}
		a.Index.Mixins[0].Selectors[0].Body = ""
	}
}
