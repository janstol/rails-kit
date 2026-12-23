package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/model"
)

func TestRoutesLocationsRequiresStatic(t *testing.T) {
	const message = "--locations requires --static"
	applyGoldenFlags(t, routesCmd, map[string]string{"locations": "true"})

	// There is no Rails root here, so the flag check has to come first.
	root := t.TempDir()
	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "routes", "--locations"})
	if exitCode != 1 || stdout != "" || stderr != "Error: "+message+"\n" {
		t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
	stdout, stderr, exitCode = runTopLevelForTest(t, []string{"--root", root, "--json", "routes", "--locations"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "routes", codeInvalidArgument)
	if !strings.Contains(stderr, message) {
		t.Errorf("stderr = %s, want %q", stderr, message)
	}
}

func TestRoutesLocationsFilterIgnoresLocation(t *testing.T) {
	applyGoldenFlags(t, routesCmd, map[string]string{"static": "true", "locations": "true"})
	root := writeWarningsRoot(t, map[string]string{
		"config/routes.rb":       "Rails.application.routes.draw do\n  draw :admin\nend\n",
		"config/routes/admin.rb": "get \"/users\", to: \"users#index\"\n",
	})

	if _, _, err := runCmdForTest(t, routesCmd, root, []string{"admin"}); err == nil || !strings.Contains(err.Error(), "no routes matching: admin") {
		t.Errorf("error = %v, want no matching routes", err)
	}
	out, _, err := runCmdForTest(t, routesCmd, root, []string{"users"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "users#index        config/routes/admin.rb:1\n") {
		t.Errorf("out = %q", out)
	}
}

func TestRoutesLocationsWithoutRoutes(t *testing.T) {
	applyGoldenFlags(t, routesCmd, map[string]string{"static": "true", "locations": "true"})
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\nend\n"})
	out, _, err := runCmdForTest(t, routesCmd, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Prefix  Verb  URI Pattern  Controller#Action  Location\n"; out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
}

func TestRoutesLocationsWatch(t *testing.T) {
	applyGoldenFlags(t, routesCmd, map[string]string{"static": "true", "locations": "true", "watch": "true", "watch-interval": (100 * time.Millisecond).String()})
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  root \"home#index\"\nend\n"})

	// A canceled context stops the loop after the first render.
	prevCtx := routesCmd.Context()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	routesCmd.SetContext(ctx)
	t.Cleanup(func() { routesCmd.SetContext(prevCtx) })

	out, _, err := runCmdForTest(t, routesCmd, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Location\n") || !strings.Contains(out, "config/routes.rb:2\n") {
		t.Errorf("out = %q", out)
	}
}

func TestModelLocationsJSON(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/order.rb": "class Order < ApplicationRecord\n  has_many :items\n\n  def total\n  end\nend\n",
		"app/models/empty.rb": "class Empty < ApplicationRecord\nend\n",
	})
	run := func(name string) map[string]json.RawMessage {
		out, _, err := runCmdForTestJSON(t, modelCmd, root, []string{name})
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]json.RawMessage
		unwrapJSONEnvelope(t, out, "model", &data)
		return data
	}

	data := run("order")
	if data["locations"] != nil || data["methods"] != nil {
		t.Errorf("default output has locations or methods: %s", data)
	}

	applyGoldenFlags(t, modelCmd, map[string]string{"locations": "true"})
	data = run("order")
	var methods []string
	if err := json.Unmarshal(data["methods"], &methods); err != nil || len(methods) != 1 || methods[0] != "total" {
		t.Errorf("methods = %s", data["methods"])
	}
	var locations model.Locations
	if err := json.Unmarshal(data["locations"], &locations); err != nil {
		t.Fatal(err)
	}
	if len(locations.Assocs) != 1 || locations.Assocs[0].StartLine != 2 || len(locations.Methods) != 1 || locations.Methods[0].EndLine != 5 {
		t.Errorf("locations = %+v", locations)
	}

	if got := string(run("empty")["locations"]); got != "{}" {
		t.Errorf("locations of an empty model = %s, want {}", got)
	}
}
