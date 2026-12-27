package main

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
)

type nonBlank string

func (t *nonBlank) String() string { return string(*t) }
func (t *nonBlank) Type() string   { return "string" }

func (t *nonBlank) Set(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("must not be blank")
	}
	*t = nonBlank(s)
	return nil
}

func required(c *cobra.Command, flags ...string) {
	for _, name := range flags {
		if err := c.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
}
