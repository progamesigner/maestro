package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/tasksource"
)

type sourceFlags struct {
	tasksource.Config
	token string
}

func bindSource(fs *flag.FlagSet) *sourceFlags {
	f := new(sourceFlags)
	fs.StringVar(&f.Kind, "source", "", "task source (markdown or muninn)")
	fs.StringVar(&f.Path, "source-path", "", "hub file or folder, or Muninn vault path")
	fs.StringVar(&f.Profile, "source-profile", "", "named Muninn profile on the hub")
	fs.StringVar(&f.token, "source-token", "", "token from baton source preview")
	return f
}

type sourcePlan struct {
	Source *tasksource.Config `json:"source"`
	Items  []tasksource.Item  `json:"items"`
	Added  int                `json:"added"`
	Token  string             `json:"token"`
}

func (r *runner) readSource(c *ensemble.Ensemble, f sourceFlags, preview bool) (sourcePlan, error) {
	var p sourcePlan
	if !preview && f.token == "" {
		return p, errors.New("run baton source preview first and pass --source-token")
	}
	if strings.TrimSpace(f.Path) == "" || len(f.Path) > 4096 || !utf8.ValidString(f.Path) || strings.IndexFunc(f.Path, unicode.IsControl) >= 0 {
		return p, errors.New("provide a valid --source-path")
	}
	var err error
	switch f.Kind {
	case "markdown":
		if f.Profile != "" {
			return p, errors.New("--source-profile needs --source muninn")
		}
		if f.Path == "~" || strings.HasPrefix(f.Path, "~/") {
			if r.Getenv("HOME") == "" {
				return p, errors.New("no HOME on this hub, use an absolute path")
			}
			f.Path, err = r.abs(f.Path)
			if err != nil {
				return p, err
			}
		} else if !filepath.IsAbs(f.Path) {
			if !filepath.IsAbs(c.Repo) {
				return p, errors.New("select a repository or use an absolute source path")
			}
			f.Path = filepath.Join(c.Repo, f.Path)
		}
		f.Path = filepath.Clean(f.Path)
		p.Items, err = tasksource.ReadMarkdown(f.Path)
	case "muninn":
		f.Path = strings.TrimSuffix(f.Path, "/")
		p.Items, err = tasksource.ReadMuninn(r.ctx, f.Config, r.Getenv)
	default:
		return p, errors.New("choose --source markdown or --source muninn")
	}
	if err != nil {
		return p, err
	}
	if p.Items == nil {
		p.Items = []tasksource.Item{}
	}
	p.Source = &f.Config
	p.Added, err = c.PreviewSource(p.Source, p.Items)
	if err != nil {
		return p, err
	}
	data, err := json.Marshal([]any{c.ID, c.Repo, c.TaskSource, p})
	if err != nil {
		return p, err
	}
	p.Token = fmt.Sprintf("%x", sha256.Sum256(data))
	if !preview && p.Token != f.token {
		return p, errors.New("task plan or destination changed, run baton source preview again")
	}
	return p, nil
}

func (r *runner) source(args []string) error {
	if len(args) == 0 || (args[0] != "preview" && args[0] != "apply" && args[0] != "clear") {
		return errors.New("usage: baton source preview|apply|clear")
	}
	op := args[0]
	fs := flag.NewFlagSet("baton source "+op, flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	id := fs.String("ensemble", "", "target ensemble id")
	asJSON := fs.Bool("json", false, "print JSON")
	cwd := fs.String("cwd", "", "repository for a new ensemble preview")
	f := bindSource(fs)
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errors.New("unexpected source argument")
	}
	preview := op == "preview"
	if op == "clear" && *f != (sourceFlags{}) || preview && f.token != "" {
		return errors.New("unexpected source flags")
	}
	c := new(ensemble.Ensemble)
	var by string
	if *id != "" {
		if *cwd != "" {
			return errors.New("choose --ensemble or --cwd")
		}
		c, err = r.ensemble(*id)
		if err != nil {
			return err
		}
		if err = r.admin(c, "change the task source"); err != nil {
			return err
		}
		by = r.me(c)
	} else {
		if !preview {
			return errors.New("provide --ensemble ID")
		}
		c.Repo, err = r.abs(*cwd)
		if err != nil {
			return err
		}
	}
	var p sourcePlan
	if op != "clear" {
		p, err = r.readSource(c, *f, preview)
		if err != nil {
			return err
		}
	}
	if !preview {
		p.Added, err = r.st.ApplySource(r.ctx, c.ID, by, p.Source, p.Items)
		if err != nil {
			return err
		}
	}
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(p)
	}
	if preview {
		for _, item := range p.Items {
			fmt.Fprintln(r.Stdout, "-", ensemble.Flat(item.Title))
		}
		fmt.Fprintf(r.Stdout, "%d new tasks. Use --source-token %s\n", p.Added, p.Token)
	} else if op == "clear" {
		fmt.Fprintln(r.Stdout, "Task source disconnected. Tasks kept.")
	} else {
		fmt.Fprintf(r.Stdout, "Task source saved. Added %d tasks.\n", p.Added)
	}
	return nil
}

// Source discovery and navigation do not need a running core or an ensemble.
func (r *runner) sourcePicker(op string, args []string) error {
	fs := flag.NewFlagSet("baton source "+op, flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	fs.Bool("json", true, "print JSON")
	var profile, folder, cursor string
	if op != "profiles" {
		fs.StringVar(&profile, "source-profile", "", "named Muninn profile on the hub")
	}
	if op == "browse" {
		fs.StringVar(&folder, "source-path", "", "Muninn folder within the vault")
		fs.StringVar(&cursor, "cursor", "", "continuation from the previous page")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected source argument")
	}
	enc := json.NewEncoder(r.Stdout)
	if op == "profiles" {
		names := tasksource.Profiles(r.Getenv, os.Environ())
		if names == nil {
			names = []string{}
		}
		return enc.Encode(map[string][]string{"profiles": names})
	}
	if profile == "" {
		return errors.New("choose a Muninn profile with --source-profile")
	}
	if op == "test" {
		if err := tasksource.TestConnection(r.ctx, profile, r.Getenv); err != nil {
			return err
		}
		return enc.Encode(map[string]bool{"ok": true})
	}
	page, err := tasksource.Browse(r.ctx, profile, folder, cursor, r.Getenv)
	if err != nil {
		return err
	}
	return enc.Encode(page)
}
