package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hossainpazooki/intent-plane/declarant"
)

// declare fixes a message's bytes where A's scorer finds them by their digest,
// and asks A's gate for an approval of exactly those bytes.
func declare(flags *flag.FlagSet, args []string) error {
	file := flags.String("message", "", "the message to send")
	messages := flags.String("messages", "", "folder of the messages by their digest")
	gate := flags.String("gate", "", "address of A's gate")
	policy := flags.String("policy", "", "hash of the signed policy")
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
	digest, key := digestOf(message), keyFor(facts, message)
	if err := writeNew(filepath.Join(*messages, digest), message); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	client := declarant.Client{BaseURL: *gate}
	result, err := client.Declare(context.Background(), declarant.Request{
		EpisodeSeed:      key + ":" + rand.Text(), // a new one for each try; the key stays
		IdempotencyKey:   key,
		ActionDigest:     digest,
		IntentSpecHash:   *policy,
		IdempotencyScope: scope,
	})
	if err != nil {
		return err
	}
	if result.FeedConsulted { // what the log says is no answer to this declaration
		return fmt.Errorf("not approved: the gate broke off, and its log says %s", result.Class)
	}
	if result.Class != declarant.Proceed {
		reason := ""
		if result.Terminal != nil {
			reason = ": " + result.Terminal.Reason
		}
		return fmt.Errorf("not approved (%s%s)", result.Class, reason)
	}
	fmt.Println("approved")
	return nil
}
