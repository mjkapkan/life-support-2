package main

import (
	"bytes"
	"net/http"
)

// memResponse collects a handler's answer in memory: for the page's requests
// in the browser build, and for commands from the remote page.
type memResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newMemResponse() *memResponse { return &memResponse{header: http.Header{}, status: http.StatusOK} }

func (m *memResponse) Header() http.Header         { return m.header }
func (m *memResponse) Write(b []byte) (int, error) { return m.body.Write(b) }
func (m *memResponse) WriteHeader(code int)        { m.status = code }
