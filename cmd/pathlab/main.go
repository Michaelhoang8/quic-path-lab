package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Michaelhoang8/quic-path-lab/internal/console"
	"github.com/Michaelhoang8/quic-path-lab/internal/pathlab"
)

func main() {
	profileName := flag.String("profile", "baseline", "Fixed loopback fault profile")
	output := flag.String("output", "runtime/runs", "Public sanitized run destination")
	suite := flag.Bool("suite", false, "Run all seven profiles and TLS/stream boundary drills")
	repetitions := flag.Int("repetitions", 3, "Suite repetitions, 1 to 5")
	serve := flag.Bool("serve", false, "Serve the loopback-only flight recorder")
	address := flag.String("listen", "127.0.0.1:8851", "Loopback HTTP address")
	recorded := flag.String("recorded", "evidence/runs", "Recorded suite directory")
	flag.Parse()
	if *serve {
		host, _, err := net.SplitHostPort(*address)
		if err != nil || host != "127.0.0.1" {
			log.Fatal("HTTP listener must use 127.0.0.1")
		}
		listener, err := net.Listen("tcp4", *address)
		if err != nil {
			log.Fatal(err)
		}
		app, err := console.New(listener.Addr().String(), *recorded, *output)
		if err != nil {
			listener.Close()
			log.Fatal(err)
		}
		server := &http.Server{Handler: app, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		go func() {
			<-ctx.Done()
			app.Close()
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			server.Shutdown(shutdown)
		}()
		fmt.Printf("Flight recorder: http://%s\n", listener.Addr())
		if err := server.Serve(listener); err != http.ErrServerClosed {
			log.Fatal(err)
		}
		return
	}
	if *suite {
		if *repetitions < 1 || *repetitions > 5 {
			log.Fatal("repetitions must be 1 to 5")
		}
		if err := os.MkdirAll(*output, 0755); err != nil {
			log.Fatal(err)
		}
		passed := true
		ids := []string{}
		for repetition := 0; repetition < *repetitions; repetition++ {
			for _, profile := range pathlab.Profiles() {
				id := pathlab.NewRunID(profile.ID)
				result, err := pathlab.Run(context.Background(), profile, filepath.Join("runtime", "private", id), filepath.Join(*output, id), nil)
				if err != nil {
					log.Fatal(err)
				}
				ids = append(ids, id)
				passed = passed && result.Passed
				fmt.Printf("%s passed=%v duration_ms=%.2f\n", id, result.Passed, result.DurationMS)
			}
		}
		drills, err := pathlab.RunBoundaryDrills(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		for _, ok := range drills.Checks {
			passed = passed && ok
		}
		encoded, _ := json.MarshalIndent(map[string]any{"schema_version": 1, "run_ids": ids, "boundary_drills": drills, "passed": passed}, "", "  ")
		if err := os.WriteFile(filepath.Join(*output, "suite.json"), append(encoded, '\n'), 0644); err != nil {
			log.Fatal(err)
		}
		if !passed {
			os.Exit(1)
		}
		return
	}
	profile, err := pathlab.FindProfile(*profileName)
	if err != nil {
		log.Fatal(err)
	}
	id := pathlab.NewRunID(profile.ID)
	result, err := pathlab.Run(context.Background(), profile, filepath.Join("runtime", "private", id), filepath.Join(*output, id), nil)
	if err != nil {
		log.Fatal(err)
	}
	summary, _ := json.Marshal(map[string]any{"id": result.ID, "passed": result.Passed, "duration_ms": result.DurationMS, "network": result.Network, "assertions": result.Assertions})
	fmt.Println(string(summary))
	if !result.Passed {
		os.Exit(1)
	}
}
