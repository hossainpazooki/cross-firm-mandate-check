package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hossainpazooki/intent-plane/plane"
)

// The ten cases as go run . plays them, and one with a wrong expectation:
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
	if len(cases) != 10 {
		t.Errorf("%d cases", len(cases))
	}
	theGateSaysWhatTheRulesWereGiven(t, dir, 1, 2, [2]string{"yes", "yes"})
	theGateSaysWhatTheRulesWereGiven(t, dir, 10, 1, [2]string{"no", "no"})

	out.Reset()
	wrong := scenario{title: "a wrong expectation", play: func(w *world) []step { return []step{{"B", noReceipt, w.approvedAndSent(w.proposal("T-412"))}} }}
	err := run(&out, dir, []scenario{wrong})
	if err == nil || !strings.Contains(out.String(), "DIFFERENT") || !strings.Contains(out.String(), processed) {
		t.Errorf("a different answer: %v\n%s", err, out.String())
	}
	for reason, broken := range map[string]scenario{
		"no such text":   {title: "a step that cannot be done", play: func(w *world) []step { w.change(w.proposal("T-412"), "no such text", ""); return []step{{}} }},
		"broke off":      {title: "a case that panics by itself", play: func(w *world) []step { var none map[string]int; none["x"] = 1; return []step{{}} }},
		"gave no answer": {title: "a case with no answer", play: func(w *world) []step { return nil }},
		"1: signed":      {title: "a receipt for a message that is sent anyway", play: func(w *world) []step { m := w.proposal("T-412"); w.approved(m); w.sentAnyway(m); return []step{{}} }},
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

// theGateSaysWhatTheRulesWereGiven reads the feed that the gate wrote in one case:
// what A's signing program goes by stands there, for each approval. onTheList is
// what the scorer said of that rule, at the declaration and before the approval.
func theGateSaysWhatTheRulesWereGiven(t *testing.T, dir string, number, approvals int, onTheList [2]string) {
	t.Helper()
	folder, err := filepath.Glob(filepath.Join(dir, fmt.Sprintf("case-%d-*", number)))
	if err != nil || len(folder) != 1 {
		t.Fatalf("the folders of case %d: %v, %v", number, folder, err)
	}
	root, err := os.ReadFile(filepath.Join(folder[0], "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	feed, err := os.ReadFile(filepath.Join(folder[0], "gate", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	trusted := sha256.Sum256(root)
	want := [][3]string{{"is-a-proposal", "yes", ""}, {"trade-on-the-list", onTheList[0], onTheList[1]}, {"for-an-approved-recipient", "yes", "yes"}}
	found := 0
	for line := range bytes.Lines(feed) {
		var e struct{ Type, Detail string }
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type != "BOUND" {
			continue
		}
		found++
		b, err := plane.ParseBinding(e.Detail)
		if err != nil || b.Version != 2 || b.TrustRoot != hex.EncodeToString(trusted[:]) || !slices.Equal(b.ScorerSaysGiven, want) {
			t.Errorf("case %d: %s\n%v; want version 2, the root %x and %v", number, e.Detail, err, trusted, want)
		}
	}
	if found != approvals {
		t.Errorf("%d approvals in the feed of case %d, want %d", found, number, approvals)
	}
}
