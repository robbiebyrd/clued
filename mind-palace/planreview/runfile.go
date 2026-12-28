package planreview

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Run keeps the reviews that are in, as its result would print them, in a file
// of Options.RunDir, so that they outlast a command that is ended from
// outside. The file has the name of the run's digest, which the caller knows
// from the dry run, and never holds the prompt or the path of the repository.
//
// The folder is made with mode 0700 and the files with 0600. Windows does not
// enforce these modes: there the files are as private as the folder of the
// user's that they are in.

const (
	// runMargin is how long past its time limit a reviewer still counts as
	// running: the limit starts after the check whether the reviewer is
	// ready, and stopGrace comes after it.
	runMargin = time.Minute
	// maxRunAge is how long a file stays that nobody reads.
	maxRunAge = 24 * time.Hour
	// runLockWait is how long the lock of the folder is waited for. It is held
	// only for the time that a small file takes.
	runLockWait = 2 * time.Second
	// runLockName is the lock's file. It stays, since removing it would let
	// two processes hold two locks.
	runLockName = ".lock"
)

// ErrNoResults is the error of ReadRun when nothing is kept of the run.
var ErrNoResults = errors.New("no results are kept")

var (
	errNoRun = noResults("no results are kept of a run with this digest: the command that ran it printed them, " +
		"they were read already, or they are older than a day")
	errOtherPlan = noResults("the results kept under this digest are of another plan")
	errRunBusy   = errors.New("the results are in use by another command; try again")
	errRunFile   = errors.New("the file with the results of the run can not be read")
	errRunDigest = errors.New("the digest is not one that a dry run prints: sha256: and 64 hex digits")
)

// noResults is an ErrNoResults with a text of its own.
type noResults string

func (e noResults) Error() string        { return string(e) }
func (e noResults) Is(target error) bool { return target == ErrNoResults }

// runWarning is the Result.Warning of a run whose file could not be written.
const runWarning = "the reviews could not all be kept in a file during the run, so --results may lack them"

// Statuses of an Unfinished reviewer.
const (
	UnfinishedRunning = "running"
	// UnfinishedStopped is a reviewer whose limit has passed without a
	// result: the run was ended before it finished, and none will come.
	UnfinishedStopped = "stopped"
)

// Unfinished is a reviewer of a run that has no result.
type Unfinished struct {
	Reviewer string `json:"reviewer"`
	Model    string `json:"model,omitempty"`
	Status   string `json:"status"`
}

// Results is what is kept of a run: its result with the reviews that are in.
type Results struct {
	Result
	// Ended says that nothing more comes.
	Ended bool `json:"ended"`
	// Unfinished are the reviewers without a result; never nil.
	Unfinished []Unfinished `json:"unfinished"`
}

// runState is the content of the file.
type runState struct {
	Plan       string        `json:"plan"`
	Updated    string        `json:"updated"`
	Digest     string        `json:"digest"`
	Masked     []string      `json:"masked"`
	Repository bool          `json:"repository"`
	Unconfined bool          `json:"unconfined"`
	Started    time.Time     `json:"started"`
	Reviewers  []runReviewer `json:"reviewers"`
}

type runReviewer struct {
	Reviewer  string `json:"reviewer"`
	Model     string `json:"model,omitempty"`
	TimeoutMS int64  `json:"timeout_ms"`
	// Review is nil until the reviewer has finished.
	Review *Review `json:"review,omitempty"`
}

// runFile is the file of one run. A nil one keeps nothing.
type runFile struct {
	path string

	mu     sync.Mutex
	state  runState
	failed bool
}

// startRunFile makes the file of a run that is about to start, in place of
// one with the same digest. What fails is in warning, and no error: a review
// goes on without its file.
func startRunFile(dir string, res Result, reviewers []Reviewer, timeout time.Duration) *runFile {
	if dir == "" {
		return nil
	}
	f := &runFile{state: runState{
		Plan: res.Plan, Updated: res.Updated, Digest: res.Digest, Masked: res.Masked, Repository: res.Repository, Unconfined: res.Unconfined,
		Started: time.Now().UTC().Round(0), // without the monotonic clock, which the file can not hold
	}}
	for _, r := range reviewers {
		f.state.Reviewers = append(f.state.Reviewers,
			runReviewer{Reviewer: r.Name(), Model: r.Model(), TimeoutMS: TimeLimit(r.Name(), timeout).Milliseconds()})
	}
	path, err := runPath(dir, res.Digest)
	if err == nil {
		err = makeRunDir(dir)
	}
	if err == nil {
		f.path = path
		err = lockedRunDir(dir, func() error {
			sweepRuns(dir)
			return f.write()
		})
	}
	f.failed = err != nil
	return f
}

// set keeps the masked review of the reviewer at i.
func (f *runFile) set(i int, r Review) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Reviewers[i].Review = &r
	if f.path == "" {
		return
	}
	err := lockedRunDir(filepath.Dir(f.path), func() error {
		// A newer run with the same digest has the file now.
		if there, err := readRunFile(f.path); err == nil && there.Started.After(f.state.Started) {
			return nil
		}
		return f.write()
	})
	f.failed = f.failed || err != nil
}

// write replaces the file as a whole. The caller has the lock.
func (f *runFile) write() error {
	raw, err := json.Marshal(f.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".run-*.tmp") // mode 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), f.path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func (f *runFile) warning() string {
	if f == nil || !f.failed {
		return ""
	}
	return runWarning
}

// Discard removes the file of the run, once its result was printed. One that a
// newer run has started stays. A file that can not be removed goes after a
// day (sweepRuns).
func (r Result) Discard() {
	if r.file == nil || r.file.path == "" {
		return
	}
	_ = lockedRunDir(filepath.Dir(r.file.path), func() error {
		there, err := readRunFile(r.file.path)
		if err != nil || !there.Started.Equal(r.file.state.Started) {
			return err
		}
		return os.Remove(r.file.path)
	})
}

// ReadRun returns what dir has of the run of the plan with this digest, or
// ErrNoResults. It contacts nobody. The caller calls Discard once it has
// printed the results of a run that has Ended. No error text holds a path or
// the digest.
func ReadRun(dir, plan, digest string) (Results, error) {
	path, err := runPath(dir, digest)
	if err != nil {
		return Results{}, err
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return Results{}, errNoRun
	}
	var state runState
	err = lockedRunDir(dir, func() error {
		sweepRuns(dir)
		var err error
		state, err = readRunFile(path)
		return err
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Results{}, errNoRun
	case errors.Is(err, errRunBusy):
		return Results{}, err
	case err != nil:
		return Results{}, errRunFile
	case state.Plan != plan:
		return Results{}, errOtherPlan
	}
	return state.results(path, time.Now()), nil
}

// results is what the state says at the time now.
func (s runState) results(path string, now time.Time) Results {
	out := Results{
		Result: Result{Plan: s.Plan, Updated: s.Updated, Digest: s.Digest, Masked: s.Masked, Repository: s.Repository, Unconfined: s.Unconfined,
			Reviews: []Review{}, file: &runFile{path: path, state: s}},
		Ended:      true,
		Unfinished: []Unfinished{},
	}
	for _, r := range s.Reviewers {
		if r.Review != nil {
			out.Reviews = append(out.Reviews, *r.Review)
			continue
		}
		status := UnfinishedStopped
		if limit := time.Duration(r.TimeoutMS) * time.Millisecond; now.Before(s.Started.Add(limit + runMargin)) {
			status, out.Ended = UnfinishedRunning, false
		}
		out.Unfinished = append(out.Unfinished, Unfinished{Reviewer: r.Reviewer, Model: r.Model, Status: status})
	}
	return out
}

func readRunFile(path string) (runState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return runState{}, err
	}
	var s runState
	err = json.Unmarshal(raw, &s)
	return s, err
}

// runPath is the file of the run with this digest. Only the hex digits of a
// digest that has exactly its form become a part of the path.
func runPath(dir, digest string) (string, error) {
	if !IsDigest(digest) {
		return "", errRunDigest
	}
	return filepath.Join(dir, strings.TrimPrefix(digest, "sha256:")+".json"), nil
}

// makeRunDir makes the folder, or closes one that is there to other users.
func makeRunDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return err
	case !info.IsDir():
		return errors.New("not a folder")
	case info.Mode().Perm()&0o077 != 0:
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// sweepRuns removes what is older than maxRunAge, the temporary file of a
// command that was killed included. The caller has the lock.
func sweepRuns(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() && e.Name() != runLockName && time.Since(info.ModTime()) > maxRunAge {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// lockedRunDir calls do while no other process and no other reviewer uses the
// folder. The system frees the lock of a process that ends.
func lockedRunDir(dir string, do func() error) error {
	for deadline := time.Now().Add(runLockWait); ; time.Sleep(5 * time.Millisecond) {
		release, held, err := tryRunLock(filepath.Join(dir, runLockName))
		if err != nil {
			return err
		}
		if !held {
			defer release()
			return do()
		}
		if time.Now().After(deadline) {
			return errRunBusy
		}
	}
}
