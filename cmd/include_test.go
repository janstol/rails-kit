package cmd

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestReadersListEveryIncludedModule(t *testing.T) {
	tests := []struct {
		cmd               *cobra.Command
		file, declaration string
		framework         string // a module that the reader leaves out
	}{
		{controllersCmd, "app/controllers/orders_controller.rb", "class OrdersController < ApplicationController", "ActionController::Cookies"},
		{mailersCmd, "app/mailers/order_mailer.rb", "class OrderMailer < ApplicationMailer", "ActionMailer::Previews"},
		{jobsCmd, "app/jobs/order_job.rb", "class OrderJob < ApplicationJob", "ActiveJob::Continuable"},
		{servicesCmd, "app/services/order_service.rb", "class OrderService", ""},
		{datagridsCmd, "app/datagrids/orders_datagrid.rb", "class OrdersDatagrid < BaseDatagrid", ""},
		{helpersCmd, "app/helpers/orders_helper.rb", "module OrdersHelper", ""},
		{decoratorsCmd, "app/decorators/order_decorator.rb", "class OrderDecorator < ApplicationDecorator", ""},
		{formersCmd, "app/formers/order_former.rb", "class OrderFormer", ""},
		{presentersCmd, "app/presenters/order_presenter.rb", "class OrderPresenter", ""},
		{validatorsCmd, "app/validators/order_validator.rb", "class OrderValidator < ActiveModel::Validator", ""},
	}
	for _, tt := range tests {
		t.Run(tt.cmd.Name(), func(t *testing.T) {
			first, want := "ActiveModel::Model", []string{"ActiveModel::Model"}
			if tt.framework != "" {
				first, want = tt.framework, nil
			}
			want = append(want, "Registry.lookup(:a, :b)", "Loggable", "Admin::Retryable")

			root := t.TempDir()
			testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
			testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(tt.file)), tt.declaration+"\n  include "+first+", Registry.lookup(:a,\n    :b), Loggable, Admin::Retryable\nend\n")

			out, errOut, err := runCmdForTest(t, tt.cmd, root, []string{tt.file})
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr:%s", err, errOut)
			}
			if section := "Concerns:\n  " + strings.Join(want, "\n  ") + "\n"; !strings.Contains(out, section) {
				t.Errorf("text output does not contain\n%s\ngot:\n%s", section, out)
			}

			out, errOut, err = runCmdForTestJSON(t, tt.cmd, root, []string{tt.file})
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr:%s", err, errOut)
			}
			var payload struct {
				Concerns []string `json:"concerns"`
			}
			unwrapJSONEnvelope(t, out, tt.cmd.Name(), &payload)
			if !reflect.DeepEqual(payload.Concerns, want) {
				t.Errorf("json concerns = %q, want %q", payload.Concerns, want)
			}
		})
	}
}
