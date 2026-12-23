package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestCommandsFindModelsByPluralNames(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "course.rb"), "class Course\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "house.rb"), "class House\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "controllers", "houses_controller.rb"), "class HousesController\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "fixtures", "courses.yml"), "ruby:\n  title: Ruby\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "fixtures", "houses.yml"), "red:\n  color: red\n")

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"model", "courses"}, "app/models/course.rb"},
		{[]string{"model", "houses"}, "app/models/house.rb"},
		{[]string{"context", "courses"}, "app/models/course.rb"},
		{[]string{"context", "houses"}, "app/models/house.rb"},
		{[]string{"related", "courses"}, "app/models/course.rb"},
		{[]string{"related", "app/controllers/houses_controller.rb"}, "app/models/house.rb"},
		{[]string{"skeleton", "courses"}, "Class Course"},
		{[]string{"skeleton", "houses"}, "Class House"},
		{[]string{"fixtures", "courses"}, "ruby"},
		{[]string{"fixtures", "course"}, "ruby"},
		{[]string{"fixtures", "houses"}, "red"},
		{[]string{"fixtures", "house"}, "red"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			stdout, stderr, code := runTopLevelForTest(t, append([]string{"--root", root}, tt.args...))
			if code != 0 || !strings.Contains(stdout, tt.want) {
				t.Fatalf("exit code %d, stdout %q, stderr %q, want %q in stdout", code, stdout, stderr, tt.want)
			}
		})
	}
}
