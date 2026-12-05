package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// show writes the resource to w in the specified output format. Commands pass
// cmd.OutOrStdout(), which is a secret.Writer.
func show(w io.Writer, format string, resource any) error {
	switch format {
	case "yaml":
		b, err := yaml.Marshal(resource)
		if err != nil {
			return fmt.Errorf("error marshaling to YAML: %w", err)
		}
		if _, err := w.Write(b); err != nil {
			return fmt.Errorf("error writing YAML: %w", err)
		}
	default:
		b, err := json.MarshalIndent(resource, "", "  ")
		if err != nil {
			return fmt.Errorf("error marshaling to JSON: %w", err)
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			return fmt.Errorf("error writing JSON: %w", err)
		}
	}
	return nil
}
