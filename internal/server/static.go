package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// assetHashes maps every static file (except .gz twins) to a short content hash.
func assetHashes(fsys fs.FS) (map[string]string, error) {
	m := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".gz") {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		m[p] = hex.EncodeToString(sum[:6])
		return nil
	})
	return m, err
}

// staticHandler serves embedded files. Versioned URLs (?v=hash) are cached
// forever; precompressed .gz twins are served when the client accepts gzip.
func staticHandler(fsys fs.FS, precompressed bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		st, err := fs.Stat(fsys, p)
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		// ?v=<hash> URLs and esbuild chunks (hash in the file name) never change.
		if r.URL.Query().Has("v") || strings.HasPrefix(p, "js/chunks/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		if precompressed && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			if _, err := fs.Stat(fsys, p+".gz"); err == nil {
				if ct := mime.TypeByExtension(path.Ext(p)); ct != "" {
					h.Set("Content-Type", ct)
				}
				h.Set("Content-Encoding", "gzip")
				h.Add("Vary", "Accept-Encoding")
				http.ServeFileFS(w, r, fsys, p+".gz")
				return
			}
		}
		http.ServeFileFS(w, r, fsys, p)
	})
}
