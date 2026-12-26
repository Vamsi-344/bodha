package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
)

var ErrFileConflict = errors.New("workspace revision conflict")
var ErrFileUnavailable = errors.New("workspace file unavailable")
var revisionPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type WorkspaceFile struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Revision string `json:"revision"`
}
type fileReply struct {
	Content  string `json:"content"`
	Revision string `json:"revision"`
	Error    string `json:"error"`
}

// ReadFile reads the single approved workspace file without following links.
func (d *Docker) ReadFile(ctx context.Context, id string, generation int, path string) (WorkspaceFile, error) {
	if path != "solution.py" {
		return WorkspaceFile{}, ErrFileUnavailable
	}
	response, err := d.fileCommand(ctx, id, generation, struct {
		Action string `json:"action"`
	}{"read"})
	if err != nil {
		return WorkspaceFile{}, err
	}
	return WorkspaceFile{Path: path, Content: response.Content, Revision: response.Revision}, nil
}

// WriteFile checks the expected content revision before replacing the approved file.
func (d *Docker) WriteFile(ctx context.Context, id string, generation int, path, content, expected string) (WorkspaceFile, error) {
	if path != "solution.py" || len([]byte(content)) > 64<<10 || !revisionPattern.MatchString(expected) {
		return WorkspaceFile{}, ErrFileUnavailable
	}
	input := struct {
		Action   string `json:"action"`
		Content  string `json:"content"`
		Expected string `json:"expected"`
	}{"write", content, expected}
	response, err := d.fileCommand(ctx, id, generation, input)
	if err != nil {
		return WorkspaceFile{}, err
	}
	return WorkspaceFile{Path: path, Content: content, Revision: response.Revision}, nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("workspace output too large")
	}
	return b.Buffer.Write(p)
}
func (d *Docker) fileCommand(ctx context.Context, id string, generation int, input any) (fileReply, error) {
	var out fileReply
	d.workspaceMu.Lock()
	defer d.workspaceMu.Unlock()
	n, err := name(id, generation)
	if err != nil {
		return out, ErrFileUnavailable
	}
	managed, err := d.managedRunning(ctx, id, generation)
	if err != nil || !managed {
		return out, ErrFileUnavailable
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return out, ErrFileUnavailable
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "-i", n, "python", "-I", "-S", "-c", workspaceHelper)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + d.home, "XDG_RUNTIME_DIR=" + runtimeDir(), "DOCKER_HOST=unix://" + d.socket}
	cmd.Stdin = bytes.NewReader(payload)
	var stdout limitedBuffer
	stdout.limit = 512 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err = cmd.Run(); err != nil {
		return out, ErrFileUnavailable
	}
	if json.Unmarshal(stdout.Bytes(), &out) != nil {
		return out, ErrFileUnavailable
	}
	if out.Error == "conflict" {
		return out, ErrFileConflict
	}
	if out.Error != "" || !revisionPattern.MatchString(out.Revision) {
		return out, ErrFileUnavailable
	}
	return out, nil
}
func runtimeDir() string { return "/run/user/" + strconv.Itoa(os.Geteuid()) }

// This helper runs as the non-root learner inside the sandbox. A fixed path, dirfd,
// O_NOFOLLOW, regular-file checks and atomic replacement prevent path escape.
// shortcut: terminal writes do not honor the editor lock, so conflicting writes
// can race the last pre-rename check; keep browser writes disabled until resolved.
const workspaceHelper = `import hashlib,json,os,secrets,stat,sys
def fail(reason):
 print(json.dumps({'error':reason}));sys.exit(0)
try:
 req=json.load(sys.stdin)
 if req.get('action') not in ('read','write'): fail('invalid')
 d=os.open('/workspace',os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW)
 fd=os.open('solution.py',os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK,dir_fd=d)
 st=os.fstat(fd)
 if not stat.S_ISREG(st.st_mode) or st.st_nlink!=1 or st.st_size>65536: fail('invalid')
 data=b''
 while len(data)<=65536:
  part=os.read(fd,min(8192,65537-len(data)))
  if not part: break
  data+=part
 after=os.fstat(fd);os.close(fd)
 if len(data)>65536 or (st.st_ino,st.st_size,st.st_mtime_ns,st.st_ctime_ns)!=(after.st_ino,after.st_size,after.st_mtime_ns,after.st_ctime_ns): fail('conflict')
 rev=hashlib.sha256(data).hexdigest()
 if req['action']=='read': print(json.dumps({'content':data.decode('utf-8'),'revision':rev}));sys.exit(0)
 if req.get('expected')!=rev: fail('conflict')
 content=req.get('content','').encode('utf-8')
 if len(content)>65536: fail('invalid')
 temp='.bodha-'+secrets.token_hex(16)
 tmp=os.open(temp,os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW,0o600,dir_fd=d)
 try:
  with os.fdopen(tmp,'wb') as f: f.write(content);f.flush();os.fsync(f.fileno())
  cur=os.stat('solution.py',dir_fd=d,follow_symlinks=False)
  if not stat.S_ISREG(cur.st_mode) or cur.st_nlink!=1 or (cur.st_ino,cur.st_size,cur.st_mtime_ns,cur.st_ctime_ns)!=(after.st_ino,after.st_size,after.st_mtime_ns,after.st_ctime_ns): fail('conflict')
  os.replace(temp,'solution.py',src_dir_fd=d,dst_dir_fd=d)
 finally:
  try: os.unlink(temp,dir_fd=d)
  except FileNotFoundError: pass
 print(json.dumps({'revision':hashlib.sha256(content).hexdigest()}))
except (OSError,ValueError,UnicodeError,KeyError): fail('invalid')`
