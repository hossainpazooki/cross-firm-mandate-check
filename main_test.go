package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// The nine cases as go run . plays them, and one with a wrong expectation:
// a run that cannot go red shows nothing.
func TestTheRunIsGreenAndCanGoRed(t *testing.T) {
	dir := t.TempDir()
	if err := build(filepath.Join(dir, "bin")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(&out, dir, cases); err != nil {
		t.Errorf("%v\n%s", err, out.String())
	}
	if len(cases) != 9 {
		t.Errorf("%d cases", len(cases))
	}

	out.Reset()
	wrong := scenario{"a wrong expectation", func(w *world) []step { return []step{{"B", noReceipt, w.approvedAndSent(w.proposal("T-412"))}} }}
	err := run(&out, dir, []scenario{wrong})
	if err == nil || !strings.Contains(out.String(), "DIFFERENT") || !strings.Contains(out.String(), processed) {
		t.Errorf("a different answer: %v\n%s", err, out.String())
	}
	for reason, broken := range map[string]scenario{
		"no such text":   {"a step that cannot be done", func(w *world) []step { w.change(w.proposal("T-412"), "no such text", ""); return []step{{}} }},
		"broke off":      {"a case that panics by itself", func(w *world) []step { var none map[string]int; none["x"] = 1; return []step{{}} }},
		"gave no answer": {"a case with no answer", func(w *world) []step { return nil }},
		"1: signed":      {"a receipt for a message that is sent anyway", func(w *world) []step { m := w.proposal("T-412"); w.approved(m); w.sentAnyway(m); return []step{{}} }},
	} {
		out.Reset()
		if err := run(&out, dir, []scenario{broken}); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: %v\n%s", broken.title, err, out.String())
		}
	}
	for answer, exit := range map[string]int{"REFUSE: no receipt": 0, "PROCESS: x": 1, "FILED: x": 1, "HOLD: x": 1, "firm-b: x": 2,
		"approved": 1, "not approved (x: y)": 0, "signed": 1, "not signed: x": 2, "open x: no such file": 1} {
		if fits(answer, exit) {
			t.Errorf("%q with exit %d is an answer", answer, exit)
		}
	}
}
