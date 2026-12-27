package flow

import (
	"errors"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/files"
	"agent-farm/internal/store"
)

// PatchProblem says in words what is wrong with a stored patch, or "" when err
// is not about the stored file.
func PatchProblem(err error) string {
	switch {
	case errors.Is(err, files.ErrMissing):
		return "The stored changes of this task are missing on the server's disk."
	case errors.Is(err, files.ErrChanged):
		return "The stored changes of this task no longer match the checksum the farm recorded, so they were not used."
	}
	return ""
}

// ReadPatch returns the task's cumulative patch after checking it against the
// checksum the farm recorded (and the owner approved). A task without changes
// reads as empty; a missing or altered file is an error that names the problem.
func (f *Flow) ReadPatch(task store.Task) ([]byte, error) {
	if task.PatchPath == nil {
		return nil, nil
	}
	b, err := f.Files.ReadVerified(*task.PatchPath, derefStr(task.PatchSHA256))
	if msg := PatchProblem(err); msg != "" {
		return nil, &Error{Code: dto.ErrWrongState, Msg: msg}
	}
	return b, err
}
