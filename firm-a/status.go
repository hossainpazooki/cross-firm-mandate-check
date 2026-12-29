package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"regexp"

	"github.com/hossainpazooki/intent-plane/plane"
)

var digestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// status answers B's question about a mandate, with a signature over the
// question itself. Where A cannot tell, it does not answer.
func status(flags *flag.FlagSet, args []string) error {
	store := flags.String("store", "", "A's store of signed policies")
	root := flags.String("root", "", "A's trusted keys")
	keyFile := flags.String("key", "", "the status key")
	if err := parse(flags, args); err != nil {
		return err
	}
	k, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	return serve("/status", func(body []byte) (any, error) { return answer(body, *store, *root, k) })
}

// answer opens the store for each question, since A's trusted keys can change:
// a stop by a key that was added yesterday counts.
func answer(body []byte, store, root string, k key) (any, error) {
	var q question
	if err := json.Unmarshal(body, &q); err != nil {
		return nil, err
	}
	if !digestRe.MatchString(q.Question) || !digestRe.MatchString(q.Message) {
		return nil, errors.New("the question names no message or has no number of its own")
	}
	policies, err := openStore(store, root)
	if err != nil {
		return nil, err
	}
	state, err := stateOf(policies, q.Record)
	if err != nil {
		return nil, err
	}
	return k.seal(statusType, statement{1, q, state, now()})
}

// stateOf says "stopped" if one policy of the mandate is stopped, and "in
// force" only if the mandate and each of its policies can be read and none is.
func stateOf(policies *plane.Store, record string) (string, error) {
	units, err := policies.Units()
	if err != nil {
		return "", err
	}
	for _, unit := range units {
		found, err := policies.Record(unit.Name, unit.Version)
		if err != nil || found.Address != record {
			continue
		}
		var unknown error
		for _, hash := range found.Payload.Specs {
			if _, _, stopped := policies.TombstoneOf(hash); stopped {
				return "stopped", nil
			}
			if _, err := policies.Resolve(hash, nil); err != nil { // a stop that cannot be read is one
				unknown = fmt.Errorf("policy %s: %w", hash, err)
			}
		}
		if unknown != nil {
			return "", unknown
		}
		return "in force", nil
	}
	return "", errors.New("no such mandate in the store")
}
