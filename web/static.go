// Package web holds the server's HTML pages: templ components (*.templ, compiled to *_templ.go
// by `templ generate`) and the files under static/. It only draws pages from the view models
// in models.go; the handlers that read the database are in the main package (web.go).
//
// Java comparison: the templ files are like Thymeleaf/JSP templates, but type-checked by the Go
// compiler, and models.go holds the DTOs they are drawn from.
package web

import "embed"

// Static is everything under static/ (stylesheet, htmx, Leaflet), served at /static/.
//
//go:embed static
var Static embed.FS
