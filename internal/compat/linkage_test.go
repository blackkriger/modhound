package compat

import (
	"strings"
	"testing"
)

func expectProblem(t *testing.T, got []Problem, kind Kind, severe bool, detail string) {
	t.Helper()
	if len(got) != 1 || got[0].Kind != kind || got[0].Severe != severe || !strings.Contains(strings.Join(got[0].Details, "\n"), detail) {
		t.Fatalf("want %s containing %q, severe=%v, got %+v", kind, detail, severe, got)
	}
}

func expectClean(t *testing.T, jars ...Jar) {
	t.Helper()
	if problems := Check(jars, Env{}); len(problems) != 0 {
		t.Fatalf("unexpected problems: %+v", problems)
	}
}

func examplePair() (Jar, Jar) {
	caller, provider := jar("addon.jar", nil, nil), jar("base.jar", nil, nil)
	caller.Index.Classes["addon/Reader"] = &Class{
		Access: accPublic, Super: "java/lang/Object",
		Members: []string{"Mread ()V"}, Flags: []uint16{accPublic},
		Calls: []call{{Owner: "api/Item", Member: "Fname Ljava/lang/String;", Op: 180, Caller: 1}},
	}
	provider.Index.Classes["api/Item"] = &Class{
		Access: accPublic, Super: "java/lang/Object",
		Members: []string{"Fname Ljava/lang/String;"}, Flags: []uint16{accPublic},
	}
	return caller, provider
}

func TestLinkage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    byte
		flags uint16
		want  string
	}{
		{"private", 180, accPrivate, "private member"},
		{"protected", 180, accProtected, "protected member"},
		{"package", 180, 0, "package-private member"},
		{"static", 178, accPublic, "expected a static member"},
		{"instance", 181, accPublic | accStatic, "expected an instance member"},
		{"write final", 181, accPublic | accFinal, "write to a final field"},
		{"read final", 180, accPublic | accFinal, ""},
		{"interface", 185, accPublic, "expected an interface"},
		{"static method", 184, accPublic, "expected a static member"},
		{"virtual method", 182, accPublic | accStatic, "expected an instance member"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := examplePair()
			use := &a.Index.Classes["addon/Reader"].Calls[0]
			base := b.Index.Classes["api/Item"]
			use.Op, base.Flags[0] = tc.op, tc.flags
			if tc.op >= 182 {
				use.Member = "Mcall (I[Ljava/lang/String;)V"
				base.Members[0] = use.Member
			}
			if tc.want == "" {
				expectClean(t, a, b)
				return
			}
			problems := Check([]Jar{a, b}, Env{})
			expectProblem(t, problems, KindLinkage, true, tc.want)
			if problems[0].Jar != a.Name || problems[0].Cause != b.Name || !strings.Contains(problems[0].Details[0], "addon.Reader.read() uses api.Item.") || Summary(a.Name, problems) == "" || Summary(b.Name, problems) == "" {
				t.Fatalf("missing context: %+v", problems)
			}
		})
	}
}

func TestInheritanceAccessAndFixScope(t *testing.T) {
	a, b := examplePair()
	child, base := a.Index.Classes["addon/Reader"], b.Index.Classes["api/Item"]
	child.Super = "api/Item"
	base.Flags[0] = accProtected
	expectClean(t, a, b)
	base.Access |= accFinal
	expectProblem(t, Check([]Jar{a, b}, Env{}), KindLinkage, true, "extends final class")
	b.Index.AccessRules = []accessRule{{Class: "api/Item", Visibility: accPublic, RemoveFinal: true}}
	expectClean(t, a, b)
	base.Flags[0] = accPrivate
	b.Index.Transformed = []string{"api/Item"}
	expectProblem(t, Check([]Jar{a, b}, Env{}), KindRuntime, false, "private member")
	b.Index.Transformed = nil
	patch := jar("patch.jar", nil, nil)
	patch.Index.Fixes = []Fix{{Classes: []string{"addon/Reader"}, Refs: []string{"api/Item.name"}}}
	expectClean(t, a, b, patch)
	a.Index.Classes["addon/Other"] = child
	expectProblem(t, Check([]Jar{a, b, patch}, Env{}), KindLinkage, true, "addon.Other")
}

func TestFinalMethodChangedInAncestor(t *testing.T) {
	a, b := examplePair()
	child := a.Index.Classes["addon/Reader"]
	child.Super = "addon/Middle"
	a.Index.Classes[child.Super] = &Class{Super: "api/Item", Access: accPublic}
	base := b.Index.Classes["api/Item"]
	base.Members = append(base.Members, "Mread ()V")
	base.Flags = append(base.Flags, accPublic|accFinal)
	expectProblem(t, Check([]Jar{a, b}, Env{}), KindLinkage, true, "overrides final method api.Item.read()")
	b.Index.AccessRules = []accessRule{{Class: "api/Item", Member: "read()V", Visibility: accPublic, RemoveFinal: true}}
	expectClean(t, a, b)
}

func TestAbstractContracts(t *testing.T) {
	a, b := examplePair()
	const key = "Mactivate (I)Z"
	child, base := a.Index.Classes["addon/Reader"], b.Index.Classes["api/Item"]
	child.Calls, child.Ifaces = nil, []string{"api/Item"}
	base.Access |= accInterface | accAbstract
	base.Members[0], base.Flags[0] = key, accPublic|accAbstract
	expectClean(t, a, b)
	dispatch := &Class{Access: accPublic, Calls: []call{{Owner: "api/Item", Member: key, Op: 185}}}
	b.Index.Classes["api/Dispatch"] = dispatch
	check := func() {
		t.Helper()
		expectProblem(t, Check([]Jar{a, b}, Env{}), KindAbstract, true, "addon.Reader does not implement api.Item.activate(int)")
	}
	check()
	dispatch.Calls[0].Guards = guardAbstract
	expectClean(t, a, b)
	dispatch.Calls[0].Guards = guardMissing
	check()
	child.Access |= accAbstract
	expectClean(t, a, b)
	child.Access = accPublic
	child.Super = "external/Unknown"
	expectClean(t, a, b)
	child.Super = "addon/Base"
	a.Index.Classes[child.Super] = &Class{Access: accPublic | accAbstract, Members: []string{key}, Flags: []uint16{accPublic}}
	expectClean(t, a, b)
	child.Super = "java/lang/Object"
	child.Members[0], child.Flags[0] = key, accStatic|accPublic
	check()
	child.Flags[0] = accPublic
	expectClean(t, a, b)
	child.Members = nil
	base.Flags[0] = accPublic
	expectClean(t, a, b)
}

func TestDuplicateClassAPIs(t *testing.T) {
	a, b := examplePair()
	copy := jar("bundled.jar", nil, nil)
	item := *b.Index.Classes["api/Item"]
	copy.Index.Classes["api/Item"] = &item
	expectClean(t, a, b, copy)
	item.Members = nil
	expectProblem(t, Check([]Jar{a, b, copy}, Env{}), KindShadow, false, "api.Item.name")
	a.Index.Classes["addon/Reader"].Calls = nil
	expectClean(t, a, b, copy)
}

func TestMixinTargets(t *testing.T) {
	a, b := examplePair()
	target := b.Index.Classes["api/Item"]
	target.Members = []string{"Mfunc_01 ()V"}
	m := mixin{Name: "addon/M", Targets: []string{"api/Item"}, Selectors: []selector{{Annotation: "Overwrite", Member: "Mrun ()V"}}}
	a.Index.Mixins = []mixin{m}
	expectProblem(t, Check([]Jar{a, b}, Env{}), KindMixin, false, "@Overwrite targets missing api.Item.run()")
	m.remap(map[string]string{"run()V": "Lapi/Item;func_01()V"})
	expectClean(t, a, b)
	other := jar("other.jar", nil, nil)
	other.Index.Mixins = []mixin{{Name: "other/M", Targets: m.Targets, Selectors: m.Selectors}}
	expectProblem(t, Check([]Jar{a, b, other}, Env{}), KindMixin, false, "both overwrite api.Item.func_01()")
	expectClean(t, a, other)
}

func TestRemovedClassAfterBothModsUpdated(t *testing.T) {
	a, b := examplePair()
	a.Index.Uses = []string{"api/Item"}
	previous := map[string]*Index{a.Name: a.Index, b.Name: b.Index}
	b.Index = &Index{Classes: map[string]*Class{}}
	jars := []Jar{a, b}
	expectClean(t, a, b)
	expectProblem(t, Merge(Check(jars, Env{}), Replaced(jars, previous, Env{})), KindAPI, true, "api.Item")
	b.Index.Transformed = []string{"api/Item"}
	if got := Replaced(jars, previous, Env{}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestExplicitGameRanges(t *testing.T) {
	m := jar("example.jar", nil, nil)
	m.MCVersion = "1.7.2"
	m.Index.GameRanges = []string{"[1.7.2]"}
	problems := Check([]Jar{m}, Env{MCVersion: "1.7.10"})
	expectProblem(t, problems, KindGame, true, "1.7.10")
	if problems[0].Cause != "[1.7.2]" {
		t.Fatal(problems)
	}
	m.Index.GameRanges = []string{"[1.7.2,1.9)"}
	if problems := Check([]Jar{m}, Env{MCVersion: "1.8.9"}); len(problems) != 0 {
		t.Fatal(problems)
	}
	m.Index.GameRanges = []string{"[@MCVERSION@]", "[1.7.x]"}
	if problems := Check([]Jar{m}, Env{MCVersion: "1.7.10"}); len(problems) != 0 {
		t.Fatal(problems)
	}
}
