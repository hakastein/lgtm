package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

func configCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "config",
		Short: "Print the merged settings as YAML with the run values and, with --task, the task values, and where each setting comes from",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			if err := r.findFlag(cmd, task); err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(r.settings)
		},
	}
	c.Flags().StringVar(&task, "task", "", "with the task values of this task")
	c.AddCommand(configSetCmd(), configUnsetCmd())
	return c
}

func configSetCmd() *cobra.Command {
	var task string
	var v values
	c := &cobra.Command{
		Use:   "set [--task <id>] <key=value>... [-f file]...",
		Short: "Store run values, or task values with --task",
		Long: "A key is a dotted path such as limits.claude.seven_day; a value is YAML such as 80 or [a, b]. key=null hides the key of the layers below. " +
			"Every later lgtm call in the run, or about the task, uses the stored values.",
		RunE: func(cmd *cobra.Command, args []string) error {
			v.pairs = args
			if v.empty() {
				return errors.New("config set: give a key=value or a settings file with -f")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			c, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := c.findFlag(cmd, task); err != nil {
				return err
			}
			base, err := c.db.Values(c.id, c.taskID)
			if err != nil {
				return err
			}
			doc, err := v.doc(base)
			if err != nil {
				return err
			}
			return c.storeValues("config set", doc)
		},
	}
	c.Flags().StringVar(&task, "task", "", "store task values of this task instead of run values")
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file to store as values; repeat to merge several in order, before the pairs")
	return c
}

func configUnsetCmd() *cobra.Command {
	var task string
	var all bool
	c := &cobra.Command{
		Use:   "unset [--task <id>] <key>... | --all",
		Short: "Remove keys from the run values, or from the task values with --task, so the layers below show",
		RunE: func(cmd *cobra.Command, keys []string) error {
			if all == (len(keys) > 0) {
				return errors.New("config unset: give the keys to remove, or --all")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			c, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := c.findFlag(cmd, task); err != nil {
				return err
			}
			var doc []byte
			if !all {
				base, err := c.db.Values(c.id, c.taskID)
				if err != nil {
					return err
				}
				if doc, err = settings.Unset(base, keys); err != nil {
					return fmt.Errorf("%s: %w", valuesName(c.taskID), err)
				}
			}
			return c.storeValues("config unset", doc)
		},
	}
	c.Flags().StringVar(&task, "task", "", "remove from the task values of this task instead of the run values")
	c.Flags().BoolVar(&all, "all", false, "remove every key")
	return c
}

type values struct {
	files, pairs []string
}

func (v values) empty() bool { return len(v.files) == 0 && len(v.pairs) == 0 }

func (v values) doc(base []byte) ([]byte, error) {
	if v.empty() {
		return base, nil
	}
	return settings.Values(base, v.files, v.pairs)
}

// storeValues replaces the values of the task found, or the run values, with doc; nil removes them.
func (c *change) storeValues(command string, doc []byte) error {
	if err := c.checkValues(doc); err != nil {
		return err
	}
	return c.apply(command, c.taskID, func() error { return c.db.SetValues(c.id, c.taskID, doc) })
}

// checkValues never loads the layer doc replaces on its own account, so values that stopped loading can be
// repaired. A run change is refused only for a task that loaded over the old run values and would not over doc.
func (c *change) checkValues(doc []byte) error {
	runDoc, err := c.db.Values(c.id, "")
	if err != nil {
		return err
	}
	if c.taskID != "" {
		if doc == nil {
			return nil
		}
		_, err := load(withLayer(withLayer(nil, "", runDoc), c.taskID, doc)...)
		return err
	}
	if doc != nil {
		if _, err := load(withLayer(nil, "", doc)...); err != nil {
			return err
		}
	}
	tasks, err := c.db.TasksWithValues(c.id)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		taskDoc, err := c.db.Values(c.id, t)
		if err != nil {
			return err
		}
		_, after := load(withLayer(withLayer(nil, "", doc), t, taskDoc)...)
		if after == nil {
			continue
		}
		if _, before := load(withLayer(withLayer(nil, "", runDoc), t, taskDoc)...); before == nil {
			return fmt.Errorf("the task values of %s would no longer load over these run values: %w", t, after)
		}
	}
	return nil
}

func withLayer(layers []settings.Layer, task string, doc []byte) []settings.Layer {
	if doc == nil {
		return layers
	}
	return append(layers, settings.Layer{Source: sourceOf(task), Doc: doc})
}

func sourceOf(task string) string {
	if task == "" {
		return "run"
	}
	return "task " + task
}

func valuesName(task string) string {
	if task == "" {
		return "run values"
	}
	return "task values of " + task
}

func layersOf(db *store.Reader, run int64, task string) ([]settings.Layer, error) {
	if run == 0 {
		return nil, nil
	}
	scopes := []string{""}
	if task != "" {
		scopes = append(scopes, task)
	}
	var out []settings.Layer
	for _, scope := range scopes {
		doc, err := db.Values(run, scope)
		if err != nil {
			return nil, err
		}
		out = withLayer(out, scope, doc)
	}
	return out, nil
}
