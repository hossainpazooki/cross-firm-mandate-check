package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/hossainpazooki/intent-plane/plane"
)

// The three statements B is given (docs/statements.md), each in an envelope
// signed by its own key.
const (
	delegationType = "application/vnd.cross-firm-mandate-check.delegation+json"
	receiptType    = "application/vnd.cross-firm-mandate-check.receipt+json"
	statusType     = "application/vnd.cross-firm-mandate-check.status+json"
)

// delegation is the mandate's owner naming the two keys that speak for it.
type delegation struct {
	Version    int    `json:"delegation_version"`
	Mandate    string `json:"mandate"` // name/version
	Record     string `json:"record"`  // address of the unit record
	Purpose    string `json:"purpose"`
	ReceiptKey []byte `json:"receipt_key"`
	StatusKey  []byte `json:"status_key"`
}

// receipt says that A's gate approved one message under one mandate.
type receipt struct {
	Version  int    `json:"receipt_version"`
	From     string `json:"from"`
	To       string `json:"to"`
	Record   string `json:"record"`
	Message  string `json:"message"` // SHA-256 of its bytes
	Grant    string `json:"grant"`
	SignedAt string `json:"signed_at"`
}

// question is what B asks, and statement what A answers to it.
type question struct {
	Question string `json:"question"` // 64 hex digits, new each time
	To       string `json:"to"`       // who asks, and is answered
	Record   string `json:"record"`
	Message  string `json:"message"`
}

type statement struct {
	Version int `json:"status_version"`
	question
	State      string `json:"state"` // "in force" or "stopped"
	AnsweredAt string `json:"answered_at"`
}

// key is a key file of intent-plane's control.
type key struct {
	KeyID   string `json:"keyid"`
	Public  []byte `json:"public"`
	Private []byte `json:"private"`
}

func readKey(file string) (key, error) {
	var k key
	if err := readJSON(file, &k); err != nil {
		return key{}, err
	}
	if len(k.Public) != ed25519.PublicKeySize || len(k.Private) != ed25519.PrivateKeySize {
		return key{}, fmt.Errorf("%s holds no key", file)
	}
	return k, nil
}

func (k key) seal(payloadType string, v any) (plane.Envelope, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return plane.Envelope{}, err
	}
	return plane.Envelope{
		PayloadType: payloadType,
		Payload:     base64.StdEncoding.EncodeToString(payload),
		Signatures: []plane.Signature{{
			KeyID:        k.KeyID,
			Sig:          base64.StdEncoding.EncodeToString(ed25519.Sign(k.Private, plane.PAE(payloadType, payload))),
			KeyAuthority: plane.KeyAuthorityTest,
		}},
	}, nil
}

func readJSON(file string, v any) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func writeJSON(file string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(file, raw, 0o600)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func openStore(dir, root string) (*plane.Store, error) {
	raw, err := os.ReadFile(root)
	if err != nil {
		return nil, err
	}
	keys, err := plane.ParseTrustRoot(raw)
	if err != nil {
		return nil, err
	}
	return plane.OpenStore(dir, keys)
}

// delegate lets the owner of a mandate name the keys that sign for it.
func delegate(flags *flag.FlagSet, args []string) error {
	owner := flags.String("key", "", "the owner's key")
	store := flags.String("store", "", "A's store of signed policies")
	root := flags.String("root", "", "A's trusted keys")
	unit := flags.String("unit", "", "name of the mandate")
	version := flags.Int("version", 0, "its version")
	receiptKey := flags.String("receipt-key", "", "the key that will sign receipts")
	statusKey := flags.String("status-key", "", "the key that will answer B")
	purpose := flags.String("purpose", "", "what the mandate is for, in the owner's words")
	out := flags.String("out", "", "file for the delegation")
	if err := parse(flags, args); err != nil {
		return err
	}
	k, err := readKey(*owner)
	if err != nil {
		return err
	}
	r, err := readKey(*receiptKey)
	if err != nil {
		return err
	}
	s, err := readKey(*statusKey)
	if err != nil {
		return err
	}
	policies, err := openStore(*store, *root)
	if err != nil {
		return err
	}
	record, err := policies.Record(*unit, *version)
	if err != nil {
		return err
	}
	if record.Payload.OwnerKeyID != k.KeyID {
		return errors.New("this key does not own the mandate")
	}
	sealed, err := k.seal(delegationType, delegation{1, fmt.Sprintf("%s/%d", *unit, *version), record.Address, *purpose, r.Public, s.Public})
	if err != nil {
		return err
	}
	return writeJSON(*out, sealed)
}
