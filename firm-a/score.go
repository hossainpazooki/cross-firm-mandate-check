package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// score answers A's gate: does this message meet this criterion? It reads the
// bytes that the declaration's digest names, and refuses any others.
func score(flags *flag.FlagSet, args []string) error {
	messages := flags.String("messages", "", "folder of the messages by their digest")
	approved := flags.String("approved", "", "the cycle, trades and recipients that were approved")
	if err := parse(flags, args); err != nil {
		return err
	}
	return serve("/ml/evaluate", func(body []byte) (any, error) { return scoreOf(*messages, *approved, body) })
}

// scoreOf answers one question. A rule that says PASS or FAIL here was given the
// message, and the answer says so. If the gate approves, it records that word, and
// sign goes by it.
func scoreOf(messages, approved string, body []byte) (map[string]string, error) {
	var q struct {
		Criterion    string `json:"criterion"`
		ActionDigest string `json:"action_digest"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		return nil, err
	}
	met, err := meets(messages, approved, q.Criterion, q.ActionDigest)
	switch {
	case err != nil: // no rule answered
		return map[string]string{"result": "UNEVALUABLE", "basis": err.Error()}, nil
	case met:
		return map[string]string{"result": "PASS", "action_given": "yes"}, nil
	}
	return map[string]string{"result": "FAIL", "action_given": "yes"}, nil
}

// meets gives a rule's answer on the message, or an error if no rule was asked.
func meets(messages, approved, criterion, digest string) (bool, error) {
	message, err := os.ReadFile(filepath.Join(messages, digest))
	if err != nil {
		return false, err
	}
	if digestOf(message) != digest {
		return false, errors.New("the stored bytes are not the ones that were declared")
	}
	f, err := read(message)
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(approved)
	if err != nil {
		return false, err
	}
	var list struct {
		Cycle      string   `json:"cycle"`
		Trades     []string `json:"trades"`
		Recipients []string `json:"recipients"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, err
	}
	switch criterion {
	case "is-a-proposal":
		return f.action == propose, nil
	case "trade-on-the-list":
		return f.cycle == list.Cycle && slices.Contains(list.Trades, f.trade), nil
	case "for-an-approved-recipient":
		return slices.Contains(list.Recipients, f.recipient), nil
	}
	return false, fmt.Errorf("no criterion %q", criterion)
}
