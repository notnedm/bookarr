// Command demo runs a self-contained Bookarr instance for screenshots: fake
// metadata providers, indexer and download clients, a Bookarr with a temporary
// config directory, and seed data made only of public domain books. It needs no
// network. Run it from the repository root: go run ./tools/demo
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// version is what the demo instance reports on its About page.
const version = "0.5.0"

func main() {
	log.SetFlags(0)
	port := flag.Int("port", 8789, "port of the demo Bookarr")
	binary := flag.String("bin", "", "prebuilt bookarr binary (default: build ./cmd/bookarr)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *port, *binary); err != nil && ctx.Err() == nil {
		log.Fatalf("demo: %v", err)
	}
}

func run(ctx context.Context, port int, binary string) error {
	// A short, anonymous path: it shows up in the UI.
	parent := ""
	if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
		parent = "/tmp"
	}
	dir, err := os.MkdirTemp(parent, "bookarr-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fakes := "http://" + listener.Addr().String()
	mux := http.NewServeMux()
	openLibrary(mux)
	audible(mux, fakes+"/covers")
	prowlarr(mux, fakes)
	d := &downloads{dir: filepath.Join(dir, "downloads")}
	d.transmission(mux)
	d.sabnzbd(mux)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	// Refuse to seed somebody else's instance that happens to use the port.
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	probe, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("port %d is in use (choose another with -port): %w", port, err)
	}
	probe.Close()

	if binary == "" {
		log.Print("building bookarr…")
		binary = filepath.Join(dir, "bookarr")
		ldflags := "-X main.version=" + version
		// The About page shows the commit; a source tree without git has none.
		if commit, err := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD").Output(); err == nil {
			ldflags += " -X main.commit=" + strings.TrimSpace(string(commit))
		}
		build := exec.CommandContext(ctx, "go", "build", "-ldflags", ldflags, "-o", binary, "./cmd/bookarr")
		build.Stdout, build.Stderr = os.Stdout, os.Stderr
		if err := build.Run(); err != nil {
			return fmt.Errorf("building bookarr (run from the repository root): %w", err)
		}
	}

	roots := map[string]string{"ebook": filepath.Join(dir, "library", "ebooks"), "audiobook": filepath.Join(dir, "library", "audiobooks")}
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return err
	}
	calibre := findCalibre()

	_, fakePort, _ := net.SplitHostPort(listener.Addr().String())
	env := []string{
		"SERVER__PORT=" + strconv.Itoa(port),
		"SERVER__BINDADDRESS=127.0.0.1",
		"APP__CONFIGDIR=" + filepath.Join(dir, "config"),
		"AUTH__METHOD=local",
		"LOG__LEVEL=error",
		"METADATA__OPENLIBRARYURL=" + fakes + "/ol",
		"METADATA__OPENLIBRARYCOVERSURL=" + fakes + "/covers",
		"METADATA__AUDIBLEURL=" + fakes + "/audible",
		"METADATA__ENABLEOPENLIBRARY=true",
		"METADATA__ENABLEAUDIBLE=true",
		"METADATA__ENABLEGOOGLEBOOKS=false",
		"METADATA__ENABLEHARDCOVER=false",
		"ROOTFOLDERS__EBOOK=" + roots["ebook"],
		"ROOTFOLDERS__AUDIOBOOK=" + roots["audiobook"],
		"DOWNLOADCLIENTS__TRANSMISSION__KIND=transmission",
		"DOWNLOADCLIENTS__TRANSMISSION__HOST=127.0.0.1",
		"DOWNLOADCLIENTS__TRANSMISSION__PORT=" + fakePort,
		"DOWNLOADCLIENTS__TRANSMISSION__URLBASE=/transmission",
		"DOWNLOADCLIENTS__SABNZBD__KIND=sabnzbd",
		"DOWNLOADCLIENTS__SABNZBD__HOST=127.0.0.1",
		"DOWNLOADCLIENTS__SABNZBD__PORT=" + fakePort,
		"DOWNLOADCLIENTS__SABNZBD__URLBASE=/sabnzbd",
		"DOWNLOADCLIENTS__SABNZBD__APIKEY=" + apiKey,
		"PROWLARR__URL=" + fakes + "/prowlarr",
		"PROWLARR__APIKEY=" + apiKey,
	}
	if calibre != "" {
		env = append(env, "CONVERSION__EBOOKCONVERTPATH="+calibre)
	}

	child := exec.Command(binary)
	// The demo must not pick up the caller's own Bookarr configuration.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "BOOKARR__") && !strings.HasPrefix(kv, "TZ=") {
			child.Env = append(child.Env, kv)
		}
	}
	for _, kv := range env {
		child.Env = append(child.Env, "BOOKARR__"+kv)
	}
	// Screenshots should not tell where they were taken.
	child.Env = append(child.Env, "TZ=UTC")
	// Its log is of interest only when something goes wrong.
	logFile, err := os.Create(filepath.Join(dir, "bookarr.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	child.Stdout, child.Stderr = logFile, logFile
	if err := child.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	defer func() {
		_ = child.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = child.Process.Kill()
		}
	}()

	url := "http://" + address
	seeding, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case err := <-exited:
			exited <- err
			cancel(fmt.Errorf("bookarr exited: %v", err))
		case <-seeding.Done():
		}
	}()
	log.Print("seeding…")
	s := &seeder{ctx: seeding, base: url + "/api/v1", dir: dir, roots: roots, calibre: calibre != ""}
	if err := s.seed(); err != nil {
		if cause := context.Cause(seeding); cause != nil {
			err = cause
		}
		if _, serr := logFile.Seek(0, io.SeekStart); serr == nil {
			_, _ = io.Copy(os.Stderr, logFile)
		}
		return err
	}

	log.Printf("\nBookarr demo ready: %s\n  admin / %s\n  reader / %s\nScreenshot list: tools/demo/README.md. Ctrl-C stops and removes everything.", url, password, password)
	<-seeding.Done()
	if cause := context.Cause(seeding); !errors.Is(cause, context.Canceled) {
		return cause
	}
	return nil
}

// findCalibre returns the path of ebook-convert, or "".
func findCalibre() string {
	for _, name := range []string{"ebook-convert", "/Applications/calibre.app/Contents/MacOS/ebook-convert"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}
