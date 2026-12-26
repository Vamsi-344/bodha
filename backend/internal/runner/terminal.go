package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
)

// Terminal is a PTY attached to a fixed shell inside a managed sandbox.
type Terminal struct {
	File       *os.File
	cmd        *exec.Cmd
	done       chan struct{}
	once       sync.Once
	cleanupErr error
	closeErr   error
}

func (t *Terminal) Read(p []byte) (int, error)  { return t.File.Read(p) }
func (t *Terminal) Write(p []byte) (int, error) { return t.File.Write(p) }

// AcquireRunnerLock prevents independent runner processes from opening
// competing terminals for the same lab.
func (d *Docker) AcquireRunnerLock(ctx context.Context) (func(), error) {
	return lockRuntime(ctx, d.healthDir, "bodha-runner.lock")
}

// CloseOrphanTerminal stops terminal-user processes in one managed generation.
func (d *Docker) CloseOrphanTerminal(ctx context.Context, id string, generation int) error {
	n, err := name(id, generation)
	if err != nil {
		return err
	}
	managed, err := d.managedRunning(ctx, id, generation)
	if err != nil {
		return err
	}
	if !managed {
		return nil
	}
	_, err = d.run(ctx, "exec", "--user=10001:10001", n, "python", "-I", "-S", "-c", terminalCleanup)
	return err
}

// CloseOrphanTerminals is used at startup, after acquiring the singleton lock.
func (d *Docker) CloseOrphanTerminals(ctx context.Context) error {
	raw, err := d.run(ctx, "ps", "--filter", "label=bodha.managed=1", "--format", `{{.Names}} {{.Label "bodha.session"}} {{.Label "bodha.generation"}}`)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return errors.New("invalid managed resource labels")
		}
		generation, parseErr := strconv.Atoi(fields[2])
		want, identityErr := name(fields[1], generation)
		if parseErr != nil || identityErr != nil || want != fields[0] {
			return errors.New("invalid managed resource identity")
		}
		if err = d.CloseOrphanTerminal(ctx, fields[1], generation); err != nil {
			return err
		}
	}
	return nil
}

func (d *Docker) OpenTerminal(ctx context.Context, id string, generation int) (*Terminal, error) {
	n, err := name(id, generation)
	if err != nil {
		return nil, err
	}
	found, err := d.managedRunning(ctx, id, generation)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("managed lab not running")
	}
	d.termMu.Lock()
	defer d.termMu.Unlock()
	if d.terminalFailures[n] {
		return nil, errors.New("terminal cleanup requires lab destruction")
	}
	if previous := d.terminals[n]; previous != nil {
		if err := previous.Close(); err != nil {
			return nil, errors.New("previous terminal cleanup failed")
		}
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "-it", "--user=10001:10001", n, "/bin/sh")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + d.home, "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + d.socket}
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		return nil, err
	}
	terminal := &Terminal{File: file, cmd: cmd, done: make(chan struct{})}
	if d.terminals == nil {
		d.terminals = make(map[string]*Terminal)
	}
	d.terminals[n] = terminal
	go func() {
		_ = cmd.Wait()
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, terminal.cleanupErr = d.run(cleanup, "exec", "--user=10001:10001", n, "python", "-I", "-S", "-c", terminalCleanup)
		close(terminal.done)
		d.termMu.Lock()
		if terminal.cleanupErr != nil {
			if d.terminalFailures == nil {
				d.terminalFailures = make(map[string]bool)
			}
			d.terminalFailures[n] = true
		}
		if d.terminals[n] == terminal {
			delete(d.terminals, n)
		}
		d.termMu.Unlock()
	}()
	return terminal, nil
}
func (t *Terminal) Resize(rows, cols uint16) error {
	if rows < 1 || rows > 100 || cols < 1 || cols > 240 {
		return ErrInvalidTerminalSize
	}
	return pty.Setsize(t.File, &pty.Winsize{Rows: rows, Cols: cols})
}

var ErrInvalidTerminalSize = errors.New("invalid terminal size")

func (t *Terminal) Close() error {
	t.once.Do(func() {
		t.closeErr = t.File.Close()
		if t.cmd.Process != nil {
			_ = t.cmd.Process.Kill()
		}
		<-t.done
		t.closeErr = errors.Join(t.closeErr, t.cleanupErr)
	})
	return t.closeErr
}

// Only the terminal uses this UID. Kill all its processes, including shells that
// replace their environment, then fail closed if anything remains.
const terminalCleanup = `import os,signal,sys,time
for attempt in range(3):
 try: os.kill(-1,signal.SIGKILL)
 except ProcessLookupError: pass
 time.sleep(0.2)
 remaining=[]
 for pid in os.listdir('/proc'):
  if not pid.isdigit() or int(pid)==os.getpid(): continue
  try:
   status=open('/proc/'+pid+'/status').read().splitlines()
   uid=next(x for x in status if x.startswith('Uid:')).split()[1]
   state=next(x for x in status if x.startswith('State:')).split()[1]
   if uid==str(os.getuid()) and state!='Z': remaining.append(pid)
  except (OSError,StopIteration): pass
 if not remaining: sys.exit(0)
sys.exit(1)`
