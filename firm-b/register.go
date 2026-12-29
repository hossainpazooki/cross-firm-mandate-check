package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// entry is one filed proposal: all that is needed to check it again, and what a
// person has to look at. There is one for each approval, for good, so the
// register is also B's memory of what it took.
type entry struct {
	Message    []byte          `json:"message"`
	Receipt    json.RawMessage `json:"receipt"`
	Delegation json.RawMessage `json:"delegation"`
	Asked      question        `json:"asked"`
	Answer     json.RawMessage `json:"answer"`
}

func (b firm) path(grant string) string { return filepath.Join(b.register, grant+".json") }

// used says whether an approval has an entry. A register that is not there is
// an error and not an empty one: B would have forgotten what it took.
func (b firm) used(grant string) (bool, error) {
	info, err := os.Stat(b.register)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, errors.New("the register is no folder")
	}
	_, err = os.Lstat(b.path(grant))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// file puts an entry in the register in one step: it is there whole or not at
// all, and never in the place of another (fs.ErrExist).
func (b firm) file(grant string, e entry) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(b.register, ".filing-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(raw)
	if err := errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Link(temp.Name(), b.path(grant))
}

func (b firm) entry(grant string) (entry, error) {
	var e entry
	raw, err := os.ReadFile(b.path(grant))
	if err != nil {
		return e, err
	}
	return e, strict(raw, &e)
}
