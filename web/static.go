// Package web holds the server's HTML pages: templ components (*.templ, compiled to *_templ.go
// by `templ generate`) and the files under static/. It only draws pages from the view models
// in models.go; the handlers that read the database are in the main package (web.go).
//
// Java comparison: the templ files are like Thymeleaf/JSP templates, but type-checked by the Go
// compiler, and models.go holds the DTOs they are drawn from.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

// Static is everything under static/ (stylesheet, htmx, Leaflet), served at /static/.
//
//go:embed static
var Static embed.FS

// staticTag is a short fingerprint of every file under static/. Pages add it to the address of
// our own files (/static/kiko.css?v=…), so browsers that kept yesterday's copy fetch the new one
// as soon as a new version is deployed, instead of waiting for their day-long cache to run out.
var staticTag = func() string {
	h := sha256.New()
	_ = fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := Static.ReadFile(path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}()

// asset is the address of one of our own static files, with the fingerprint.
func asset(name string) string { return "/static/" + name + "?v=" + staticTag }
