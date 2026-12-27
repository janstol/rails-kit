package cmd

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestAssociationDetailsJSON(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"app/models/order.rb": "class Order < Base\n  belongs_to :user, optional: false, inverse_of: nil, touch: flag, **opts\nend\n",
		"app/models/base.rb":  "class Base\n  has_many :logs,\n    foreign_key: [:shop_id, :log_id]\nend\n",
		"app/models/empty.rb": "class Empty\nend\n",
	})
	const (
		order = `[{"kind":"belongs_to","name":"user","location":{"path":"app/models/order.rb","start_line":2,"end_line":2},"options":{"inverse_of":null,"optional":false},"dynamic_options":["touch"],"unknown_options":true}]`
		base  = `[{"kind":"has_many","name":"logs","location":{"path":"app/models/base.rb","start_line":2,"end_line":3},"options":{"foreign_key":["shop_id","log_id"]}}]`
	)
	type details struct {
		Details   json.RawMessage `json:"association_details"`
		Inherited []struct {
			Details json.RawMessage `json:"association_details"`
		} `json:"inherited"`
	}
	run := func(t *testing.T, name string) details {
		out, _, err := runCmdForTestJSON(t, modelCmd, root, []string{name})
		if err != nil {
			t.Fatal(err)
		}
		var data details
		unwrapJSONEnvelope(t, out, "model", &data)
		return data
	}
	check := func(t *testing.T, got json.RawMessage, want string) {
		t.Helper()
		if compact := compactJSON(t, got); compact != want {
			t.Errorf("got  %s\nwant %s", compact, want)
		}
	}

	t.Run("model", func(t *testing.T) {
		check(t, run(t, "order").Details, order)
		if got := run(t, "empty").Details; got != nil {
			t.Errorf("details of an empty model = %s, want none", got)
		}
	})
	t.Run("locations", func(t *testing.T) {
		applyGoldenFlags(t, modelCmd, map[string]string{"locations": "true"})
		check(t, run(t, "order").Details, order)
	})
	t.Run("inherited", func(t *testing.T) {
		applyGoldenFlags(t, modelCmd, map[string]string{"inherited": "true"})
		data := run(t, "order")
		check(t, data.Details, order)
		if len(data.Inherited) != 1 {
			t.Fatalf("inherited = %+v", data.Inherited)
		}
		check(t, data.Inherited[0].Details, base)
	})
	t.Run("context", func(t *testing.T) {
		stdout, stderr, code := runContext(t, root, "order", "--only=model", "--json")
		if code != 0 {
			t.Fatalf("context exited %d: %s", code, stderr)
		}
		var data struct {
			Model details `json:"model"`
		}
		unwrapJSONEnvelope(t, stdout, "context", &data)
		check(t, data.Model.Details, order)
	})
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatalf("%v: %q", err, raw)
	}
	return b.String()
}
