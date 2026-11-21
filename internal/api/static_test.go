package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"lorekeep/internal/api"
)

func TestClientFilesAreServedWithoutDirectoryListings(t *testing.T) {
	dist := fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><title>lorekeep</title>")},
		"assets/index.js":  {Data: []byte("console.log(1)")},
		"assets/index.css": {Data: []byte("body{}")},
	}
	h := api.WithClient(http.NotFoundHandler(), dist)
	tests := []struct {
		name, path string
		status     int
	}{
		{name: "index at the root", path: "/", status: http.StatusOK},
		{name: "a built asset", path: "/assets/index.js", status: http.StatusOK},
		{name: "directory of assets", path: "/assets/", status: http.StatusNotFound},
		{name: "missing file", path: "/nope.js", status: http.StatusNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.status {
				t.Errorf("GET %s = %d %q, want %d", tc.path, rec.Code, rec.Body, tc.status)
			}
		})
	}
}
