package cmd

import (
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/spf13/cobra"
)

func addJSONFlags(command *cobra.Command, options *output.JSONOptions) {
	if options.Available == nil {
		options.Available = output.ArtifactFields
	}
	command.Flags().StringSliceVar(&options.Fields, "json", nil, "Output JSON with the specified `fields`")
	command.Flags().StringVarP(&options.Filter, "jq", "q", "", "Filter JSON output using a jq `expression`")
	command.Flags().StringVarP(&options.Template, "template", "t", "", "Format JSON output using a Go `template`")
}
