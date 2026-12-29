package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// What A sends (docs/statements.md), read by B's own code.
const (
	delegationType = "application/vnd.cross-firm-mandate-check.delegation+json"
	receiptType    = "application/vnd.cross-firm-mandate-check.receipt+json"
	statusType     = "application/vnd.cross-firm-mandate-check.status+json"
)

type delegation struct {
	Version    int    `json:"delegation_version"`
	Mandate    string `json:"mandate"`
	Record     string `json:"record"`
	Purpose    string `json:"purpose"`
	ReceiptKey []byte `json:"receipt_key"`
	StatusKey  []byte `json:"status_key"`
}

type receipt struct {
	Version  int    `json:"receipt_version"`
	From     string `json:"from"`
	To       string `json:"to"`
	Record   string `json:"record"`
	Message  string `json:"message"`
	Grant    string `json:"grant"`
	SignedAt string `json:"signed_at"`
}

type question struct {
	Question string `json:"question"`
	To       string `json:"to"`
	Record   string `json:"record"`
	Message  string `json:"message"`
}

type statement struct {
	Version int `json:"status_version"`
	question
	State      string `json:"state"`
	AnsweredAt string `json:"answered_at"`
}

// envelope holds a statement's bytes and the signatures over them.
type envelope struct {
	PayloadType string `json:"payloadType"`
	Payload     []byte `json:"payload"`
	Signatures  []struct {
		KeyID        string `json:"keyid"`
		Sig          []byte `json:"sig"`
		KeyAuthority string `json:"key_authority"`
	} `json:"signatures"`
}

// open gives an envelope's statement if key signed it as a statement of this
// type. The signature covers the type that B expects, whatever the envelope
// says, so a receipt cannot stand for a status.
func open(raw []byte, payloadType string, key ed25519.PublicKey, v any) error {
	var e envelope
	if err := strict(raw, &e); err != nil {
		return err
	}
	if len(key) != ed25519.PublicKeySize {
		return errors.New("no key for it")
	}
	signed := fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(e.Payload), e.Payload)
	for _, s := range e.Signatures {
		if ed25519.Verify(key, signed, s.Sig) {
			return strict(e.Payload, v)
		}
	}
	return errors.New("not signed by the key it has to be signed by")
}

// strict decodes one JSON object that has no member B does not know.
func strict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("something follows the statement")
	}
	return nil
}

func readOwner(file string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%s holds no public key", file)
	}
	return key, nil
}

// otherMandate says whether a message names a mandate that is not this one. A
// message need not name any: the receipt does. Every spelling of the member
// counts, and every repetition.
func otherMandate(message []byte, mandate string) bool {
	dec := json.NewDecoder(bytes.NewReader(message))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for dec.More() {
		member, err := dec.Token()
		if err != nil {
			return true
		}
		var value any
		if err := dec.Decode(&value); err != nil {
			return true
		}
		if name, _ := member.(string); strings.EqualFold(name, "mandate") && value != mandate {
			return true
		}
	}
	return false
}
