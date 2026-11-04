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
	listen := flag.String("listen", "", "address for the web page, overriding the configuration (e.g. 127.0.0.1:8080)")
	doList := flag.Bool("list-ports", false, "list USB serial ports and exit")
	doBus := flag.Bool("check-bus", false, "read the 1-Wire sensors for -rounds rounds, report errors, and exit")
	doStick := flag.Bool("check-stick", false, "check the Zigbee stick answers, without changing it, and exit")
	port := flag.String("port", "auto", "with -check-bus or -check-stick: the port (/dev/... or usb:VID:PID)")
	rounds := flag.Int("rounds", 30, "with -check-bus: how many rounds to read")
	expect := flag.Int("expect", 0, "with -check-bus: how many sensors are connected (0: do not check)")
	doJoin := flag.Bool("cloud-join", false, "connect this controller to a Firebase project for remote access, and exit")
	project := flag.String("project", cloudProject, "with -cloud-join: the Firebase project ID")
	apiKey := flag.String("api-key", cloudAPIKey, "with -cloud-join: the project's web API key")
	owners := flag.String("owners", "", "with -cloud-join: e-mail addresses allowed to use the remote page, comma separated")
	flag.Parse()
	if d := os.Getenv("HEATING_LEDS_DIR"); d != "" { // a stand-in for /sys/class/leds, for tests on a PC
		ledsDir = d
	}
	switch {
	case *doJoin:
		os.Exit(cloudJoin(*configPath, *project, *apiKey, *owners))
	case *doList:
		os.Exit(listPorts())
	case *doBus:
		os.Exit(checkBus(*port, *rounds, *expect))
	case *doStick:
		os.Exit(checkStick(*port))
	}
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
	if *listen == "" {
		*listen = a.store.Get().Listen
	}
	a.listen = *listen
	srv := &http.Server{Addr: *listen, Handler: a.handler, ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	log.Printf("web page on %s", *listen)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	a.events.Add(M("ev.stopping"))
	a.leds.Restore()
	srv.Close()
}
