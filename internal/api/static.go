package api

import (
	"io/fs"
	"net/http"
	"path"
)

// WithClient serves the built web client in dist at / and leaves every /v1
// route to apiHandler. Client and API share one origin, so the browser needs
// no CORS. A dist without files answers 404 at /, which is what the eval
// harness, running without a client build, gets.
func WithClient(apiHandler http.Handler, dist fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/", apiHandler)
	mux.Handle("/", http.FileServerFS(noListing{dist}))
	return mux
}

// noListing hides every directory without an index.html, so the file
// server answers 404 where it would otherwise list the directory.
type noListing struct{ fs.FS }

func (n noListing) Open(name string) (fs.File, error) {
	f, err := n.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && info.IsDir() {
		_, err = fs.Stat(n.FS, path.Join(name, "index.html"))
	}
	if err != nil {
		_ = f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}
