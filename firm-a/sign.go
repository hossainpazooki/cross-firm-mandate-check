package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/hossainpazooki/intent-plane/plane"
	"github.com/hossainpazooki/intent-plane/verifier"
)

// sign gives a receipt for a message that A's gate approved, and for no other.
func sign(flags *flag.FlagSet, args []string) error {
	file := flags.String("message", "", "the message")
	feed := flags.String("feed", "", "the gate's feed, events.jsonl")
	delegated := flags.String("delegation", "", "the owner's delegation")
	keyFile := flags.String("key", "", "the receipt key")
	receipts := flags.String("receipts", "", "folder of the receipts that were signed")
	out := flags.String("out", "", "file for the receipt")
	if err := parse(flags, args); err != nil {
		return err
	}
	message, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	facts, err := read(message)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(*feed)
	if err != nil {
		return err
	}
	k, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	d, err := ownDelegation(*delegated)
	if err != nil {
		return err
	}
	if !bytes.Equal(d.ReceiptKey, k.Public) {
		return errors.New("the owner delegated receipts to another key")
	}
	grant, err := grantFor(raw, keyFor(facts, message), digestOf(message), d.Record)
	if err != nil {
		return fmt.Errorf("not signed: %w", err)
	}

	// One receipt for each grant: a second request gets the first receipt.
	kept := filepath.Join(*receipts, grant+".json")
	if _, err := os.Stat(kept); errors.Is(err, fs.ErrNotExist) {
		envelope, err := k.seal(receiptType, receipt{1, name, facts.recipient, d.Record, digestOf(message), grant, now()})
		if err != nil {
			return err
		}
		sealed, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		if err := writeNew(kept, sealed); err != nil && !errors.Is(err, fs.ErrExist) { // another one was quicker
			return err
		}
	}
	sealed, err := os.ReadFile(kept)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, sealed, 0o600); err != nil {
		return err
	}
	fmt.Println("signed")
	return nil
}

// grantFor finds the one approval of a message in a feed that verifies: it was
// made for this key and these bytes, under this mandate, and scored by A's own
// scorer. It answers with the approval's id.
func grantFor(feed []byte, key, digest, record string) (string, error) {
	report := verifier.Verify(feed)
	if report.Overall == verifier.Refuted || len(report.Feed) > 0 {
		return "", errors.New("the feed does not verify")
	} // another decision may still be on its way, and have no hash yet
	var events []event
	grant := ""
	for line := range bytes.Lines(feed) {
		var e event
		if err := json.Unmarshal(line, &e); err != nil {
			continue // a last line that is still being written: the verifier refuses any other
		}
		events = append(events, e)
		if e.text("type") == "ACHIEVED" && e.text("idempotency_key") == key {
			grant = e.text("intent_id")
		}
	}
	if grant == "" {
		return "", errors.New("the gate approved no such message")
	}
	if !slices.ContainsFunc(report.Intents, func(f verifier.Finding) bool { return f.Scope == grant && f.Verdict == verifier.Verified }) {
		return "", errors.New("the approval does not verify")
	}
	var bound plane.Binding
	scored := false
	for _, e := range events {
		if e.text("intent_id") != grant {
			continue
		}
		switch e.text("type") {
		case "SCORED", "RECHECK":
			if e.text("scorer_id") != "live" {
				return "", errors.New("the approval was not scored by A's scorer")
			}
			scored = true
		case "BOUND":
			var err error
			if bound, err = plane.ParseBinding(e.text("detail")); err != nil {
				return "", err
			}
		}
	}
	if !scored {
		return "", errors.New("the approval was not scored")
	}
	if bound.ActionDigest != digest || bound.UnitRecord != record {
		return "", errors.New("the approval names no message, another one or another mandate")
	}
	return grant, nil
}

// event is one line of the feed, read by its members' exact names as the
// verifier reads them. A struct would take "Scorer_ID" for "scorer_id" too.
type event map[string]any

func (e event) text(member string) string {
	s, _ := e[member].(string)
	return s
}

func ownDelegation(file string) (delegation, error) {
	var envelope plane.Envelope
	var d delegation
	if err := readJSON(file, &envelope); err != nil {
		return d, err
	}
	payload, err := base64.StdEncoding.DecodeString(envelope.Payload)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(payload, &d)
}

// writeNew writes a file whole or not at all, and never over another one.
func writeNew(file string, raw []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(file), ".writing-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(raw)
	if err := errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Link(temp.Name(), file)
}
