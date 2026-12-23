package cmd

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelInheritedEmptyListsAreArrays(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"app/models/plain.rb": "class Plain\nend\n"})
	applyGoldenFlags(t, modelCmd, map[string]string{"inherited": "true"})
	out, _, err := runCmdForTestJSON(t, modelCmd, root, []string{"plain"})
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	unwrapJSONEnvelope(t, out, "model", &data)
	for _, field := range []string{"inherited", "unresolved"} {
		if got := string(data[field]); got != "[]" {
			t.Errorf("%s = %s, want []", field, got)
		}
	}
}

func TestModelInheritedWithLocations(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/admin.rb":           "class Admin < User\n  include Tagged\n  has_many :logs\nend\n",
		"app/models/user.rb":            "class User\n  belongs_to :team\n  def name\n  end\nend\n",
		"app/models/concerns/tagged.rb": "module Tagged\n  extend ActiveSupport::Concern\nend\n",
	})
	applyGoldenFlags(t, modelCmd, map[string]string{"inherited": "true", "locations": "true"})
	out, _, err := runCmdForTestJSON(t, modelCmd, root, []string{"admin"})
	if err != nil {
		t.Fatal(err)
	}
	var data inheritedModelJSON
	unwrapJSONEnvelope(t, out, "model", &data)
	if l := data.Locations; l == nil || len(l.Assocs) != 1 || l.Assocs[0].Path != data.RelPath || l.Assocs[0].StartLine != 3 {
		t.Errorf("locations of the model = %+v", l)
	}
	if len(data.Inherited) != 2 {
		t.Fatalf("inherited = %+v", data.Inherited)
	}
	if tagged := data.Inherited[0]; tagged.ClassName != "Tagged" || tagged.Locations == nil || tagged.Methods != nil {
		t.Errorf("concern = %+v", tagged)
	}
	user := data.Inherited[1]
	if user.Locations == nil || len(user.Methods) != 1 || user.Methods[0] != "name" {
		t.Fatalf("parent = %+v", user)
	}
	assoc, method := user.Locations.Assocs[0], user.Locations.Methods[0]
	if assoc.Path != user.RelPath || assoc.StartLine != 2 || method.Path != user.RelPath || method.StartLine != 3 || method.EndLine != 4 {
		t.Errorf("locations of the parent = %+v", user.Locations)
	}
}

func TestModelInheritedWarnings(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/admin.rb":           "class Admin < User\n  include Tagged\n  include Tagged\nend\n",
		"app/models/user.rb":            "class User\n  include Tagged\n  X = [1\nend\n",
		"app/models/concerns/tagged.rb": "module Tagged\n\n  X = [1\nend\n",
	})
	t.Chdir(filepath.Dir(root))
	t.Cleanup(func() { modelInherited = false })
	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"model", "--root", filepath.Base(root), "admin", "--inherited", "--json"})
	if exitCode != 0 {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
	warnings := decodeWarnings(t, stdout).Warnings
	assertWarningLines(t, warnings, "syntax_error app/models/user.rb:4", "syntax_error app/models/concerns/tagged.rb:4")
	if got := strings.Count(stderr, "Warning: "); got != len(warnings) {
		t.Errorf("%d warnings on stderr, %d in JSON:\n%s", got, len(warnings), stderr)
	}
	var data inheritedModelJSON
	unwrapJSONEnvelope(t, stdout, "model", &data)
	if len(data.Inherited) != 2 || data.Inherited[0].RelPath != "app/models/user.rb" || data.Inherited[1].RelPath != "app/models/concerns/tagged.rb" {
		t.Errorf("inherited = %+v", data.Inherited)
	}
}
