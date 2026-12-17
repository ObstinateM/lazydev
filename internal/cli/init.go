package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ObstinateM/lazydev/internal/api"
	"github.com/ObstinateM/lazydev/internal/workspace"
)

// starter is the file that init writes. NAME is the name of the folder.
//
//go:embed starter.yaml
var starter string

// written is the answer of `lazydev init --json`.
type written struct {
	// Files are the paths that the command wrote.
	Files []string `json:"files"`
	// Kept are those that were there already, and left as they are.
	Kept  []string   `json:"kept"`
	Error *api.Error `json:"error"`
}

func (a *app) initCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Write a first workspace file, with comments",
		Long: `Write lazydev.yaml in the current folder, or the file of -f: a short workspace
with comments, which starts nothing harmful as it is. Beside it, write
lazydev.schema.json, which editors use to check the file and to complete its
keys. Neither needs a network.

init never changes a file that exists. Edit lazydev.yaml, then:

  lazydev validate       check it without starting anything
  lazydev up --wait      start everything, and wait until it is ready`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.name != "" {
				return usage("init writes a file, so it takes -f and not -w")
			}
			answer, err := a.init()
			if err != nil {
				return err
			}
			if a.json {
				return writeJSON(cmd.OutOrStdout(), answer)
			}
			w := cmd.OutOrStdout()
			for _, file := range answer.Files {
				fmt.Fprintf(w, "Wrote %s\n", near(file))
			}
			for _, file := range answer.Kept {
				fmt.Fprintf(w, "Kept %s, which is older. To update it: lazydev schema > %[1]s\n", near(file))
			}
			fmt.Fprintf(w, "Next: edit %s, then: lazydev validate, then: lazydev up --wait\n", near(answer.Files[0]))
			return nil
		},
	}
}

func (a *app) init() (written, error) {
	dir, err := os.Getwd()
	if err != nil {
		return written{}, err
	}
	file := filepath.Join(dir, "lazydev.yaml")
	if a.file != "" {
		file, _ = workspace.Find(workspace.Query{Dir: dir, File: a.file})
	}
	answer := written{Files: []string{}, Kept: []string{}}
	name := filepath.Base(filepath.Dir(file))
	if base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)); base != "lazydev" {
		name = base
	}
	content := strings.Replace(starter, "NAME", sanitize(name), 1)
	if err := create(file, []byte(content)); errors.Is(err, fs.ErrExist) {
		return answer, refuse(api.CodeFileExists, "To check it: "+a.again("validate"), "%s exists, and init never changes a file", near(file))
	} else if err != nil {
		return answer, err
	}
	answer.Files = append(answer.Files, file)

	schema, err := workspace.Schema()
	if err != nil {
		return answer, err
	}
	path := filepath.Join(filepath.Dir(file), workspace.SchemaName)
	schema = append(schema, '\n')
	switch err := create(path, schema); {
	case errors.Is(err, fs.ErrExist):
		if old, _ := os.ReadFile(path); !bytes.Equal(old, schema) {
			answer.Kept = append(answer.Kept, path)
		}
	case err != nil:
		return answer, err
	default:
		answer.Files = append(answer.Files, path)
	}
	return answer, nil
}

// create writes a file that must not exist yet.
func create(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// sanitize makes a folder name a valid workspace name.
func sanitize(name string) string {
	clean := strings.Trim(strings.Map(func(r rune) rune {
		if r < 128 && (r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '-'
	}, name), "-._")
	if clean == "" {
		return "workspace"
	}
	return clean
}
