// Package benchrec writes benchmark run folders in the layout described in
// docs/PLAN.md section 5, so every run leaves the same record:
//
//	benchmarks/runs/<date>_<name>_<sha>/
//	  config.json  env.json  summary.json  raw/  plots/  NOTES.md
package benchrec

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Run is an open run folder.
type Run struct {
	Dir string
}

// Env describes where and on what code a run happened.
type Env struct {
	GitSHA     string            `json:"git_sha"`
	GitDirty   bool              `json:"git_dirty"`
	Host       string            `json:"host"`
	OS         string            `json:"os"`
	Arch       string            `json:"arch"`
	CPUModel   string            `json:"cpu_model"`
	NumCPU     int               `json:"num_cpu"`
	GoVersion  string            `json:"go_version"`
	StartedAt  string            `json:"started_at"`
	SlurmJobID string            `json:"slurm_job_id,omitempty"`
	SlurmNodes string            `json:"slurm_nodes,omitempty"`
	Extra      map[string]string `json:"extra,omitempty"`
}

// New creates benchmarks/runs/<date>_<name>_<sha> under root and writes
// config.json and env.json.
func New(root, name string, config any) (*Run, Env, error) {
	env := CaptureEnv()
	sha := env.GitSHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	if sha == "" {
		sha = "nogit"
	}
	dir := filepath.Join(root, fmt.Sprintf("%s_%s_%s", time.Now().Format("2006-01-02T1504"), name, sha))
	if err := os.MkdirAll(filepath.Join(dir, "raw"), 0o755); err != nil {
		return nil, env, err
	}
	r := &Run{Dir: dir}
	if err := r.WriteJSON("config.json", config); err != nil {
		return nil, env, err
	}
	if err := r.WriteJSON("env.json", env); err != nil {
		return nil, env, err
	}
	return r, env, nil
}

// WriteJSON writes v as indented JSON to a file in the run folder.
func (r *Run) WriteJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Dir, name), append(b, '\n'), 0o644)
}

// WriteText writes a text file in the run folder.
func (r *Run) WriteText(name, s string) error {
	return os.WriteFile(filepath.Join(r.Dir, name), []byte(s), 0o644)
}

// CaptureEnv collects the environment description.
func CaptureEnv() Env {
	host, _ := os.Hostname()
	e := Env{
		Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH, NumCPU: runtime.NumCPU(),
		GoVersion: runtime.Version(), StartedAt: time.Now().UTC().Format(time.RFC3339),
		SlurmJobID: os.Getenv("SLURM_JOB_ID"), SlurmNodes: os.Getenv("SLURM_JOB_NODELIST"),
		CPUModel: cpuModel(),
	}
	if out, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil {
		e.GitSHA = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "status", "--porcelain", "--untracked-files=no").Output(); err == nil {
		e.GitDirty = len(strings.TrimSpace(string(out))) > 0
	}
	if e.GitSHA == "" {
		e.GitSHA = os.Getenv("ASI_GIT_SHA")
	}
	if e.GitSHA == "" {
		// scripts/pace/sync.sh writes the synced commit here, since the
		// copy on PACE has no .git directory.
		if b, err := os.ReadFile("GIT_SHA"); err == nil {
			f := strings.Fields(string(b))
			if len(f) > 0 {
				e.GitSHA = f[0]
				e.GitDirty = len(f) > 1 && f[1] == "dirty"
			}
		}
	}
	return e
}

func cpuModel() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			return strings.TrimSpace(string(out))
		}
		return ""
	}
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
