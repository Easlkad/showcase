// Package theme holds the stylesheet shared by the site and the demos, so
// every page under easlkad.live looks the same.
package theme

import (
	"embed"
	"net/http"
	"strconv"
	"time"
)

//go:embed style.css demo.css htmx.min.js favicon.svg og.png
var files embed.FS

// Static serves the shared CSS, htmx and favicon with a one-day cache. Mount it
// with http.StripPrefix.
func Static() http.Handler {
	return CacheFor(24*time.Hour, http.FileServerFS(files))
}

// CacheFor sets a public Cache-Control header of d on every response.
func CacheFor(d time.Duration, next http.Handler) http.Handler {
	value := "public, max-age=" + strconv.Itoa(int(d.Seconds()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", value)
		next.ServeHTTP(w, r)
	})
}
