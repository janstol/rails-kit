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

func TestCommandsFindCompoundIrregularNames(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"config/application.rb":                        "",
		"config/routes.rb":                             "Rails.application.routes.draw do\n  resource :visited_person, only: :show\nend\n",
		"db/schema.rb":                                 "ActiveRecord::Schema[8.0].define(version: 1) do\n  create_table \"visited_people\" do |t|\n    t.string \"name\"\n  end\nend\n",
		"app/models/visited_person.rb":                 "class VisitedPerson < ApplicationRecord\n  belongs_to :user\nend\n",
		"app/models/user_data.rb":                      "class UserData < ApplicationRecord\nend\n",
		"app/controllers/visited_people_controller.rb": "class VisitedPeopleController\n  def show; end\nend\n",
		"app/controllers/user_data_controller.rb":      "class UserDataController\nend\n",
		"test/fixtures/visited_people.yml":             "alice:\n  name: Alice\n",
	} {
		testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}

	for _, tt := range []struct {
		args []string
		code int
		want []string
	}{
		{[]string{"related", "visited_person"}, 0, []string{"app/controllers/visited_people_controller.rb", "test/fixtures/visited_people.yml"}},
		{[]string{"related", "app/controllers/visited_people_controller.rb"}, 0, []string{"app/models/visited_person.rb", "app/controllers/visited_people_controller.rb"}},
		{[]string{"related", "app/controllers/user_data_controller.rb"}, 0, []string{"app/models/user_data.rb", "app/controllers/user_data_controller.rb"}},
		{[]string{"fixtures", "visited_person"}, 0, []string{"alice"}},
		{[]string{"context", "visited_person"}, 0, []string{"visited_people", "visited_people#show"}},
		{[]string{"doctor", "--models", "VisitedPerson"}, 1, []string{"missing_foreign_key"}},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			stdout, stderr, code := runTopLevelForTest(t, append([]string{"--root", root}, tt.args...))
			if code != tt.code {
				t.Fatalf("exit code %d, want %d, stdout %q, stderr %q", code, tt.code, stdout, stderr)
			}
			for _, want := range tt.want {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout %q, want %q in it", stdout, want)
				}
			}
		})
	}
}
