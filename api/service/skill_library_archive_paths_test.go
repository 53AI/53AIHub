package service

import "testing"

func TestSkillArchiveRelativePaths(t *testing.T) {
	for _, tc := range []struct{ name, top, want string }{
		{"SKILL.md", "", "SKILL.md"},
		{"scripts/run.py", "", "scripts/run.py"},
		{"tools/util.py", "repo", ""},
		{"repo/scripts/run.py", "repo", "scripts/run.py"},
	} {
		got, ok, err := normalizeSkillArchiveRelativePath(tc.name, "", tc.top)
		if err != nil || ok != (tc.want != "") || got != tc.want {
			t.Errorf("%+v: got %q %v %v", tc, got, ok, err)
		}
	}
	if _, _, err := normalizeSkillArchiveRelativePath("../escape", "", ""); err == nil {
		t.Fatal("traversal accepted")
	}
}
