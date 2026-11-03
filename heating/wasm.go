//go:build js && wasm

package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"syscall/js"

	"heating/internal/onewire"
)

// In the browser there is no hardware and no server: the page calls
// heatingFetch(method, url, body) for its API requests (see demo/shim.js), and
// the simulator stands in for the stove, the sensors and the plugs.
func main() {
	testVersion = true
	a, err := newApp("", "", true, 30)
	if err != nil {
		panic(err)
	}
	js.Global().Set("heatingFetch", js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, url, body := args[0].String(), args[1].String(), args[2].String()
		return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, p []js.Value) any {
			resolve := p[0]
			go func() { // a JS callback must not block
				w := newMemResponse()
				r, err := http.NewRequest(method, url, strings.NewReader(body))
				if err != nil {
					w.status = http.StatusBadRequest
				} else {
					r.Header.Set("Content-Type", "application/json")
					a.handler.ServeHTTP(w, r)
				}
				resolve.Invoke(map[string]any{"status": w.status, "type": w.header.Get("Content-Type"), "body": w.body.String()})
			}()
			return nil
		}))
	}))
	if ready := js.Global().Get("heatingReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {}
}

var errNoHardware = errors.New("no hardware in the browser")

func openOneWire(*Store) func() (onewire.Port, string, error) {
	return func() (onewire.Port, string, error) { return nil, "", errNoHardware }
}

func openStick(*Store) func() (io.ReadWriteCloser, string, error) {
	return func() (io.ReadWriteCloser, string, error) { return nil, "", errNoHardware }
}
