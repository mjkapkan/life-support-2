//go:build !js

package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	configPath := flag.String("config", "heating.json", "configuration file, created on first run")
	dataDir := flag.String("data", "data", "directory for history and the event log")
	simMode := flag.Bool("sim", false, "run against a simulated stove, sensors and plugs")
	simSpeed := flag.Float64("sim-speed", 30, "with -sim: how many times faster than real time")
	flag.Parse()
	if *simMode { // keep simulated state away from the real files
		set := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
		if !set["config"] {
			*configPath = "sim.json"
		}
		if !set["data"] {
			*dataDir = "sim-data"
		}
	}

	a, err := newApp(*configPath, *dataDir, *simMode, *simSpeed)
	if err != nil {
		log.Fatal(err)
	}
	listen := a.store.Get().Listen
	srv := &http.Server{Addr: listen, Handler: a.handler, ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	log.Printf("web page on %s", listen)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	a.events.Add("Controller stopping; the plugs keep their state until it runs again")
	srv.Close()
}
