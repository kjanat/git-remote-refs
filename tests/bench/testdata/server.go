// Serve the built clients and Git CGI on one origin so browser requests need no CORS exceptions.
package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		log.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{
		"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
	}}
	requests, err := os.Create("requests.log")
	if err != nil {
		log.Fatal(err)
	}
	defer requests.Close()
	mux := http.NewServeMux()
	for _, kind := range []string{"legacy", "refs", "trees"} {
		for _, endpoint := range []string{"/info/refs", "/git-upload-pack"} {
			mux.HandleFunc("/"+kind+endpoint, func(w http.ResponseWriter, r *http.Request) {
				if kind == "legacy" {
					r.Header.Del("Git-Protocol")
				}
				if _, err := fmt.Fprintf(requests, "%s %s %s %s\n", kind, r.Method, endpoint, r.Header.Get("Git-Protocol")); err != nil {
					log.Fatal(err)
				}
				r.URL.Path = "/repo.git" + endpoint
				backend.ServeHTTP(w, r)
			})
		}
	}
	for _, rev := range []string{"base", "head"} {
		mux.Handle("/"+rev+"/dist/", http.StripPrefix("/"+rev+"/dist/", http.FileServer(http.Dir(filepath.Join(rev, "dist")))))
		mux.HandleFunc("/"+rev+"/run.mjs", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, filepath.Join(rev, "run.mjs"))
		})
	}
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<!DOCTYPE html>") })
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(listener.Addr())
	log.Fatal(http.Serve(listener, mux))
}
