package store

import (
	"context"
	"database/sql"
	"strings"

	"acorn/internal/domain"
)

// PageVersionsKept is how many versions of a page are kept (the current
// one included).
const PageVersionsKept = 20

const pageCols = `p.id, p.bot_id, p.name, p.title, p.format, p.content, p.version, p.created_at, p.updated_at, p.updated_by`

func scanPage(row scanner) (p domain.Page, err error) {
	var content string
	err = row.Scan(&p.ID, &p.BotID, &p.Name, &p.Title, &p.Format, &content, &p.Version, asTime(&p.CreatedAt), asTime(&p.UpdatedAt), &p.UpdatedBy)
	p.Size, p.Content = len(content), &content
	return p, rowErr("page", p.ID, err)
}

// PageFilter narrows a page list.
type PageFilter struct {
	BotID string // "" = pages of all live bots
	Query string // words that must occur in the title (case does not matter)
	Limit int    // 0 = no limit
}

// Pages lists pages, newest change first, with their content.
func (s *Store) Pages(ctx context.Context, f PageFilter) ([]domain.Page, error) {
	conds := []string{"b.deleted_at IS NULL"}
	var args []any
	if f.BotID != "" {
		conds = append(conds, "p.bot_id = ?")
		args = append(args, f.BotID)
	}
	for _, w := range strings.Fields(strings.ToLower(f.Query)) {
		conds = append(conds, "(instr(lower(p.title), ?) > 0 OR instr(p.name, ?) > 0)")
		args = append(args, w, w)
	}
	q := `SELECT ` + pageCols + ` FROM pages p JOIN bots b ON b.id = p.bot_id WHERE ` + strings.Join(conds, " AND ") +
		` ORDER BY p.updated_at DESC, p.id DESC`
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	return list(ctx, s.db, scanPage, q, args...)
}

// CountPages returns how many pages a bot has.
func (s *Store) CountPages(ctx context.Context, botID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pages WHERE bot_id = ?`, botID).Scan(&n)
	return n, err
}

// Page returns one page with its content.
func (s *Store) Page(ctx context.Context, id string) (domain.Page, error) {
	return scanPage(s.db.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages p WHERE p.id = ?`, id))
}

// PageByName returns a bot's page by its name.
func (s *Store) PageByName(ctx context.Context, botID, name string) (domain.Page, error) {
	return scanPage(s.db.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages p WHERE p.bot_id = ? AND p.name = ?`, botID, name))
}

// SavePage stores a new version of a page: it creates the page (Version
// 1) or replaces it when p.Version is one more than the stored version, and
// keeps the version in the history (the oldest beyond PageVersionsKept go).
// A stored version other than p.Version-1 gives ErrConflict, so two writers
// cannot lose each other's change.
func (s *Store) SavePage(ctx context.Context, p domain.Page, source string, restoredFrom *int) error {
	content := domain.Deref(p.Content)
	return s.tx(ctx, func(tx *sql.Tx) error {
		if p.Version == 1 {
			_, err := tx.ExecContext(ctx, `INSERT INTO pages (id, bot_id, name, title, format, content, version, created_at, updated_at, updated_by)
				VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`, p.ID, p.BotID, p.Name, p.Title, p.Format, content,
				ms(p.CreatedAt), ms(p.UpdatedAt), p.UpdatedBy)
			if err != nil {
				return conflict(err)
			}
		} else {
			res, err := tx.ExecContext(ctx, `UPDATE pages SET title = ?, format = ?, content = ?, version = ?, updated_at = ?, updated_by = ?
				WHERE id = ? AND version = ?`, p.Title, p.Format, content, p.Version, ms(p.UpdatedAt), p.UpdatedBy, p.ID, p.Version-1)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrConflict
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_versions (page_id, version, title, format, content, source, restored_from, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, p.Version, p.Title, p.Format, content, source, restoredFrom, ms(p.UpdatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM page_versions WHERE page_id = ? AND version <= ?`, p.ID, p.Version-PageVersionsKept)
		return err
	})
}

// DeletePage removes a page and its history.
func (s *Store) DeletePage(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `DELETE FROM pages WHERE id = ?`, id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM page_versions WHERE page_id = ?`, id); err != nil {
			return err
		}
		return deletePageData(ctx, tx, id)
	})
}

const pageVersionCols = `page_id, version, title, format, octet_length(content), source, restored_from, created_at`

func scanPageVersion(row scanner) (v domain.PageVersion, err error) {
	err = row.Scan(&v.PageID, &v.Version, &v.Title, &v.Format, &v.Size, &v.Source, &v.RestoredFrom, asTime(&v.CreatedAt), &v.Content)
	return v, rowErr("version of page", v.PageID, err)
}

// PageVersions lists the kept versions of a page, newest first, without
// their content.
func (s *Store) PageVersions(ctx context.Context, pageID string) ([]domain.PageVersion, error) {
	return list(ctx, s.db, scanPageVersion, `SELECT `+pageVersionCols+`, NULL FROM page_versions WHERE page_id = ? ORDER BY version DESC`, pageID)
}

// PageVersion returns one kept version with its content.
func (s *Store) PageVersion(ctx context.Context, pageID string, version int) (domain.PageVersion, error) {
	return scanPageVersion(s.db.QueryRowContext(ctx, `SELECT `+pageVersionCols+`, content FROM page_versions WHERE page_id = ? AND version = ?`, pageID, version))
}
