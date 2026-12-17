// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package scripts

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/aptlogica/go-postgres-rest/pkg"
	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/lib/pq"
)

// isStoredLink is the SQL test for the form package filelink stores
const isStoredLink = `LIKE '` + filelink.PathPrefix + `%'`

// storedURL finds the URLs in the settings of a view
var storedURL = regexp.MustCompile(`https?://[^"\\\s]+`)

// MigrateFileLinks replaces the direct links to the storage bucket, which stop working when the bucket is
// private, with the stored form of package filelink: in attachment cells, avatars, base covers, the images of
// forms, and the assets themselves. The assets come last: the other steps match on their old links, and an
// asset with an old link is what makes it run (again). With none left it does nothing.
func MigrateFileLinks(repo *pkg.DatabaseService, schemaName string) error {
	if repo == nil || repo.DB == nil {
		return nil
	}
	m := fileLinkMigration{repo: repo, schema: schemaName, quoted: quoteIdent(schemaName)}
	// Every file is looked up by its asset's ID
	if _, err := repo.DB.Exec(fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_assets_id ON %s.assets (id)`, m.quoted)); err != nil {
		return fmt.Errorf("index assets: %w", err)
	}
	var pending bool
	if err := repo.DB.QueryRow(fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s.assets WHERE url NOT %s)`, m.quoted, isStoredLink)).Scan(&pending); err != nil {
		return fmt.Errorf("look for old file links: %w", err)
	}
	if !pending {
		return nil
	}
	for _, step := range []func() error{m.cells, m.columns, m.views, m.assets} {
		if err := step(); err != nil {
			return err
		}
	}
	fmt.Println("✓ Links to stored files updated")
	return nil
}

type fileLinkMigration struct {
	repo   *pkg.DatabaseService
	schema string
	quoted string
}

// cells updates the copies of assets in attachment cells. The triggers of the tables (automations, change
// times) are off meanwhile: the records don't change for their users.
func (m fileLinkMigration) cells() error {
	rows, err := m.repo.DB.Query(fmt.Sprintf(`SELECT t.table_name, t.column_name, t.udt_name
		FROM %[1]s.columns c JOIN %[1]s.models md ON md.id::text = c.model_id::text
		JOIN information_schema.columns t ON t.table_schema = $1 AND t.table_name = md.alias AND t.column_name = c.column_name
		WHERE lower(c.uidt) = 'attachment' AND t.udt_name IN ('_jsonb', 'jsonb')`, m.quoted), m.schema)
	if err != nil {
		return fmt.Errorf("list attachment columns: %w", err)
	}
	type cell struct{ table, column, udt string }
	var all []cell
	for rows.Next() {
		var c cell
		if err := rows.Scan(&c.table, &c.column, &c.udt); err != nil {
			_ = rows.Close()
			return fmt.Errorf("list attachment columns: %w", err)
		}
		all = append(all, c)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list attachment columns: %w", err)
	}

	const old = `(jsonb_typeof(e) = 'object' AND COALESCE(e->>'id', '') ~ '^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$'
		AND COALESCE(e->>'url', '') NOT ` + isStoredLink + `)`
	item := fmt.Sprintf(`CASE WHEN %s THEN e || jsonb_build_object('url', '%[2]s' || (e->>'id'), 'thumbnail_url', '%[2]s' || (e->>'id') ||
		CASE WHEN COALESCE(e->>'thumbnail_url', '') NOT IN ('', COALESCE(e->>'url', '')) THEN '/thumb' ELSE '' END) ELSE e END`, old, filelink.PathPrefix)
	for _, c := range all {
		table, column := m.quoted+"."+quoteIdent(c.table), quoteIdent(c.column)
		elements, collect := fmt.Sprintf(`unnest(%s)`, column), "array_agg"
		if c.udt == "jsonb" {
			elements = fmt.Sprintf(`jsonb_array_elements(CASE WHEN jsonb_typeof(%[1]s) = 'array' THEN %[1]s ELSE '[]'::jsonb END)`, column)
			collect = "jsonb_agg"
		}
		err := m.inTx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s DISABLE TRIGGER USER`, table)); err != nil {
				return err
			}
			if _, err := tx.Exec(fmt.Sprintf(
				`UPDATE %s SET %s = (SELECT %s(%s ORDER BY n) FROM %s WITH ORDINALITY AS x(e, n)) WHERE EXISTS (SELECT 1 FROM %s AS x(e) WHERE %s)`,
				table, column, collect, item, elements, elements, old)); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s ENABLE TRIGGER USER`, table))
			return err
		})
		if err != nil {
			return fmt.Errorf("update attachments of %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

func (m fileLinkMigration) inTx(run func(*sql.Tx) error) error {
	tx, err := m.repo.DB.Begin()
	if err != nil {
		return err
	}
	if err := run(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// columns updates the columns that hold one link
func (m fileLinkMigration) columns() error {
	for _, c := range [][2]string{{"users", "avatar"}, {"bases", "image"}} {
		if _, err := m.repo.DB.Exec(fmt.Sprintf(`UPDATE %[1]s.%[2]s t SET %[3]s = '%[4]s' || a.id FROM %[1]s.assets a WHERE a.url = t.%[3]s AND a.url NOT %[5]s`,
			m.quoted, c[0], c[1], filelink.PathPrefix, isStoredLink)); err != nil {
			return fmt.Errorf("update %s.%s: %w", c[0], c[1], err)
		}
		var left int
		if err := m.repo.DB.QueryRow(fmt.Sprintf(`SELECT count(*) FROM %s.%s WHERE COALESCE(%[3]s, '') <> '' AND %[3]s NOT %[4]s`,
			m.quoted, c[0], c[1], isStoredLink)).Scan(&left); err == nil && left > 0 {
			fmt.Printf("⚠ Warning: %d values of %s.%s are links to no known file and were left as they are\n", left, c[0], c[1])
		}
	}
	return nil
}

// views updates the images of form views, which are URLs inside the view's settings
func (m fileLinkMigration) views() error {
	rows, err := m.repo.DB.Query(fmt.Sprintf(`SELECT id, meta::text FROM %s.views WHERE meta::text LIKE '%%http%%'`, m.quoted))
	if err != nil {
		return fmt.Errorf("list views: %w", err)
	}
	metas := map[string]string{}
	for rows.Next() {
		var id, meta string
		if err := rows.Scan(&id, &meta); err != nil {
			_ = rows.Close()
			return fmt.Errorf("list views: %w", err)
		}
		metas[id] = meta
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list views: %w", err)
	}
	for id, meta := range metas {
		links, err := m.storedLinks(storedURL.FindAllString(meta, -1))
		if err != nil {
			return err
		}
		if len(links) == 0 {
			continue
		}
		updated := storedURL.ReplaceAllStringFunc(meta, func(url string) string {
			if link, ok := links[url]; ok {
				return link
			}
			return url
		})
		if _, err := m.repo.DB.Exec(fmt.Sprintf(`UPDATE %s.views SET meta = $1::jsonb WHERE id = $2`, m.quoted), updated, id); err != nil {
			return fmt.Errorf("update view %s: %w", id, err)
		}
	}
	return nil
}

// storedLinks returns the new form of the URLs that belong to an asset
func (m fileLinkMigration) storedLinks(urls []string) (map[string]string, error) {
	rows, err := m.repo.DB.Query(fmt.Sprintf(
		`SELECT id::text, url, thumbnail_url FROM %s.assets WHERE url = ANY($1) OR thumbnail_url = ANY($1)`, m.quoted), pq.Array(urls))
	if err != nil {
		return nil, fmt.Errorf("find the files of form images: %w", err)
	}
	defer rows.Close()
	links := map[string]string{}
	for rows.Next() {
		var id, url, thumb string
		if err := rows.Scan(&id, &url, &thumb); err != nil {
			return nil, fmt.Errorf("find the files of form images: %w", err)
		}
		if strings.TrimSpace(thumb) != "" {
			links[thumb] = filelink.ThumbPath(id)
		}
		links[url] = filelink.Path(id) // after the thumbnail, which is the same URL for files without one
	}
	return links, rows.Err()
}

func (m fileLinkMigration) assets() error {
	_, err := m.repo.DB.Exec(fmt.Sprintf(`UPDATE %s.assets SET
		thumbnail_url = '%[2]s' || id || CASE WHEN thumbnail_url NOT IN ('', url) THEN '/thumb' ELSE '' END,
		url = '%[2]s' || id WHERE url NOT %[3]s`, m.quoted, filelink.PathPrefix, isStoredLink))
	if err != nil {
		return fmt.Errorf("update assets: %w", err)
	}
	return nil
}
