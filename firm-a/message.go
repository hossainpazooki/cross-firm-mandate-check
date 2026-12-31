package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/hossainpazooki/intent-plane/declarant"
)

const propose = "propose-early-termination"

// facts is what A's policy asks of a message. They are read from its bytes and
// never taken from the caller.
type facts struct{ action, cycle, trade, recipient string }

// A message is, byte for byte, one of these two texts with names in the places
// of the dots. So no two readers can take it differently. The policy is asked
// about the four facts alone, not about the mandate or the message id in it.
const (
	proposalForm = `{"action":"…","cycle":"…","mandate":"…","recipient":"…","trade":"…"}`

	// A step in the shape of CDM that ends one trade in a compression cycle: its
	// size is replaced by nothing. It claims no conformance with CDM.
	stepForm = `{"action":"New","messageInformation":{"messageId":{"@data":"…"},"sentTo":[{"@data":"…"}]},` +
		`"proposedEvent":{"instruction":[{"before":{"trade":{"tradeIdentifier":[{"assignedIdentifier":[{"identifier":{"@data":"…"}}]}]}},` +
		`"primitiveInstruction":{"quantityChange":{"change":[{"quantity":[{"value":0}]}],"direction":"Replace"}}}],` +
		`"intent":"Compression","packageInformation":{"listId":{"assignedIdentifier":[{"identifier":{"@data":"…"}}]}}}}`
)

var proposalRe, stepRe = form(proposalForm), form(stepForm)

func form(text string) *regexp.Regexp {
	return regexp.MustCompile(`\A` + strings.ReplaceAll(regexp.QuoteMeta(text), "…", `([A-Za-z0-9/-]+)`) + `\z`)
}

func read(message []byte) (facts, error) {
	if m := proposalRe.FindSubmatch(message); m != nil {
		return facts{string(m[1]), string(m[2]), string(m[5]), string(m[4])}, nil
	}
	if m := stepRe.FindSubmatch(message); m != nil {
		return facts{propose, string(m[4]), string(m[3]), string(m[2])}, nil
	}
	return facts{}, errors.New("the message is in neither of the forms that A's policy was written for")
}

func digestOf(message []byte) string {
	sum := sha256.Sum256(message)
	return hex.EncodeToString(sum[:])
}

// keyFor is a message's idempotency key. It is made of the message alone and
// ends in the digest of its bytes: declared again by this program, a message has
// the same key, and the gate approves a key once.
func keyFor(f facts, message []byte) string {
	return declarant.DeriveKey(scope, f.cycle, propose, message)
}
