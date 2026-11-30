package engine

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/irgipaulius/cogs/pkg/jobs"
	"github.com/irgipaulius/cogs/pkg/release"
	"github.com/irgipaulius/dory/internal/settings"
)

// Supervisor builds CTranslate2 in the background and keeps the worker process up.
// GET /health must not wait for it.
type Supervisor struct {
	EngineDir string
	DBPath    string
	Settings  func() settings.Values

	mu      sync.Mutex
	status  Status
	wake    chan struct{}
	cmd     *exec.Cmd
	running string
	cancel  context.CancelFunc
}

// Start launches the ensure loop. Cancel stops it.
func (s *Supervisor) Start(ctx context.Context) {
	s.mu.Lock()
	s.status = Status{State: "building"}
	s.wake = make(chan struct{}, 1)
	ctx, s.cancel = context.WithCancel(ctx)
	s.mu.Unlock()
	go s.loop(ctx)
}

// Stop drains the worker process.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	cmd := s.cmd
	s.cmd = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	stop(cmd)
	sock := filepath.Join(s.EngineDir, "worker.sock")
	_ = os.Remove(sock)
}

// Reload asks the loop to look at settings again.
func (s *Supervisor) Reload() {
	s.mu.Lock()
	ch := s.wake
	s.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Status is safe to call from /health. It does no I/O and no network.
func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	out.Loaded = append([]string(nil), s.status.Loaded...)
	return out
}

// ModelVersion reads the VERSION file written next to a converted model.
func (s *Supervisor) ModelVersion(source, target string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(s.EngineDir, "models", source+"-"+target, "VERSION"))
	if err != nil {
		return "", false
	}
	v := strings.TrimSpace(string(b))
	return v, v != ""
}

// Translate forwards a batch to the worker socket.
func (s *Supervisor) Translate(ctx context.Context, items []Item) ([]Translation, error) {
	st := s.Status()
	if !st.ModelsReady {
		return nil, fmt.Errorf("engine %s", st.State)
	}
	c := &Client{Path: filepath.Join(s.EngineDir, "worker.sock")}
	return c.Translate(ctx, items)
}

func (s *Supervisor) loop(ctx context.Context) {
	for {
		err := s.ensure(ctx)
		jobs.Report("engine", err)
		s.mu.Lock()
		if err != nil {
			s.status.State = "error"
			s.status.ModelsReady = false
			s.status.LastError = err.Error()
			slog.Error("engine", "err", err.Error())
		}
		wake := s.wake
		s.mu.Unlock()
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *Supervisor) ensure(ctx context.Context) error {
	if err := os.MkdirAll(s.EngineDir, 0o750); err != nil {
		return err
	}
	cfg := settings.Defaults(true)
	if s.Settings != nil {
		cfg = s.Settings()
	}
	if err := writeEnabled(s.EngineDir, cfg); err != nil {
		return err
	}
	s.setBuilding()
	script := release.AppFile("scripts/engine.sh")
	cmd := exec.CommandContext(ctx, "sh", script, "--install")
	cmd.Env = append(os.Environ(), "DORY_ENGINE_DIR="+s.EngineDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 800 {
			tail = tail[len(tail)-800:]
		}
		return fmt.Errorf("engine install: %v: %s", err, strings.TrimSpace(tail))
	}
	if !anyModel(s.EngineDir, cfg) {
		s.mu.Lock()
		s.status.State = "building"
		s.status.ModelsReady = false
		s.status.LastError = ""
		s.mu.Unlock()
		return nil
	}
	if err := s.ensureWorker(ctx, cfg); err != nil {
		return err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	loaded, err := (&Client{Path: filepath.Join(s.EngineDir, "worker.sock")}).Ping(pingCtx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.status.State = "ready"
	s.status.ModelsReady = len(loaded) > 0
	s.status.LastError = ""
	s.status.Loaded = loaded
	s.mu.Unlock()
	if len(loaded) == 0 {
		return fmt.Errorf("worker has no models loaded")
	}
	return nil
}

func (s *Supervisor) setBuilding() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != "ready" {
		s.status.State = "building"
		s.status.ModelsReady = false
	}
}

func (s *Supervisor) ensureWorker(ctx context.Context, cfg settings.Values) error {
	threads := cfg.IntraThreads
	if threads < 1 {
		threads = 1
	}
	want := fmt.Sprintf("%d:%d", threads, cfg.Nice)
	s.mu.Lock()
	same := s.cmd != nil && s.running == want
	s.mu.Unlock()
	if same {
		return nil
	}
	s.mu.Lock()
	old := s.cmd
	s.cmd = nil
	s.mu.Unlock()
	stop(old)

	sock := filepath.Join(s.EngineDir, "worker.sock")
	_ = os.Remove(sock)
	bin := filepath.Join(s.EngineDir, "dory-engine")
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("dory-engine is not built")
	}
	args := []string{
		"-n", strconv.Itoa(cfg.Nice),
		bin,
		"--socket", sock,
		"--models", filepath.Join(s.EngineDir, "models"),
		"--threads", strconv.Itoa(threads),
	}
	cmd := exec.CommandContext(ctx, "nice", args...)
	cmd.Env = workerEnv(s.EngineDir, threads)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		cmd = exec.CommandContext(ctx, bin,
			"--socket", sock,
			"--models", filepath.Join(s.EngineDir, "models"),
			"--threads", strconv.Itoa(threads))
		cmd.Env = workerEnv(s.EngineDir, threads)
		detach(cmd)
		if err2 := cmd.Start(); err2 != nil {
			return err2
		}
	}
	s.mu.Lock()
	s.cmd = cmd
	s.running = want
	s.mu.Unlock()
	go func(proc *exec.Cmd) {
		_ = proc.Wait()
		s.mu.Lock()
		if s.cmd == proc {
			s.cmd = nil
			s.running = ""
		}
		s.mu.Unlock()
	}(cmd)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("worker socket did not appear")
}

func workerEnv(engineDir string, threads int) []string {
	thr := strconv.Itoa(threads)
	lib := strings.Join([]string{
		filepath.Join(engineDir, "ct2", "lib"),
		filepath.Join(engineDir, "ct2", "lib64"),
	}, string(os.PathListSeparator))
	if cur := os.Getenv("LD_LIBRARY_PATH"); cur != "" {
		lib = lib + string(os.PathListSeparator) + cur
	}
	return append(os.Environ(),
		"DORY_ENGINE_DIR="+engineDir,
		"OMP_NUM_THREADS="+thr,
		"OPENBLAS_NUM_THREADS="+thr,
		"GOTO_NUM_THREADS="+thr,
		"LD_LIBRARY_PATH="+lib,
	)
}

func writeEnabled(dir string, cfg settings.Values) error {
	var b strings.Builder
	for _, pair := range cfg.Pairs() {
		fmt.Fprintf(&b, "%s\t%s\n", pair[0], pair[1])
	}
	return os.WriteFile(filepath.Join(dir, "enabled.list"), []byte(b.String()), 0o644)
}

func anyModel(dir string, cfg settings.Values) bool {
	for _, pair := range cfg.Pairs() {
		if _, err := os.Stat(filepath.Join(dir, "models", pair[0]+"-"+pair[1], "model.bin")); err == nil {
			return true
		}
	}
	return false
}
