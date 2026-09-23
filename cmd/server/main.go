package main

import (
	"io/fs"
	"log"
	"net/http"

	"finance"
	"finance/internal/views/pages"

	"github.com/a-h/templ"
)

func main() {
	static, err := fs.Sub(finance.Static, "static")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.Handle("/", templ.Handler(pages.Hello()))
	log.Fatal(http.ListenAndServe(":8080", mux)) //nolint:gosec // stage-1 placeholder
}
