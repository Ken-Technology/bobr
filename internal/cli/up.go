// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server"
)

// postgresImage is the Postgres of a local start: the image the postgres service of the repo's compose.yaml
// pins. TestUpImageMatchesCompose fails when the two differ.
const postgresImage = "postgres:17@sha256:223efeb196329b55b3b9a13db144956411dbc18e727e59f681c3e0aede6475cf"

const (
	upReadyWait  = 30 * time.Second       // how long bobr may take to answer GET /healthz: the first start runs every migration
	upReadyPoll  = 50 * time.Millisecond  // how often bobr up asks
	upPullTries  = 3                      // how many times bobr up runs docker pull before it gives up
	upStartTries = 5                      // how many times it starts the container while the port Docker picks is in use
	upPgWait     = 60 * time.Second       // how long Postgres may take to answer, once its image is on the machine
	upPgPoll     = 500 * time.Millisecond // how often bobr up asks
	upStopWait   = 30 * time.Second       // how long docker stop may take
	upFakeWait   = 10 * time.Second       // how long the fakevendor child may take to print its address
	upFakeStop   = 5 * time.Second        // how long it may take to stop before it is killed
)

// upPullPause is how long bobr up waits between two docker pulls. Tests shorten it.
var upPullPause = 5 * time.Second

// upCommand is `bobr up`: bobr in this process, with Postgres in a Docker container it starts, reuses and stops.
var upCommand localCommand

func init() {
	upCommand = localCommand{
		path:    []string{"up"},
		usage:   "up [--dir DIR] [--port 8080] [--project default] [--fake] [--no-open] [--json]",
		summary: "Run bobr on this machine, with Postgres in Docker",
		run:     runUp,
	}
	registerLocal(upCommand)
}

// postgresRunner runs the Postgres of a local start. dockerPostgres is the real one; tests replace newPostgresRunner.
type postgresRunner interface {
	// Check reports whether Docker answers. Its error is the reason, as docker printed it.
	Check(ctx context.Context) error
	// Exists reports whether the container or the volume is there.
	Exists(ctx context.Context, container, volume string) (bool, error)
	// Start starts the container, creating it with the volume when it is not there, waits until Postgres
	// answers, and returns the database URL with the port Docker published on 127.0.0.1.
	Start(ctx context.Context, container, volume, password string) (string, error)
	// Stop stops the container. The volume keeps the data.
	Stop(ctx context.Context, container string) error
}

var newPostgresRunner = func(env Env) postgresRunner { return dockerPostgres{stderr: env.Stderr} }

// openBrowser opens url in the browser: open on macOS, xdg-open elsewhere. Tests replace it.
var openBrowser = func(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// runUp is `bobr up`. Every failure before the three lines are printed goes through fail, so under --json
// stdout holds one JSON value.
func runUp(ctx context.Context, env Env, args []string) int {
	asJSON := jsonWanted(args)
	flags := flag.NewFlagSet("bobr up", flag.ContinueOnError)
	dirFlag := flags.String("dir", "", "the folder for the keys, the lock file and the ledger's spill file (default ~/.bobr)")
	port := flags.Int("port", 8080, "the port bobr serves on, on 127.0.0.1 and ::1")
	project := flags.String("project", "default", "the project a new database gets")
	fake := flags.Bool("fake", false, "run the fakevendor binary and register vendor fake, model fake-small, group demo and operation demo.hello on it")
	noOpen := flags.Bool("no-open", false, "do not open the app in the browser")
	pos, code, ok := localParse(env, upCommand, flags, args)
	if !ok {
		return code
	}
	switch {
	case len(pos) > 0:
		return localUsageError(env, upCommand, flags, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	case *port < 1 || *port > 65535:
		return localUsageError(env, upCommand, flags, fmt.Sprintf("--port %d is not from 1 to 65535", *port))
	case !core.ValidName(*project):
		return localUsageError(env, upCommand, flags, fmt.Sprintf("--project %q is not a name: lowercase letters and digits, then also . _ -", *project))
	}

	home := env.Getenv("HOME")
	dir := *dirFlag
	if dir == "" {
		if home == "" {
			return fail(env, asJSON, ExitConfig, CodeConfig, "HOME is not set; pass --dir", "")
		}
		dir = filepath.Join(home, ".bobr")
	}
	dir, err := filepath.Abs(dir)
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err != nil {
		return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("create %s: %v", dir, err), "")
	}
	// MkdirAll sets no mode on a folder that exists: another user who made it first could have put keys they
	// know in it.
	if err := privateFolder(dir); err != nil {
		return fail(env, asJSON, ExitConfig, CodeConfig, err.Error(), "")
	}
	release, err := lockFolder(dir)
	if err != nil {
		return fail(env, asJSON, ExitError, CodeLocal, err.Error(), "")
	}
	defer release()

	var fakePath string
	if *fake {
		if fakePath, err = findFakevendor(); err != nil {
			return fail(env, asJSON, ExitConfig, CodeConfig, "--fake needs the fakevendor binary next to bobr or on PATH; it ships in every release archive", "")
		}
	}
	// The port, before Docker: a port another process holds fails here, before a pull, a container or a key
	// file, and the server serves on these listeners, so no process can take the port while Postgres starts,
	// nor answer bobr up's GET /healthz in place of this bobr.
	listen := fmt.Sprintf("127.0.0.1:%d", *port)
	lns, err := upListen(*port)
	if err != nil {
		return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("bobr cannot serve: %v", err), "")
	}
	defer func() { // after a start that failed; the server has closed them otherwise
		for _, ln := range lns {
			_ = ln.Close()
		}
	}()
	pg := newPostgresRunner(env)
	if err := pg.Check(ctx); err != nil {
		return fail(env, asJSON, ExitConfig, CodeConfig, fmt.Sprintf("bobr up runs Postgres in Docker, and Docker does not answer: %s. "+
			"Install or start Docker, or run bobr serve with BOBR_DATABASE_URL set to a Postgres you run.", strings.TrimRight(err.Error(), ". ")), "")
	}
	container, volume := upNames(dir)
	key, password, exit, err := upSecrets(ctx, pg, dir, container, volume)
	if err != nil {
		code := CodeLocal
		if exit == ExitConfig {
			code = CodeConfig
		}
		return fail(env, asJSON, exit, code, err.Error(), "")
	}
	dbURL, err := pg.Start(ctx, container, volume, password)
	if err != nil {
		if ctx.Err() != nil {
			return ExitOK // stopped while Postgres started
		}
		return fail(env, asJSON, ExitError, CodeLocal, err.Error(), "")
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), upStopWait)
		defer cancel()
		if err := pg.Stop(sctx, container); err != nil {
			fmt.Fprintf(env.Stderr, "bobr up: warning: %v; stop it with docker stop %s\n", err, container)
			return
		}
		fmt.Fprintf(env.Stderr, "bobr up: stopped; container %s is stopped and volume %s keeps the data\n", container, volume)
	}()

	// The server's settings: the user's environment with these on top.
	url := fmt.Sprintf("http://localhost:%d", *port)
	base := fmt.Sprintf("http://127.0.0.1:%d", *port) // where bobr up itself reaches the server
	over := map[string]string{
		"BOBR_DATABASE_URL":    dbURL,
		"BOBR_MASTER_KEY":      key,
		"BOBR_LISTEN":          listen,
		"BOBR_PUBLIC_URL":      url,
		"BOBR_LEDGER_SPILL":    filepath.Join(dir, "ledger-spill.ndjson"),
		"BOBR_BOOTSTRAP_TOKEN": "", // so only the first project can be made
		// Sign-in by the admin key only.
		"BOBR_OIDC_ISSUER": "", "BOBR_OIDC_CLIENT_ID": "", "BOBR_OIDC_CLIENT_SECRET": "", "BOBR_OIDC_ALLOWED_DOMAINS": "",
	}
	if strings.TrimSpace(env.Getenv("BOBR_LOG_LEVEL")) == "" {
		over["BOBR_LOG_LEVEL"] = "warn" // so the three lines stay readable
	}
	getenv := func(k string) string {
		if v, ok := over[k]; ok {
			return v
		}
		return env.Getenv(k)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fail(env, asJSON, ExitConfig, CodeConfig, err.Error(), "")
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel)) // config.Load allows only valid levels
	log := slog.New(slog.NewJSONHandler(env.Stderr, &slog.HandlerOptions{Level: level}))

	// The fakevendor child stops after the server, which lets the calls in flight finish first.
	var child *fakeChild
	defer func() {
		if child != nil {
			child.stop()
		}
	}()
	srvCtx, srvCancel := context.WithCancel(ctx)
	defer srvCancel()
	srv := &upServing{cancel: srvCancel, served: make(chan error, 1)}
	go func() { srv.served <- server.ServeOn(srvCtx, cfg, lns, log, env.Version) }()
	defer srv.stop()

	if err := upWaitReady(ctx, srv, base); err != nil || ctx.Err() != nil {
		if ctx.Err() != nil {
			return ExitOK // stopped before it was ready
		}
		return fail(env, asJSON, ExitError, CodeLocal, err.Error(), "")
	}

	// The fakevendor child starts before the project is made, so its failure leaves the database new.
	if *fake {
		if child, err = startFakevendor(fakePath, env.Stderr); err != nil {
			return fail(env, asJSON, ExitError, CodeLocal, "fakevendor did not start: "+err.Error(), "")
		}
	}

	// The project and its admin key, on a new database.
	status, body, err := send(ctx, conn{url: base}, catalog.Request{Method: "POST", Path: "/admin/v1/projects", Body: map[string]string{"name": *project}})
	if err != nil {
		if ctx.Err() != nil {
			return ExitOK
		}
		return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("cannot reach bobr at %s: %v", base, err), "")
	}
	var newKey string
	switch status {
	case http.StatusCreated:
		var created struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(body, &created); err != nil || created.Key == "" {
			return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %s", body), "")
		}
		newKey = created.Key
	case http.StatusUnauthorized: // a project exists: the database is not new
	default:
		return answerError(env, asJSON, status, body)
	}
	cfgPath := configPath(env.Getenv)
	cfgShown := shortPath(cfgPath, home)
	saved, notSaved := false, ""
	if newKey != "" {
		_, statErr := os.Stat(cfgPath)
		switch {
		case cfgPath == "":
			notSaved = "not saved: HOME is not set"
		case statErr == nil:
			notSaved = fmt.Sprintf("not saved, because %s exists", cfgShown)
		case !errors.Is(statErr, os.ErrNotExist):
			notSaved = fmt.Sprintf("not saved: %v", statErr)
		default:
			if err := writeConfig(cfgPath, fileConfig{URL: url, Key: newKey}); err != nil {
				fmt.Fprintf(env.Stderr, "bobr up: warning: save %s: %v\n", cfgPath, err)
				notSaved = fmt.Sprintf("not saved: %v", err)
			} else {
				saved = true
			}
		}
	}
	// The key line goes on stdout with the other lines, or on stderr when bobr up exits before them: the key
	// of a new database is shown this once.
	keyLine, keyShown := "", false
	switch {
	case newKey != "" && saved:
		keyLine = fmt.Sprintf("Admin key (saved to %s, shown once): %s\n", cfgShown, newKey)
	case newKey != "":
		keyLine = fmt.Sprintf("Admin key (%s; shown once): %s\n", notSaved, newKey)
	}
	defer func() {
		if keyLine != "" && !keyShown {
			fmt.Fprint(env.Stderr, keyLine)
		}
	}()

	if *fake {
		adminKey := newKey
		if adminKey == "" {
			// The saved key goes only to the URL it was saved for, as for any command.
			if c, err := connection(func(k string) string {
				if k == "BOBR_URL" {
					return url
				}
				return env.Getenv(k)
			}); err == nil {
				adminKey = c.key
			}
		}
		noKey := fmt.Sprintf("bobr up: no admin key for %s in %s or BOBR_KEY, so vendor fake still has its old address; "+
			"set BOBR_KEY and run bobr up again\n", url, cfgShown)
		if adminKey == "" {
			fmt.Fprint(env.Stderr, noKey)
		} else {
			req := catalog.Request{Method: "POST", Path: "/admin/v1/apply", Body: fakeRegistry(child.url),
				Header: map[string]string{core.HeaderReason: "bobr up --fake"}}
			status, body, err := send(ctx, conn{url: base, key: adminKey}, req)
			switch {
			case err != nil && ctx.Err() != nil:
				return ExitOK
			case err != nil:
				return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("cannot reach bobr at %s: %v", base, err), "")
			case status == http.StatusUnauthorized || status == http.StatusForbidden:
				fmt.Fprint(env.Stderr, noKey)
			case status >= 400:
				return answerError(env, asJSON, status, body)
			}
		}
	}

	if asJSON {
		out := struct {
			URL        string `json:"url"`
			Container  string `json:"container"`
			Volume     string `json:"volume"`
			AdminKey   string `json:"admin_key,omitempty"`
			ConfigPath string `json:"config_path,omitempty"`
		}{URL: url, Container: container, Volume: volume, AdminKey: newKey}
		if saved {
			out.ConfigPath = cfgPath
		}
		writeJSONValue(env.Stdout, out)
	} else {
		// One write, so a reader sees the lines together.
		fmt.Fprintf(env.Stdout, "bobr is running at %s\nStore: Postgres in Docker container %s, data in volume %s\n%s", url, container, volume, keyLine)
	}
	keyShown = true
	if !*noOpen {
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(env.Stderr, "bobr up: warning: could not open the browser: %v; open %s yourself\n", err, url)
		}
	}

	// Serve until Ctrl-C cancels ctx. The defers then stop the fakevendor child and the container.
	if err := srv.wait(); err != nil {
		return fail(env, false, ExitError, CodeLocal, "bobr stopped: "+err.Error(), "")
	}
	if ctx.Err() == nil {
		return fail(env, false, ExitError, CodeLocal, "bobr stopped on its own", "")
	}
	return ExitOK
}

// upListen listens on port on 127.0.0.1 and on ::1. bobr up prints, opens and saves http://localhost:port,
// and localhost resolves to ::1 first on many machines: a process that held [::1]:port alone would get the
// browser and every CLI call with the saved admin key. So a port another process holds on either address
// fails. A machine with no IPv6 loopback gets the 127.0.0.1 listener alone.
func upListen(port int) ([]net.Listener, error) {
	ln4, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	ln6, err := net.Listen("tcp", fmt.Sprintf("[::1]:%d", port))
	switch {
	case err == nil:
		return []net.Listener{ln4, ln6}, nil
	case noLoopback6(err):
		return []net.Listener{ln4}, nil
	default:
		_ = ln4.Close()
		return nil, err
	}
}

// upNames are the container and the volume of the local start in dir, an absolute path: bobr-up-<h> and
// bobr-up-<h>-data, where <h> is the first 12 hex digits of the SHA-256 of dir.
func upNames(dir string) (container, volume string) {
	sum := sha256.Sum256([]byte(dir))
	container = "bobr-up-" + hex.EncodeToString(sum[:])[:12]
	return container, container + "-data"
}

// upSecrets reads dir's master.key and postgres.password, and writes the ones that are missing, unless
// Docker still holds the container or the volume of an earlier start in dir: new keys could not read its
// data. exit is the exit code of err.
func upSecrets(ctx context.Context, pg postgresRunner, dir, container, volume string) (key, password string, exit int, err error) {
	keyPath, pwPath := filepath.Join(dir, "master.key"), filepath.Join(dir, "postgres.password")
	key, haveKey, err := readSecret(keyPath)
	if err != nil {
		return "", "", ExitConfig, err
	}
	password, havePw, err := readSecret(pwPath)
	if err != nil {
		return "", "", ExitConfig, err
	}
	if b, err := base64.StdEncoding.DecodeString(key); haveKey && (err != nil || len(b) != 32) {
		return "", "", ExitConfig, fmt.Errorf("%s is not base64 of 32 bytes", keyPath)
	}
	if b, err := hex.DecodeString(password); havePw && (err != nil || len(b) != 16) {
		return "", "", ExitConfig, fmt.Errorf("%s is not 32 hex digits", pwPath)
	}
	if haveKey && havePw {
		return key, password, ExitOK, nil
	}
	held, err := pg.Exists(ctx, container, volume)
	if err != nil {
		return "", "", ExitError, fmt.Errorf("look for %s and %s in Docker: %v", container, volume, err)
	}
	if held {
		return "", "", ExitConfig, fmt.Errorf("%s has no master.key or postgres.password, but Docker still holds %s or %s from an earlier "+
			"local start in this folder, and new keys could not read its data. Remove them first: docker rm -f %s && docker volume rm %s",
			dir, container, volume, container, volume)
	}
	if !haveKey {
		key = base64.StdEncoding.EncodeToString(randomBytes(32))
		if err := writeSecret(keyPath, key); err != nil {
			return "", "", ExitError, err
		}
	}
	if !havePw {
		password = hex.EncodeToString(randomBytes(16))
		if err := writeSecret(pwPath, password); err != nil {
			return "", "", ExitError, err
		}
	}
	return key, password, ExitOK, nil
}

// readSecret reads one key file, trimmed. ok is false when it does not exist.
func readSecret(path string) (value string, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(b)), true, nil
}

// writeSecret creates path, mode 0600, with value and a newline. It never replaces a file.
func writeSecret(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(value + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %v", path, err)
	}
	return f.Close()
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return b
}

// shortPath is path with ~ in place of home when it is under home.
func shortPath(path, home string) string {
	if rel, err := filepath.Rel(home, path); home != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Join("~", rel)
	}
	return path
}

// upServing is server.Serve running in its goroutine.
type upServing struct {
	cancel context.CancelFunc
	served chan error // Serve's answer
	done   bool       // err holds it
	err    error
}

// wait waits for Serve to end and returns its error.
func (s *upServing) wait() error {
	if !s.done {
		s.err, s.done = <-s.served, true
	}
	return s.err
}

// stop stops Serve and waits for it.
func (s *upServing) stop() error {
	s.cancel()
	return s.wait()
}

// upWaitReady waits until base/healthz answers 200: every upReadyPoll, for at most upReadyWait. It returns
// nil at once when ctx ends.
func upWaitReady(ctx context.Context, s *upServing, base string) error {
	hc := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(upReadyWait)
	tick := time.NewTicker(upReadyPoll)
	defer tick.Stop()
	for {
		select {
		case err := <-s.served:
			s.err, s.done = err, true
			if err == nil {
				err = errors.New("it stopped")
			}
			return fmt.Errorf("bobr did not start: %w", err)
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil); err == nil {
			if resp, err := hc.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		if time.Now().After(deadline) {
			return errors.New("bobr did not start within 30 seconds")
		}
	}
}

// fakeRegistry is what --fake applies: vendor fake on the fakevendor child at fvURL, model fake-small on it,
// group demo and operation demo.hello. The prices are invented, so a call has a cost.
func fakeRegistry(fvURL string) []map[string]any {
	return []map[string]any{
		{"kind": "vendor", "name": "fake", "spec": map[string]any{"adapter": "openai", "base_url": fvURL + "/v1"}},
		{"kind": "model", "name": "fake-small", "spec": map[string]any{
			"types": []string{"chat"},
			"price": map[string]float64{"input": 0.1, "output": 0.4},
			"route": []any{map[string]any{"vendors": []any{map[string]string{"vendor": "fake", "vendor_model": "fake-small"}}}},
		}},
		{"kind": "group", "name": "demo", "spec": map[string]any{"settings": map[string]string{"model": "fake-small"}}},
		{"kind": "operation", "name": "demo.hello", "spec": map[string]string{"group": "demo", "type": "chat"}},
	}
}

// findFakevendor finds the fakevendor binary: the one next to the running bobr, else the first on the PATH.
func findFakevendor() (string, error) {
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			p := filepath.Join(filepath.Dir(exe), "fakevendor")
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return p, nil
			}
		}
	}
	return exec.LookPath("fakevendor")
}

// fakeChild is the fakevendor binary running as a child process.
type fakeChild struct {
	cmd     *exec.Cmd
	url     string        // http://127.0.0.1:<port>, as it printed
	done    chan struct{} // closed when it has exited
	waitErr error         // set before done is closed
}

// startFakevendor runs the fakevendor at path on a free port of 127.0.0.1, with no key to check, and waits
// up to upFakeWait for its first line, "fake vendor at <url>". Its stderr goes to stderr.
func startFakevendor(path string, stderr io.Writer) (*fakeChild, error) {
	first := &firstLine{line: make(chan string, 1)}
	cmd := exec.Command(path, "-listen", "127.0.0.1:0")
	cmd.Stdout, cmd.Stderr = first, stderr
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &fakeChild{cmd: cmd, done: make(chan struct{})}
	go func() {
		c.waitErr = cmd.Wait()
		close(c.done)
	}()
	timer := time.NewTimer(upFakeWait)
	defer timer.Stop()
	select {
	case line := <-first.line:
		u, ok := strings.CutPrefix(line, "fake vendor at ")
		if u = strings.TrimSpace(u); ok && strings.HasPrefix(u, "http://") {
			c.url = u
			return c, nil
		}
		c.stop()
		return nil, fmt.Errorf("it printed %q, not its address", line)
	case <-c.done:
		return nil, fmt.Errorf("it exited: %v", c.waitErr)
	case <-timer.C:
		c.stop()
		return nil, fmt.Errorf("it printed no address within %s", upFakeWait)
	}
}

// stop interrupts the child, kills it when it has not exited within upFakeStop, and waits for it.
func (c *fakeChild) stop() {
	select {
	case <-c.done:
		return
	default:
	}
	_ = c.cmd.Process.Signal(os.Interrupt)
	timer := time.NewTimer(upFakeStop)
	defer timer.Stop()
	select {
	case <-c.done:
	case <-timer.C:
		_ = c.cmd.Process.Kill()
		<-c.done
	}
}

// firstLine is a writer that sends the first line written to it, without its line break, on line, and
// drops everything else.
type firstLine struct {
	mu   sync.Mutex
	buf  []byte
	sent bool
	line chan string // buffered, one
}

func (w *firstLine) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sent {
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	if i := bytes.IndexByte(w.buf, '\n'); i >= 0 || len(w.buf) > 4096 {
		if i < 0 {
			i = len(w.buf)
		}
		w.sent = true
		w.line <- string(w.buf[:i])
		w.buf = nil
	}
	return len(p), nil
}

// dockerPostgres runs Postgres with the docker command. stderr gets docker pull's progress.
type dockerPostgres struct{ stderr io.Writer }

// docker runs docker with args, and with extraEnv on top of this process's environment, and returns its
// stdout. Its error is what docker printed on stderr, trimmed, or how it failed when it printed nothing.
func (d dockerPostgres) docker(ctx context.Context, extraEnv []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if extraEnv != nil {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

// noSuch reports whether a docker error says the object is not there.
func noSuch(err error) bool { return strings.Contains(strings.ToLower(err.Error()), "no such") }

func (d dockerPostgres) Check(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return errors.New("docker is not on the PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := d.docker(ctx, nil, "version", "--format", "{{.Server.Version}}")
	return err
}

func (d dockerPostgres) Exists(ctx context.Context, container, volume string) (bool, error) {
	for _, args := range [][]string{
		{"container", "inspect", "--format", "{{.Id}}", container},
		{"volume", "inspect", "--format", "{{.Name}}", volume},
	} {
		_, err := d.docker(ctx, nil, args...)
		if err == nil {
			return true, nil
		}
		if !noSuch(err) {
			return false, fmt.Errorf("docker %s %s %s: %w", args[0], args[1], args[4], err)
		}
	}
	return false, nil
}

func (d dockerPostgres) Start(ctx context.Context, container, volume, password string) (string, error) {
	_, err := d.docker(ctx, nil, "container", "inspect", "--format", "{{.Id}}", container)
	switch {
	case err == nil:
		_, err := d.docker(ctx, nil, "start", container)
		if err := d.startAgain(ctx, container, err); err != nil {
			return "", d.stopAfter(container, fmt.Errorf("docker start %s: %w", container, err))
		}
	case noSuch(err):
		if _, err := d.docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", postgresImage); err != nil {
			fmt.Fprintf(d.stderr, "bobr up: pulling %s (first start only)\n", postgresImage)
			if err := d.pull(ctx); err != nil {
				return "", fmt.Errorf("docker pull %s: %w", postgresImage, err)
			}
		}
		// POSTGRES_PASSWORD with no value takes the value from docker's own environment, so the password
		// is not in the process list.
		_, err := d.docker(ctx, []string{"POSTGRES_PASSWORD=" + password}, "run", "-d", "--name", container,
			"-e", "POSTGRES_USER=bobr", "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_DB=bobr",
			"-v", volume+":/var/lib/postgresql/data", "-p", "127.0.0.1::5432", postgresImage)
		if err := d.startAgain(ctx, container, err); err != nil {
			return "", d.stopAfter(container, fmt.Errorf("docker run %s: %w", container, err))
		}
	default:
		return "", fmt.Errorf("docker container inspect %s: %w", container, err)
	}
	port, err := d.port(ctx, container)
	if err == nil {
		err = d.waitReady(ctx, container)
	}
	if err != nil {
		return "", d.stopAfter(container, err)
	}
	return fmt.Sprintf("postgres://bobr:%s@127.0.0.1:%s/bobr?sslmode=disable", password, port), nil
}

// startAgain runs docker start again while err, the error of the docker run or docker start before it, is a
// host port in use, up to upStartTries starts in all, and returns the last error. Docker publishes 5432 on
// the next port of its range at each start, and rootless Docker does not skip a port another process holds:
// that start fails, and the next takes the port after it. A docker run whose start failed has made the
// container.
func (d dockerPostgres) startAgain(ctx context.Context, container string, err error) error {
	for try := 2; err != nil && try <= upStartTries && ctx.Err() == nil &&
		strings.Contains(err.Error(), "address already in use"); try++ {
		_, err = d.docker(ctx, nil, "start", container)
	}
	return err
}

// pull runs docker pull postgresImage, with its progress on stderr, up to upPullTries times upPullPause
// apart: a registry fails a request now and then, as Docker Hub's token endpoint does with a 504. A failure
// that another try cannot fix, such as an image the registry does not have, a login it refuses or its rate
// limit, returns at once. The error is the last line docker printed on stderr.
func (d dockerPostgres) pull(ctx context.Context) error {
	out := &lockedWriter{w: d.stderr} // docker writes stdout and stderr from two goroutines
	for try := 1; ; try++ {
		var errOut bytes.Buffer
		cmd := exec.CommandContext(ctx, "docker", "pull", postgresImage)
		cmd.Stdout, cmd.Stderr = out, io.MultiWriter(out, &errOut)
		err := cmd.Run()
		if err == nil || ctx.Err() != nil {
			return err
		}
		if line := lastLine(errOut.String()); line != "" {
			err = errors.New(line)
		}
		if try == upPullTries || pullFailsForGood(errOut.String()) {
			return err
		}
		fmt.Fprintf(d.stderr, "bobr up: docker pull failed (%v); trying again in %s\n", err, upPullPause)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(upPullPause):
		}
	}
}

// pullFailsForGood reports whether docker pull's stderr says another try would fail the same way: the
// registry does not have the image, refuses the login or access, or rate-limits this machine.
func pullFailsForGood(stderr string) bool {
	s := strings.ToLower(stderr)
	for _, m := range []string{"manifest unknown", "not found", "unauthorized", "denied", "toomanyrequests"} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// lastLine is the last line of s that is not blank, trimmed.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// lockedWriter is a writer two goroutines can share.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// stopAfter stops the container after a start that failed, with a context of its own, and returns err: a
// docker start or docker run that failed or was cancelled can leave the container running, and bobr up
// leaves no container running that it does not use.
func (d dockerPostgres) stopAfter(container string, err error) error {
	sctx, cancel := context.WithTimeout(context.Background(), upStopWait)
	defer cancel()
	_ = d.Stop(sctx, container)
	return err
}

// port reads the port Docker published the container's 5432 on: the first line of docker port, 127.0.0.1:PORT.
func (d dockerPostgres) port(ctx context.Context, container string) (string, error) {
	out, err := d.docker(ctx, nil, "port", container, "5432/tcp")
	if err != nil {
		return "", fmt.Errorf("docker port %s: %w", container, err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	_, port, err := net.SplitHostPort(strings.TrimSpace(line))
	if err != nil || port == "" || port == "0" {
		return "", fmt.Errorf("docker port %s printed %q, not 127.0.0.1:PORT", container, out)
	}
	return port, nil
}

// waitReady asks pg_isready inside the container every upPgPoll, for at most upPgWait.
func (d dockerPostgres) waitReady(ctx context.Context, container string) error {
	deadline := time.Now().Add(upPgWait)
	for {
		if _, err := d.docker(ctx, nil, "exec", container, "pg_isready", "-q", "-h", "127.0.0.1", "-U", "bobr", "-d", "bobr"); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Postgres in container %s did not answer within 60 seconds; docker logs %s shows why", container, container)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(upPgPoll):
		}
	}
}

func (d dockerPostgres) Stop(ctx context.Context, container string) error {
	if _, err := d.docker(ctx, nil, "stop", container); err != nil {
		return fmt.Errorf("docker stop %s: %w", container, err)
	}
	return nil
}
