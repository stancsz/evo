package search

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/stancsz/lite-skill/internal/host"
	"github.com/stancsz/lite-skill/internal/learning"
)

// Index files live outside the package. Never cache lesson text, result sets,
// or authority decisions. An index hit is a locator, not a trusted payload.
type catalog struct {
	db       *sql.DB
	root     string
	manifest host.Manifest
}

func openCatalog(root string, m host.Manifest, target string) (*catalog, error) {
	home, err := learning.StateHome()
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(home, "?#") || strings.HasPrefix(home, "file:") {
		return nil, errors.New("invalid state directory")
	}
	dir := filepath.Join(home, "indexes")
	for _, d := range []string{home, dir} {
		if err = os.MkdirAll(d, 0700); err != nil {
			return nil, err
		}
		if info, e := os.Lstat(d); e != nil || !info.IsDir() || isLinkOrReparse(info) {
			return nil, errors.New("invalid index directory")
		}
	}
	refresh := target != ""
	if !refresh {
		target = root
	}
	file := filepath.Join(dir, fmt.Sprintf("%x.sqlite", sha256.Sum256([]byte(target))))
	if info, e := os.Lstat(file); e == nil && (!info.Mode().IsRegular() || isLinkOrReparse(info)) {
		return nil, errors.New("invalid index file")
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	c := &catalog{db, root, m}
	if err = c.ensure(refresh); err != nil {
		db.Close()
		return nil, err
	}
	return c, nil
}

func (c *catalog) ensure(refresh bool) error {
	b, err := json.Marshal(c.manifest)
	if err != nil {
		return err
	}
	version := fmt.Sprintf("1-%x", sha256.Sum256(b))
	if _, err = c.db.Exec(`PRAGMA busy_timeout=5000; CREATE TABLE IF NOT EXISTS state(version TEXT)`); err != nil {
		return err
	}
	var current string
	err = c.db.QueryRow("SELECT version FROM state").Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !refresh && current == version {
		return nil
	}
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM state;
 DROP TABLE IF EXISTS docs; DROP TABLE IF EXISTS idx;
 CREATE TABLE docs(id TEXT UNIQUE, path TEXT, digest TEXT, priority INTEGER);
 CREATE VIRTUAL TABLE idx USING fts5(title, tags, body, content='');`); err != nil {
		return err
	}
	named := map[string]bool{}
	for _, r := range c.manifest.Evidence {
		named[r.Path] = true
	}
	for _, name := range c.manifest.Files {
		if !named[name] && !(strings.HasPrefix(name, "knowledge/") && isMarkdown(name)) {
			continue
		}
		entries, digest, e := document(c.root, c.manifest, name)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			priority := 1
			title := entry.Title
			if entry.Kind == "instruction" {
				priority = 0
				title += " " + entry.ID
			}
			res, e := tx.Exec("INSERT INTO docs VALUES(?,?,?,?)", entry.ID, name, digest, priority)
			if e != nil {
				return e
			}
			row, e := res.LastInsertId()
			if e != nil {
				return e
			}
			if _, e = tx.Exec("INSERT INTO idx(rowid,title,tags,body) VALUES(?,?,?,?)", row, terms(title), terms(entry.tags), terms(entry.text)); e != nil {
				return e
			}
		}
	}
	if _, err = tx.Exec("INSERT INTO state VALUES(?)", version); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *catalog) find(tokens []string, id string) ([]Entry, error) {
	q := "SELECT id,path,digest FROM docs WHERE id=?"
	arg := id
	if id == "" {
		// tokenize accepts only letters, digits and Han. Quote operators too.
		quoted := make([]string, len(tokens))
		for i, t := range tokens {
			quoted[i] = "\"" + t + "\""
		}
		arg = strings.Join(quoted, " OR ")
		q = `SELECT id,path,digest FROM idx JOIN docs ON docs.rowid=idx.rowid
 WHERE idx MATCH ? ORDER BY priority,bm25(idx,8,4,1),id LIMIT 3`
	}
	rows, err := c.db.Query(q, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var key, name, digest string
		if err = rows.Scan(&key, &name, &digest); err != nil {
			return nil, err
		}
		entries, sum, e := document(c.root, c.manifest, name)
		if e != nil {
			return nil, e
		}
		if sum != digest || sum == "" {
			return nil, errors.New("stale entry; review changes and run index PATH")
		}
		found := false
		for _, entry := range entries {
			if entry.ID == key {
				out = append(out, entry)
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("invalid index entry")
		}
	}
	return out, rows.Err()
}

// BuildIndex explicitly refreshes postings after reviewed changes.
func BuildIndex(root string) error {
	target, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	return StageIndex(root, target)
}

// StageIndex validates the staged package and creates a private index keyed
// to its final location before the caller publishes the directory.
func StageIndex(root, target string) error {
	abs, m, err := host.LoadManifest(root)
	if err != nil {
		return err
	}
	for _, phase := range []string{"preflight", "complete"} {
		if _, e := host.Check(abs, phase); e != nil {
			return e
		}
	}
	c, err := openCatalog(abs, m, target)
	if err != nil {
		return err
	}
	return c.db.Close()
}
