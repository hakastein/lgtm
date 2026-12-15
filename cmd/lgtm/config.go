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
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.findFlag(cmd, task); err != nil {
				return err
			}
			values, err := w.db.StoredValues(w.id)
			if err != nil {
				return err
			}
			doc, err := v.doc(w.valuesOf(values))
			if err != nil {
				return err
			}
			return w.storeValues("config set", values, doc)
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
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.findFlag(cmd, task); err != nil {
				return err
			}
			values, err := w.db.StoredValues(w.id)
			if err != nil {
				return err
			}
			var doc []byte
			if !all {
				if doc, err = settings.Unset(w.valuesOf(values), keys); err != nil {
					return fmt.Errorf("%s: %w", valuesName(w.taskID), err)
				}
			}
			return w.storeValues("config unset", values, doc)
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

// valuesOf is the document of the task found, or of the run when the command names no task.
func (w *change) valuesOf(values settings.StoredValues) []byte {
	if w.taskID == "" {
		return values.Run
	}
	return values.Tasks[w.taskID]
}

// storeValues replaces the document of the task found, or the run's, with doc; nil removes it.
func (w *change) storeValues(command string, values settings.StoredValues, doc []byte) error {
	check := func(layers ...settings.Layer) error {
		_, err := loadAt(w.repo, layers...)
		return err
	}
	if err := values.CheckChange(w.taskID, doc, check); err != nil {
		return err
	}
	return w.apply(command, w.taskID, func(tx *store.Tx) error { return tx.SetValues(w.taskID, doc) })
}

func valuesName(task string) string {
	if task == "" {
		return "run values"
	}
	return "task values of " + task
}
