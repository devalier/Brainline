// Brainline runs a team of AI agents on your computer and shows their work.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/devalier/brainline/internal/config"
	"github.com/devalier/brainline/internal/engine"
	"github.com/devalier/brainline/internal/server"
)

//go:embed all:ui/dist
var ui embed.FS

func main() {
	log.SetFlags(0)
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	port := flag.Int("port", 4747, "port on this computer")
	dir := flag.String("data", "", "folder for the setup, log and work (default ~/.brainline)")
	quiet := flag.Bool("no-browser", false, "don't open the browser")
	practice := flag.Bool("practice", false, "try it with free stand-in agents, in a separate data folder")
	flag.Parse()
	if *dir == "" {
		if *dir = filepath.Join(home, ".brainline"); *practice {
			*dir += "-practice"
		}
	}
	if *dir, err = filepath.Abs(*dir); err != nil {
		log.Fatal(err)
	}
	// Taking the port first also keeps two Brainlines from sharing one data folder.
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatalf("Brainline may already be open at http://localhost:%d. To use another port: brainline -port %d\n(%v)", *port, *port+1, err)
	}
	unlock, err := lock(*dir)
	if err != nil {
		log.Fatal(err)
	}
	defer unlock()
	if *practice {
		if err := practiceSetup(filepath.Join(*dir, "config.json")); err != nil {
			log.Fatal(err)
		}
	}
	files, err := fs.Sub(ui, "ui/dist")
	if err != nil {
		log.Fatal(err)
	}
	s := &server.Server{UI: files, Dir: *dir}
	e, err := engine.Open(*dir, s.Changed)
	if err != nil {
		log.Fatal(err)
	}
	s.E, s.Keys = e, e.HasKey
	stop := make(chan struct{})
	go s.Pump(stop)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
			cancel()
		}
	}()
	address := fmt.Sprintf("http://localhost:%d", *port)
	fmt.Printf("Brainline is open at %s\nIts files are in %s\nPress Ctrl+C to close it.\n", address, *dir)
	if !*quiet {
		open(address)
	}
	<-ctx.Done()
	fmt.Println("\nClosing. Agents that are working will be stopped.")
	close(stop)
	srv.Close()
	e.Close()
}

func open(address string) {
	name, args := "xdg-open", []string{address}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", address}
	}
	_ = exec.Command(name, args...).Start()
}

func practiceSetup(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	c := config.Default()
	good := []string{"plan", "build", "check", "research", "create", "analyse", "write", "operate", "watch"}
	c.Agents = nil
	for i, n := range []string{"Ada", "Bo", "Cy"} {
		c.Agents = append(c.Agents, config.Agent{ID: "practice-" + string(rune('a'+i)), Name: n, Company: "Practice " + n, Type: config.Practice, GoodAt: good, Fit: 5 - i, Edit: "allow", Run: "deny", Net: "deny", Enabled: true})
	}
	return config.Save(path, c, 0o600)
}
