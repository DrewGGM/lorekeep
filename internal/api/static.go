package api

import (
	"io/fs"
	"net/http"
)

// WithClient serves the built web client in dist at / and leaves every /v1
// route to apiHandler. Client and API share one origin, so the browser needs
// no CORS. A dist without files answers 404 at /, which is what the eval
// harness, running without a client build, gets.
func WithClient(apiHandler http.Handler, dist fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/", apiHandler)
	mux.Handle("/", http.FileServerFS(dist))
	return mux
}
