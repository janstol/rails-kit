package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func runModelReferencesForTest(t *testing.T, root string, args ...string) (stdout, stderr string, exit int) {
	t.Helper()
	t.Cleanup(func() { modelInherited, modelLocations, modelIncoming = false, false, false })
	return runTopLevelForTest(t, append([]string{"model", "--root", root, "--referenced-by"}, args...))
}

func TestModelReferencedByEmpty(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"app/models/plain.rb": "class Plain\nend\n"})
	stdout, stderr, exit := runModelReferencesForTest(t, root, "plain")
	if exit != 0 || stderr != "" || !strings.HasSuffix(stdout, "\nReferenced by:\n  none found\n\n") {
		t.Errorf("exit = %d, stderr = %q, stdout:\n%s", exit, stderr, stdout)
	}
	stdout, _, _ = runModelReferencesForTest(t, root, "plain", "--json")
	var data map[string]json.RawMessage
	unwrapJSONEnvelope(t, stdout, "model", &data)
	for _, field := range []string{"referenced_by", "unresolved_associations"} {
		if got := string(data[field]); got != "[]" {
			t.Errorf("%s = %s, want []", field, got)
		}
	}
}

func TestModelReferencedByCertainty(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/user.rb": "class User\nend\n",
		"app/models/post.rb": "class Post\n  belongs_to :author, class_name: \"User\"\n  belongs_to :user\n  has_one :user, **opts\n  belongs_to :notable, polymorphic: true\nend\n",
	})
	stdout, stderr, exit := runModelReferencesForTest(t, root, "user", "--json")
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", exit, stderr)
	}
	var data modelReferencesJSON
	unwrapJSONEnvelope(t, stdout, "model", &data)
	var got []string
	for _, r := range append(data.ReferencedBy, data.Unresolved...) {
		got = append(got, strings.TrimSpace(r.Name+" "+string(r.Certainty)+" "+string(r.Reason)))
	}
	if want := "author declared, user inferred, user ambiguous hidden_options, notable unresolved polymorphic"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
	if l := data.ReferencedBy[0].Location; l.Path != "app/models/post.rb" || l.StartLine != 2 {
		t.Errorf("location = %+v", l)
	}
}

func TestModelReferencedByErrors(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/user.rb":           "class User\nend\n",
		"app/models/broken.rb":         "class Broken\n  belongs_to :user\n  X = [1\nend\n",
		"app/models/concerns/owned.rb": "module Owned\nend\n",
	})
	for _, args := range [][]string{{"user", "--inherited"}, {"user", "--locations"}, {"concerns/owned"}} {
		stdout, stderr, exit := runModelReferencesForTest(t, root, append(args, "--json")...)
		assertJSONErrorEnvelope(t, stdout, stderr, exit, "model", codeInvalidArgument)
		modelInherited, modelLocations = false, false
	}

	stdout, stderr, exit := runModelReferencesForTest(t, root, "user")
	if exit != 0 || !strings.Contains(stdout, "Broken: belongs_to :user") || !strings.Contains(stderr, "broken.rb:4") {
		t.Errorf("exit = %d, stderr = %q, stdout:\n%s", exit, stderr, stdout)
	}
	t.Cleanup(func() { _ = modelCmd.Flags().Set("strict", "false") })
	if stdout, _, exit = runModelReferencesForTest(t, root, "user", "--strict"); exit != 1 || !strings.Contains(stdout, "Broken: belongs_to :user") {
		t.Errorf("--strict: exit = %d, stdout:\n%s", exit, stdout)
	}
}
