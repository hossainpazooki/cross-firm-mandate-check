package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"
)

const (
	process = "PROCESS" // a person may look at it
	hold    = "HOLD"    // B could not finish its check
	refuse  = "REFUSE"  // a check failed
	filed   = "FILED"   // read's answer: what is in the register still checks
)

type verdict struct{ word, reason, note string }

func (v verdict) String() string {
	s := v.word + ": " + v.reason
	if v.note != "" {
		s += "\n" + v.note
	}
	return s
}

// firm is B as it is set up: what it was given, and where it looks.
type firm struct {
	owner    ed25519.PublicKey
	register string
	ask      string
	wait     time.Duration
}

// proposal is a message with what came with it, as far as it was checked.
type proposal struct {
	message    []byte
	receipt    json.RawMessage
	delegation json.RawMessage

	mandate delegation
	grant   string
}

var (
	digestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	grantRe  = regexp.MustCompile(`^[0-9a-f]{16}$`) // it becomes a file's name
)

// receive checks a proposal that came, asks A about its mandate, and files it.
func (b firm) receive(message, receiptFile, delegationFile string) verdict {
	var p proposal
	var err error
	if p.receipt, err = os.ReadFile(receiptFile); errors.Is(err, fs.ErrNotExist) {
		return verdict{word: refuse, reason: "no receipt"}
	}
	if err == nil {
		p.message, err = os.ReadFile(message)
	}
	if err == nil {
		p.delegation, err = os.ReadFile(delegationFile)
	}
	if err != nil {
		return verdict{hold, "a file cannot be read", err.Error()}
	}
	if fault := b.check(&p); fault != "" {
		return verdict{word: refuse, reason: fault}
	}
	switch used, err := b.used(p.grant); {
	case err != nil:
		return verdict{hold, "the register cannot be read", err.Error()}
	case used:
		return verdict{word: refuse, reason: "this approval was used before"}
	}
	asked, answer, v := b.askAbout(p)
	if v.word != process {
		return v
	}
	switch err := b.file(p.grant, entry{p.message, p.receipt, p.delegation, asked, answer}); {
	case errors.Is(err, fs.ErrExist): // another copy of B was quicker
		return verdict{word: refuse, reason: "this approval was used before"}
	case err != nil:
		return verdict{hold, "the register cannot be written", err.Error()}
	}
	v.note = "entry " + p.grant + ", " + v.note
	return v
}

// decide asks A once more about a filed proposal: a stop since then shows.
func (b firm) decide(id string) verdict {
	p, v := b.filed(id)
	if v.word != filed {
		return v
	}
	_, _, v = b.askAbout(p)
	return v
}

// read checks a filed proposal again as it was when it was filed.
func (b firm) read(id string) verdict {
	_, v := b.filed(id)
	return v
}

func (b firm) filed(id string) (proposal, verdict) {
	if !grantRe.MatchString(id) {
		return proposal{}, verdict{word: refuse, reason: "that is no entry's id"}
	}
	e, err := b.entry(id)
	if err != nil {
		return proposal{}, verdict{hold, "the register cannot be read", err.Error()}
	}
	p := proposal{message: e.Message, receipt: e.Receipt, delegation: e.Delegation}
	if fault := b.check(&p); fault != "" || p.grant != id {
		return proposal{}, verdict{refuse, "the entry does not check", fault}
	}
	v := p.judge(e.Asked, e.Answer)
	if v.word == process {
		v.word, v.reason = filed, "the mandate was in force when A answered"
		v.note += fmt.Sprintf("\nmandate %q, for: %q\nmessage %s", p.mandate.Mandate, p.mandate.Purpose, strconv.QuoteToASCII(string(p.message)))
	}
	return p, v
}

// check holds a proposal to the owner's key and to itself. It answers with the
// first thing that is wrong, or with nothing.
func (b firm) check(p *proposal) string {
	d := &p.mandate
	if err := open(p.delegation, delegationType, b.owner, d); err != nil || d.Version != 1 {
		return "the delegation is not the owner's"
	}
	var r receipt
	if err := open(p.receipt, receiptType, d.ReceiptKey, &r); err != nil || r.Version != 1 {
		return "the receipt is not signed by the key that the owner named"
	}
	switch {
	case r.From != sender:
		return "the receipt is from another firm"
	case r.To != name:
		return "the receipt is for another firm"
	case r.Message != digestOf(p.message):
		return "the receipt is for another message"
	case !digestRe.MatchString(d.Record):
		return "the delegation names no mandate"
	case r.Record != d.Record:
		return "the receipt is under another mandate than the delegation"
	case otherMandate(p.message, d.Mandate):
		return "the message names another mandate than the receipt"
	case !grantRe.MatchString(r.Grant):
		return "the receipt names no approval"
	}
	p.grant = r.Grant
	return ""
}

// askAbout asks A whether the mandate is in force, with a number that was never
// used, and judges what comes back.
func (b firm) askAbout(p proposal) (question, json.RawMessage, verdict) {
	number := make([]byte, 32)
	rand.Read(number) // never fails: the program ends if it cannot
	asked := question{hex.EncodeToString(number), name, p.mandate.Record, digestOf(p.message)}
	body, _ := json.Marshal(asked) // four texts: it cannot fail
	client := http.Client{Timeout: b.wait, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // B asks where it was told to, and nowhere else
	}}
	response, err := client.Post(b.ask, "application/json", bytes.NewReader(body))
	if err != nil {
		return asked, nil, verdict{hold, "no answer from " + sender, err.Error()}
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(http.MaxBytesReader(nil, response.Body, 1<<16)) // more than that is an error
	if err != nil || response.StatusCode != http.StatusOK || !json.Valid(answer) {
		return asked, nil, verdict{hold, "no answer from " + sender, response.Status}
	}
	return asked, answer, p.judge(asked, answer)
}

// judge says what an answer is worth for the question that was asked.
func (p proposal) judge(asked question, answer json.RawMessage) verdict {
	var s statement
	if err := open(answer, statusType, p.mandate.StatusKey, &s); err != nil || s.Version != 1 {
		return verdict{word: refuse, reason: "the answer is not signed by the key that the owner named"}
	}
	at := fmt.Sprintf("answered at %q by A's clock", s.AnsweredAt)
	switch {
	case !digestRe.MatchString(asked.Question) || s.Question != asked.Question:
		return verdict{word: refuse, reason: "the answer is to another question"}
	case s.question != asked || asked.Record != p.mandate.Record || asked.Message != digestOf(p.message) || asked.To != name:
		return verdict{word: refuse, reason: "the answer is about another message or mandate"}
	case s.State == "stopped":
		return verdict{refuse, "the mandate is stopped", at}
	case s.State != "in force":
		return verdict{word: refuse, reason: "the answer does not say that the mandate is in force"}
	}
	return verdict{process, "a person may review it", at}
}

func digestOf(message []byte) string {
	sum := sha256.Sum256(message)
	return hex.EncodeToString(sum[:])
}
