package compat

import (
	"slices"
	"strings"
	"testing"
)

func jar(name string, ids, requires []string, annotated ...string) Jar {
	x := &Index{Classes: map[string]*Class{}, ModIDs: ids, Deps: map[string][]string{}}
	if len(ids) > 0 && len(annotated) > 0 {
		x.Deps[ids[0]] = annotated
	}
	return Jar{Name: name, Index: x, Requires: requires}
}

func TestMissingRequiredMods(t *testing.T) {
	jars := []Jar{
		jar("a.jar", []string{"a"}, []string{"b", "Forge@[10.13,)"}, "required-after:gtnhlib@[0.5,);after:optional;required-before:c"),
		jar("b.jar", []string{"B"}, nil),
	}
	var got []string
	for _, p := range Check(jars, Env{}) {
		if p.Kind == KindMissing {
			got = append(got, p.Jar+":"+p.Cause)
		}
	}
	slices.Sort(got)
	if want := []string{"a.jar:c", "a.jar:gtnhlib"}; !slices.Equal(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func TestRequirementsFromInfoAndAnnotation(t *testing.T) {
	a := jar("a.jar", []string{"a"}, []string{"b"}, "required-after:gtnhlib")
	var got []string
	for _, p := range Check([]Jar{a}, Env{}) {
		if p.Kind == KindMissing {
			got = append(got, p.Cause)
		}
	}
	slices.Sort(got)
	if want := []string{"b", "gtnhlib"}; !slices.Equal(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func TestSplitOutsideBrackets(t *testing.T) {
	got := SplitOutsideBrackets("required-after:x@[1.0,2.0);required-after:y,z@(,3]")
	want := []string{"required-after:x@[1.0,2.0);required-after:y", "z@(,3]"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestMergeSeverity(t *testing.T) {
	found := []Problem{
		{Jar: "x.jar", Kind: KindAPI, Cause: "lib.jar", Details: []string{"A.b()"}},
		{Jar: "y.jar", Kind: KindAPI, Cause: "lib.jar", Details: []string{"C.d"}},
		{Jar: "z.jar", Kind: KindMissing, Cause: "q"},
	}
	introduced := []Problem{
		{Jar: "x.jar", Kind: KindAPI, Cause: "lib.jar", Details: []string{"A.e()"}},
		{Jar: "w.jar", Kind: KindAPI, Cause: "lib.jar", Details: []string{"F.g"}},
	}
	severe := map[string]bool{}
	details := map[string][]string{}
	for _, p := range Merge(found, introduced) {
		severe[p.Jar] = p.Severe
		details[p.Jar] = p.Details
	}
	if !severe["x.jar"] || severe["y.jar"] || !severe["z.jar"] || !severe["w.jar"] {
		t.Fatalf("severity = %v", severe)
	}
	if !slices.Equal(details["x.jar"], []string{"A.b()", "A.e()"}) {
		t.Fatalf("details = %v", details["x.jar"])
	}
}

func TestSummary(t *testing.T) {
	problems := []Problem{
		{Jar: "x.jar", Kind: KindAPI, Cause: "lib.jar"},
		{Jar: "lib.jar", Kind: KindMissing, Cause: "core"},
		{Jar: "lib.jar", Kind: KindJvmdg},
	}
	want := "may break x.jar; needs JvmDowngrader classes the modpack does not have; requires core, not in the modpack"
	if got := Summary("lib.jar", problems); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestIntroducedKeepsOnlyNew(t *testing.T) {
	old := jar("a-1.jar", []string{"a"}, []string{"b"})
	old.Index.Jvmdg = []string{"xyz/wagyourtail/jvmdg/j17/Stub"}
	problems := []Problem{
		{Jar: "a-2.jar", Kind: KindMissing, Cause: "b"},
		{Jar: "a-2.jar", Kind: KindMissing, Cause: "c"},
		{Jar: "a-2.jar", Kind: KindJvmdg, Cause: "JvmDowngrader 1.0 (x.jar)", Details: []string{"xyz.wagyourtail.jvmdg.j17.Stub", "xyz.wagyourtail.jvmdg.j21.New"}},
		{Jar: "other.jar", Kind: KindMissing, Cause: "b"},
	}
	var got []string
	for _, p := range Introduced(problems, "a-2.jar", old) {
		got = append(got, p.Jar+":"+p.Cause+":"+strings.Join(p.Details, ","))
	}
	want := []string{"a-2.jar:c:", "a-2.jar:JvmDowngrader 1.0 (x.jar):xyz.wagyourtail.jvmdg.j21.New", "other.jar:b:"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestReplacedInheritedFromPlatform(t *testing.T) {
	lib := func(members ...string) *Index {
		return &Index{Classes: map[string]*Class{"lib/Event": {Super: "cpw/mods/fml/common/eventhandler/Event", Members: members}}, Deps: map[string][]string{}}
	}
	user := &Index{Classes: map[string]*Class{}, Deps: map[string][]string{}, Refs: []ref{
		{Kind: refMethod, Owner: "lib/Event", Name: "setEnergy", Desc: "(I)V"},
		{Kind: refMethod, Owner: "lib/Event", Name: "func_1_a", Desc: "()V"},
	}}
	jars := []Jar{{Name: "lib-2.jar", Index: lib()}, {Name: "user.jar", Index: user}}
	old := map[string]*Index{"lib-2.jar": lib(member(refMethod, "setEnergy", "(I)V"), member(refMethod, "func_1_a", "()V"))}
	ps := Replaced(jars, old, Env{})
	if len(ps) != 1 || !slices.Equal(ps[0].Details, []string{"Event.setEnergy()"}) {
		t.Fatalf("got %+v", ps)
	}
}

func TestDuplicateMods(t *testing.T) {
	a := jar("a-1.jar", []string{"a"}, nil)
	a.Index.Mods = []string{"A"}
	b := jar("a-2.jar", []string{"a"}, nil)
	b.Index.Mods = []string{"a"}
	c := jar("lib.jar", []string{"a"}, nil)
	var got []string
	for _, p := range Check([]Jar{a, b, c}, Env{}) {
		if p.Kind == KindDuplicate {
			got = append(got, p.Jar+"<"+p.Cause)
		}
	}
	if want := []string{"a-1.jar<a-2.jar", "a-2.jar<a-1.jar"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestGameVersionMismatch(t *testing.T) {
	var jars []Jar
	for name, v := range map[string]string{"a.jar": "1.12.2", "b.jar": "1.7.10", "c.jar": "1.7.x", "d.jar": "${mcversion}", "e.jar": "1.2.DEV", "f.jar": "", "g.jar": "[1.7.10]"} {
		jars = append(jars, Jar{Name: name, Index: &Index{Classes: map[string]*Class{}, Deps: map[string][]string{}}, MCVersion: v})
	}
	var got []string
	for _, p := range Check(jars, Env{MCVersion: "1.7.10"}) {
		if p.Kind == KindGame {
			got = append(got, p.Jar+" "+p.Cause)
		}
	}
	if want := []string{"a.jar 1.12.2"}; !slices.Equal(got, want) {
		t.Fatalf("game problems = %v, want %v", got, want)
	}
}

func TestConstructorsAreNotInherited(t *testing.T) {
	lib := &Index{Classes: map[string]*Class{
		"lib/Base": {Super: "java/lang/Object", Members: []string{member(refMethod, "<init>", "(I)V")}},
		"lib/Foo":  {Super: "lib/Base", Members: []string{member(refMethod, "<init>", "()V")}},
	}, Deps: map[string][]string{}}
	user := &Index{Classes: map[string]*Class{}, Deps: map[string][]string{}, Refs: []ref{
		{Kind: refMethod, Owner: "lib/Foo", Name: "<init>", Desc: "(I)V"},
		{Kind: refMethod, Owner: "lib/Foo", Name: "<init>", Desc: "()V"},
		{Kind: refMethod, Owner: "lib/Foo", Name: "hashCode", Desc: "()I"},
	}}
	var got []string
	for _, p := range Check([]Jar{{Name: "lib.jar", Index: lib}, {Name: "user.jar", Index: user}}, Env{}) {
		got = append(got, p.Details...)
	}
	if want := []string{"new Foo()"}; !slices.Equal(got, want) {
		t.Fatalf("details = %v, want %v", got, want)
	}
}

func TestFMLRanges(t *testing.T) {
	cases := []struct {
		rng, version string
		want         bool
	}{
		{"[0.10,0.11)", "0.11.0", false},
		{"[0.10,0.11)", "0.10.15", true},
		{"[0.10,0.11)", "0.11.0-beta", true},
		{"[0.10,0.11)", "0.11-SNAPSHOT", true},
		{"[1.5.64-gtnh,)", "1.5.117-gtnh", true},
		{"[1.5.64-gtnh,)", "1.5.63-gtnh", false},
		{"[2.3.49-1.7.10,)", "2.3.48-1.7.10", false},
		{"[1.0,2.0)", "2.0-rc1", true},
		{"[1.0,2.0)", "2.0", false},
		{"[1.0]", "1.0-final", true},
		{"(,1.0]", "1.0-sp", false},
		{"[rv3-beta-600,)", "rv3-beta-1099-GTNH", true},
		{"[rv3-beta-600,)", "rv3-beta-599", false},
		{"[0.0.1,)", "@VERSION@", false},
		{"[1.0,1.1),[1.2,)", "1.1.5", false},
		{"[1.0,1.1),[1.2,)", "1.2", true},
		{"[0.3.2,1.7.10),[1.7.10-0.3.2,)", "1.7.10-0.3.2.jenkins191", true},
	}
	for _, c := range cases {
		if got, ok := fmlRangeContains(c.rng, c.version); !ok || got != c.want {
			t.Errorf("%s contains %s = %v %v, want %v", c.rng, c.version, got, ok, c.want)
		}
	}
	if _, ok := fmlRangeContains("1.0", "2.0"); ok {
		t.Error("a bare version is a recommendation, not a range")
	}
}

func TestVersionRangeProblems(t *testing.T) {
	lib := &Index{Classes: map[string]*Class{"lib/Main": {}}, ModIDs: []string{"OpenMods", "Mantle"}, Mods: []string{"OpenMods", "Mantle"}, Versions: map[string]string{"openmods": "0.11.0", "mantle": "1.7.10-0.3.2.jenkins191"}, Deps: map[string][]string{}}
	user := func(name string) *Index {
		return &Index{Classes: map[string]*Class{name: {}}, ModIDs: []string{name}, Mods: []string{name}, Deps: map[string][]string{strings.ToLower(name): {"required-after:OpenMods@[0.10,0.11);required-after:Mantle@[0.3.2,1.7.10),[1.7.10-0.3.2,);after:Other"}}}
	}
	patch := &Index{Classes: map[string]*Class{}, Deps: map[string][]string{}, Fixes: []Fix{{Classes: []string{"b/Mod"}, Deps: []string{"OpenMods@[0.10,0.11)"}}}}
	var got []string
	for _, p := range Check([]Jar{{Name: "lib.jar", Index: lib}, {Name: "a.jar", Index: user("a/Mod")}, {Name: "b.jar", Index: user("b/Mod")}, {Name: "patch.jar", Index: patch}}, Env{}) {
		if p.Kind == KindVersion {
			got = append(got, p.Jar+" "+p.Cause+" "+strings.Join(p.Details, ";"))
		}
	}
	if want := []string{"a.jar lib.jar OpenMods [0.10,0.11), found 0.11.0"}; !slices.Equal(got, want) {
		t.Fatalf("version problems = %v, want %v", got, want)
	}
}
