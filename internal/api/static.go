package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

type asset struct {
	plain, gz []byte
	kind, tag string
	immutable bool
}

// static serves the built dashboard from memory. Unknown paths get the page
// itself because the router runs in the browser.
func static(files fs.FS) (http.Handler, error) {
	assets := map[string]asset{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		a := asset{plain: b, kind: mime.TypeByExtension(path.Ext(name)), tag: hex.EncodeToString(sum[:8]), immutable: strings.HasPrefix(name, "assets/")}
		switch path.Ext(name) { // Windows takes these from the registry, which may be wrong
		case ".js":
			a.kind = "text/javascript; charset=utf-8"
		case ".css":
			a.kind = "text/css; charset=utf-8"
		case ".woff2":
			a.kind = "font/woff2"
		}
		if !strings.HasPrefix(a.kind, "font/") && a.kind != "image/webp" && a.kind != "image/png" {
			var buf bytes.Buffer
			z, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			z.Write(b)
			z.Close()
			if buf.Len() < len(b) {
				a.gz = buf.Bytes()
			}
		}
		assets["/"+name] = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "metode tidak didukung", http.StatusMethodNotAllowed)
			return
		}
		a, ok := assets[r.URL.Path]
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/assets/") || path.Ext(r.URL.Path) != "" {
				http.NotFound(w, r)
				return
			}
			if a, ok = assets["/index.html"]; !ok {
				http.Error(w, "dasbor belum dibangun: jalankan npm run build di folder web", http.StatusNotFound)
				return
			}
		}
		h := w.Header()
		h.Set("Content-Type", a.kind)
		h.Set("Vary", "Accept-Encoding")
		if a.immutable {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		body, tag := a.plain, a.tag
		if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			body, tag = a.gz, a.tag+"-gz"
			h.Set("Content-Encoding", "gzip")
		}
		h.Set("ETag", `"`+tag+`"`)
		if r.Header.Get("If-None-Match") == `"`+tag+`"` {
			h.Del("Content-Encoding")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write(body)
	}), nil
}
