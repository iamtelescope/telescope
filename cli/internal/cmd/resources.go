package cmd

import "github.com/spf13/cobra"

var ShortNames = map[string]string{
	"connection":     "conn",
	"source":         "src",
	"serviceaccount": "sa",
	"guardrails":     "gr",
}

var Verbs = []string{"list", "get", "create", "update", "delete"}

var VerbSynonyms = []string{"ls", "show", "describe", "add", "new", "remove", "rm", "del", "destroy", "patch", "set-all", "info", "view-all"}

func NewResource(name, short string) *cobra.Command {
	c := &cobra.Command{
		Use:         name,
		Short:       short,
		Annotations: map[string]string{annotationResource: "true"},
	}
	if alias, ok := ShortNames[name]; ok {
		c.Aliases = []string{alias}
	}
	return c
}

func RPC(c *cobra.Command, method string) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	if prev := c.Annotations[annotationRPC]; prev != "" {
		method = prev + "," + method
	}
	c.Annotations[annotationRPC] = method
	return c
}
