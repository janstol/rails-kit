package gitfile

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Change struct {
	Status string `json:"status"`
	Old    string `json:"old_path,omitempty"`
	New    string `json:"new_path,omitempty"`
}

type Snapshot struct {
	dir            string
	working        bool
	files          map[string]string
	Paths, Skipped []string
}

type Comparison struct {
	Base          string
	Changes       []Change
	Before, After Snapshot
	index         []byte
}

func indexEntries(dir string) ([]byte, error) {
	return run(dir, "ls-files", "--stage", "-z", "--", ".")
}

// Verify ignores stat-cache changes but detects changes to the selected entries.
func (c *Comparison) Verify() error {
	now, err := indexEntries(c.After.dir)
	if err != nil {
		return err
	}
	if !bytes.Equal(now, c.index) {
		return errors.New("the Git index changed while collecting context, retry the command")
	}
	return nil
}

// Compare runs all Git commands from the Rails root. --relative and the explicit pathspec keep both rename endpoints inside that root.
func Compare(dir, revision string, staged bool) (*Comparison, error) {
	if staged {
		revision = "HEAD"
	}
	base, err := ResolveCommit(dir, revision)
	if staged && errors.Is(err, ErrRevision) {
		if _, e := run(dir, "symbolic-ref", "-q", "HEAD"); e == nil {
			base, err = "", nil
		}
	}
	if err != nil {
		return nil, err
	}
	index, err := indexEntries(dir)
	if err != nil {
		return nil, err
	}
	c := &Comparison{Base: base, index: index}
	c.After, err = snapshot(dir, index, !staged)
	if err != nil {
		return nil, err
	}
	var tree []byte
	if base != "" {
		tree, err = run(dir, "ls-tree", "-rz", base, "--", ".")
		if err != nil {
			return nil, err
		}
	}
	c.Before, err = snapshot(dir, tree, false)
	if err != nil {
		return nil, err
	}
	args := []string{"diff", "--relative", "--name-status", "-z", "--find-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty"}
	if staged {
		args = append(args, "--cached")
	}
	if base != "" {
		args = append(args, base)
	}
	args = append(args, "--", ".", ":(exclude,glob)**/.env*", ":(exclude,glob)**/*.key", ":(exclude,glob)**/*.enc", ":(exclude,glob)**/secrets.yml*")
	raw, err := run(dir, args...)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(raw), "\x00")
	for len(fields) > 1 {
		if fields[0] == "" || len(fields) < 3 {
			return nil, errors.New("invalid git diff record")
		}
		change := Change{Status: fields[0][:1], Old: fields[1], New: fields[1]}
		fields = fields[2:]
		switch change.Status {
		case "A":
			change.Old = ""
		case "D":
			change.New = ""
		case "R":
			if len(fields) < 2 {
				return nil, errors.New("missing Git rename destination")
			}
			change.New, fields = fields[0], fields[1:]
		}
		if (change.Old != "" && !safe(change.Old)) || (change.New != "" && !safe(change.New)) {
			continue
		}
		c.Changes = append(c.Changes, change)
	}
	// A user's diff.orderFile can change the order Git returns.
	slices.SortFunc(c.Changes, func(a, b Change) int {
		return strings.Compare(cmp.Or(a.New, a.Old), cmp.Or(b.New, b.Old))
	})
	return c, nil
}

func safe(name string) bool {
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || name == "." {
		return false
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		if strings.HasPrefix(part, ".env") || part == ".git" || part == "credentials" || strings.HasPrefix(part, "secrets.") || strings.HasSuffix(part, ".key") || strings.HasSuffix(part, ".enc") || strings.HasSuffix(part, ".pem") {
			return false
		}
	}
	return true
}

// Lstat alone follows links in parent directories. Check each working directory once, including links that point back into the checkout.
func regularPath(root *os.Root, name string, dirs map[string]bool, directory bool) (bool, error) {
	dir := filepath.Dir(name)
	if dir != "." {
		ok, seen := dirs[dir]
		if !seen {
			var err error
			ok, err = regularPath(root, dir, dirs, true)
			if err != nil {
				return false, err
			}
			dirs[dir] = ok
		}
		if !ok {
			return false, nil
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return false, err
	}
	if directory {
		return info.IsDir(), nil
	}
	return info.Mode().IsRegular(), nil
}

// ls-tree and ls-files --stage both return relative paths after a tab. Their object IDs occupy different fields.
func snapshot(dir string, data []byte, working bool) (Snapshot, error) {
	s := Snapshot{dir: dir, working: working, files: map[string]string{}}
	dirs := map[string]bool{}
	var root *os.Root
	if working {
		var err error
		root, err = os.OpenRoot(dir)
		if err != nil {
			return s, err
		}
		defer func() { _ = root.Close() }()
	}
	for record := range strings.SplitSeq(string(data), "\x00") {
		if record == "" {
			continue
		}
		head, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(head)
		if !ok || len(fields) != 3 {
			return s, errors.New("invalid Git file listing")
		}
		oid := fields[2]
		if reObjectID.MatchString(fields[1]) {
			if fields[2] != "0" {
				return s, errors.New("unmerged Git index entries, resolve conflicts and stage the resolutions before retrying")
			}
			oid = fields[1]
		}
		if !safe(name) {
			continue
		}
		if !reObjectID.MatchString(oid) {
			return s, errors.New("invalid Git object ID")
		}
		if !strings.HasPrefix(fields[0], "100") {
			s.Skipped = append(s.Skipped, name)
			continue
		}
		if working {
			regular, err := regularPath(root, name, dirs, false)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if !regular {
				s.Skipped = append(s.Skipped, name)
				continue
			}
		}
		s.Paths = append(s.Paths, name)
		s.files[name] = oid
	}
	return s, nil
}

// Project copies only requested files into a fresh private directory.
func (s Snapshot) Project(dest string, names []string) error {
	// Bound the number of blobs held in memory even in projects with thousands of models.
	for batch := range slices.Chunk(names, 256) {
		if err := s.projectBatch(dest, batch); err != nil {
			return err
		}
	}
	return nil
}

func (s Snapshot) projectBatch(dest string, names []string) error {
	var input strings.Builder
	for _, name := range names {
		oid, ok := s.files[name]
		if !ok {
			return fmt.Errorf("untracked snapshot path %q", name)
		}
		input.WriteString(oid + "\n")
	}
	var root *os.Root
	var blobs *bytes.Buffer
	if s.working {
		var err error
		root, err = os.OpenRoot(s.dir)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
	} else {
		data, err := runInput(s.dir, input.String(), "cat-file", "--batch")
		if err != nil {
			return err
		}
		blobs = bytes.NewBuffer(data)
	}
	for _, name := range names {
		var data []byte
		if root != nil {
			var err error
			data, err = root.ReadFile(name)
			if err != nil {
				return err
			}
		} else {
			line, err := blobs.ReadString('\n')
			size, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), s.files[name]+" blob ")
			n, e := strconv.Atoi(size)
			if err != nil || !ok || e != nil || n < 0 || n >= blobs.Len() {
				return fmt.Errorf("cannot read Git blob for %s", name)
			}
			data = blobs.Next(n)
			if blobs.Next(1)[0] != '\n' {
				return errors.New("invalid Git blob terminator")
			}
		}
		target := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			return err
		}
	}
	return nil
}
