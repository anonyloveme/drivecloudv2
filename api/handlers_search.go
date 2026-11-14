package api

import (
	"net/http"
	"path"
	"strconv"
	"strings"

	"telecloud/database"

	"github.com/gin-gonic/gin"
)

// searchScope describes which rows a user is allowed to see.
//
// The rules mirror handleGetFiles, because a search endpoint that is slightly more
// permissive than the listing endpoint leaks filenames the user cannot browse to.
//
//	child account          -> only rows whose owner == username, path under /<username>
//	admin, scopeSubtree="" -> every row (all owners), but results inside a child's
//	                          root folder are hidden — admins must not browse a
//	                          child's private tree through search
//	admin, scopeSubtree=X  -> only rows under that subtree
type searchScope struct {
	username     string
	isAdmin      bool
	subtree      string   // "" = whole drive (admin only)
	childRoots   []string // admin only: owners that are child accounts
	includeChild bool     // admin only: true when subtree points INTO a child
}

// buildSearchScope resolves the visibility rules for the current request.
// subtree is a DB path (already mapped) or "" for "everything I can see".
func buildSearchScope(username string, isAdmin bool, subtree string) (searchScope, bool) {
	sc := searchScope{username: username, isAdmin: isAdmin}

	if !isAdmin {
		// A child account can never escape its own root, whatever the query says.
		root := "/" + username
		clean := path.Clean("/" + subtree)
		if clean == "/" || clean == root {
			sc.subtree = root
		} else if strings.HasPrefix(clean, root+"/") {
			sc.subtree = clean
		} else {
			return sc, false // subtree outside the child's root
		}
		return sc, true
	}

	sc.subtree = path.Clean("/" + subtree)
	if sc.subtree == "/" {
		sc.subtree = ""
	}
	// Admin: remember which top-level folders belong to child accounts.
	if err := database.RODB.Select(&sc.childRoots, "SELECT username FROM child_accounts"); err != nil {
		sc.childRoots = nil
	}
	if sc.subtree != "" && isChildAccountPath(sc.subtree) {
		sc.includeChild = true
	}
	return sc, true
}

// sql returns the WHERE clause and args selecting the rows in scope.
func (sc searchScope) sql() (string, []interface{}) {
	var conds []string
	var args []interface{}

	conds = append(conds, "deleted_at IS NULL")
	conds = append(conds, "(is_folder = 1 OR message_id IS NOT NULL)")

	if !sc.isAdmin {
		conds = append(conds, "owner = ?")
		args = append(args, sc.username)
	}

	if sc.subtree != "" {
		// Match the folder itself and everything below it.
		conds = append(conds, "(path = ? OR path LIKE ?)")
		args = append(args, sc.subtree, sc.subtree+"/%")
	}

	return strings.Join(conds, " AND "), args
}

// visible reports whether a row may be returned to the caller.
// Used to drop admin rows that live inside a child account's private tree.
//
// Deliberately uses the pre-loaded childRoots slice rather than isChildAccountPath():
// that helper issues one query per call, which for a 200-row result page means 200
// queries, and it panics when the DB is not open (e.g. in unit tests).
func (sc searchScope) visible(f database.File) bool {
	if sc.isAdmin && !sc.includeChild && len(sc.childRoots) > 0 {
		for _, root := range sc.childRoots {
			if root == "" {
				continue
			}
			p := f.Path
			if p == "/"+root || strings.HasPrefix(p, "/"+root+"/") {
				return false
			}
		}
	}
	return true
}

// handleSearch performs a full-drive filename search.
//
// Query params:
//
//	q      – substring to match (case-insensitive). Empty returns nothing.
//	path   – optional subtree to limit the search to (same semantics as /api/files)
//	limit  – max rows, default 200, hard cap 500
//	offset – for paging
func (h *Handler) handleSearch(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusOK, gin.H{"files": []database.File{}, "total": 0, "truncated": false})
		return
	}
	if len([]rune(q)) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query too long"})
		return
	}

	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")

	limit := 200
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 500 {
		limit = 500
	}
	offset := 0
	if v := c.Query("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			offset = n
		}
	}

	dbSubtree := ""
	if p := c.Query("path"); p != "" {
		dbSubtree = mapPath(p, username, isAdmin)
	}

	sc, ok := buildSearchScope(username, isAdmin, dbSubtree)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	where, args := sc.sql()

	// LIKE with ESCAPE so that a query containing % or _ is matched literally.
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	where += ` AND filename LIKE ? ESCAPE '\'`
	args = append(args, "%"+escaped+"%")

	// When the admin is not allowed to see child trees we must over-fetch and
	// filter in Go, hence no LIMIT in SQL. A cap keeps a pathological query from
	// loading the whole table.
	const overFetchCap = 5000
	query := "SELECT * FROM files WHERE " + where +
		" ORDER BY filename COLLATE NOCASE ASC, id DESC LIMIT " + strconv.Itoa(overFetchCap+1)

	var rows []database.File
	if err := database.RODB.Select(&rows, query, args...); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	filtered := make([]database.File, 0, len(rows))
	for _, f := range rows {
		if sc.visible(f) {
			filtered = append(filtered, f)
		}
	}
	truncated := len(rows) > overFetchCap
	if truncated {
		filtered = filtered[:min(len(filtered), overFetchCap)]
	}

	total := len(filtered)
	if offset > 0 {
		if offset >= len(filtered) {
			filtered = nil
		} else {
			filtered = filtered[offset:]
		}
	}
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	out := make([]database.File, 0, len(filtered))
	for _, f := range filtered {
		f.Path = unmapPath(f.Path, username, isAdmin)
		// Never leak the share token of a file the user merely searched for;
		// listing does expose it, so keep parity with handleGetFiles.
		if f.ShareToken != nil && !f.IsFolder {
			f.DirectToken = *f.ShareToken
		}
		f.HasThumb = f.ThumbPath != nil && *f.ThumbPath != ""
		out = append(out, f)
	}

	c.JSON(http.StatusOK, gin.H{
		"files":     out,
		"total":     total,
		"truncated": truncated,
		"query":     q,
	})
}
