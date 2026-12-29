package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type signer struct {
	public  ed25519.PublicKey
	private ed25519.PrivateKey
}

func newSigner(t *testing.T) signer {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	ok(t, err)
	return signer{public, private}
}

func (s signer) seal(payloadType string, v any) []byte {
	payload, ok := v.([]byte)
	if !ok {
		payload, _ = json.Marshal(v)
	}
	signed := fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload)
	raw, _ := json.Marshal(map[string]any{"payloadType": payloadType, "payload": payload,
		"signatures": []any{map[string]any{"keyid": "x", "sig": ed25519.Sign(s.private, signed), "key_authority": "test"}}})
	return raw
}

const goodMessage = `{"action":"propose","mandate":"m/1","trade":"T-1"}`

// a is a Firm A that a test can change before B looks.
type a struct {
	t                       *testing.T
	owner, receipts, states signer
	message                 []byte
	delegated               delegation
	received                receipt
	delegation, receipt     []byte // sealed; made from the above where nil
	answer                  func(q question, w http.ResponseWriter)
	state                   statement
	asked                   atomic.Int32
	b                       firm
	dir                     string
}

func newA(t *testing.T) *a {
	f := &a{t: t, owner: newSigner(t), receipts: newSigner(t), states: newSigner(t), message: []byte(goodMessage), dir: t.TempDir()}
	record := strings.Repeat("22", 32)
	f.delegated = delegation{1, "m/1", record, "p", f.receipts.public, f.states.public}
	f.received = receipt{1, "firm-a", "firm-b", record, digestOf(f.message), "0123456789abcdef", "2026-12-29T00:00:00Z"}
	f.state = statement{Version: 1, State: "in force", AnsweredAt: "2026-12-29T00:00:01Z"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.asked.Add(1)
		var q question
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		if f.answer != nil {
			f.answer(q, w)
			return
		}
		s := f.state
		s.question = q
		w.Write(f.states.seal(statusType, s))
	}))
	t.Cleanup(server.Close)
	f.b = firm{owner: f.owner.public, register: filepath.Join(f.dir, "register"), ask: server.URL, wait: 5 * time.Second}
	ok(t, os.Mkdir(f.b.register, 0o755))
	return f
}

func (f *a) send() verdict {
	f.t.Helper()
	if f.delegation == nil {
		f.delegation = f.owner.seal(delegationType, f.delegated)
	}
	if f.receipt == nil {
		f.receipt = f.receipts.seal(receiptType, f.received)
	}
	for name, raw := range map[string][]byte{"message": f.message, "receipt": f.receipt, "delegation": f.delegation} {
		ok(f.t, os.WriteFile(filepath.Join(f.dir, name), raw, 0o600))
	}
	return f.again()
}

func (f *a) again() verdict {
	at := func(name string) string { return filepath.Join(f.dir, name) }
	return f.b.receive(at("message"), at("receipt"), at("delegation"))
}

func (f *a) entries() int {
	files, err := filepath.Glob(filepath.Join(f.b.register, "*.json"))
	ok(f.t, err)
	return len(files)
}

func TestReceiveTakesAGoodProposalOnce(t *testing.T) {
	f := newA(t)
	if v := f.send(); v.word != process || f.entries() != 1 {
		t.Fatalf("%v, %d entries", v, f.entries())
	}
	if v := f.again(); v.word != refuse || v.reason != "this approval was used before" || f.asked.Load() != 1 {
		t.Errorf("the second time: %v, A asked %d times", v, f.asked.Load())
	}
	// Signed again for the same approval, it is still the same approval.
	f.received.SignedAt, f.receipt = "2026-12-29T00:00:09Z", nil
	if v := f.send(); v.word != refuse || v.reason != "this approval was used before" {
		t.Errorf("another receipt for the approval: %v", v)
	}
	if v := f.b.read(f.received.Grant); v.word != filed || !strings.Contains(v.note, "2026-12-29T00:00:01Z") || !strings.Contains(v.note, "m/1") {
		t.Errorf("read: %v", v)
	}
	if v := f.b.decide(f.received.Grant); v.word != process {
		t.Errorf("decide while in force: %v", v)
	}
	f.state.State = "stopped"
	if v := f.b.decide(f.received.Grant); v.word != refuse || v.reason != "the mandate is stopped" {
		t.Errorf("decide after a stop: %v", v)
	}
	if v := f.b.read(f.received.Grant); v.word != filed {
		t.Errorf("read after a stop: %v", v)
	}
	f.state.AnsweredAt = "now\nFILED: yes"
	if v := f.b.decide(f.received.Grant); strings.Contains(v.note, "\n") {
		t.Errorf("A's text made a line of its own: %v", v)
	}
	f = newA(t)
	f.delegated.Mandate, f.message = "m/1\nFILED: yes", []byte("free text")
	f.received.Message = digestOf(f.message)
	f.send()
	if v := f.b.read(f.received.Grant); v.word != filed || strings.Contains(v.note, "\nFILED") {
		t.Errorf("the mandate's name made a line of its own: %v", v)
	}
}

// What comes with a proposal is held against the owner's key before A is asked.
func TestReceiveRefusesWithoutAsking(t *testing.T) {
	const (
		delegationFault = "the delegation is not the owner's"
		receiptFault    = "the receipt is not signed by the key that the owner named"
		mandateFault    = "the message names another mandate than the receipt"
	)
	sealed := func(v any) []byte { raw, _ := json.Marshal(v); return raw }
	naming := func(message string) func(f *a) {
		return func(f *a) { f.message = []byte(message); f.received.Message = digestOf(f.message) }
	}
	for name, c := range map[string]struct {
		change func(f *a)
		reason string
	}{
		"a delegation by another key":     {func(f *a) { f.delegation = f.receipts.seal(delegationType, f.delegated) }, delegationFault},
		"a delegation of another version": {func(f *a) { f.delegated.Version = 2 }, delegationFault},
		"a delegation with a member more": {func(f *a) {
			f.delegation = f.owner.seal(delegationType, []byte(`{"delegation_version":1,"until":"2020"}`))
		}, delegationFault},
		"something after the delegation":       {func(f *a) { f.delegation = append(f.owner.seal(delegationType, f.delegated), "{}"...) }, delegationFault},
		"something after its statement":        {func(f *a) { f.delegation = f.owner.seal(delegationType, append(sealed(f.delegated), "{}"...)) }, delegationFault},
		"an owner's statement of another kind": {func(f *a) { f.delegation = f.owner.seal(receiptType, f.delegated) }, delegationFault},
		"a delegation that is no envelope":     {func(f *a) { f.delegation = []byte("{") }, delegationFault},
		"a delegation of an empty key":         {func(f *a) { f.delegated.ReceiptKey = nil }, receiptFault},
		"a receipt by the status key":          {func(f *a) { f.receipt = f.states.seal(receiptType, f.received) }, receiptFault},
		"a receipt by the owner":               {func(f *a) { f.receipt = f.owner.seal(receiptType, f.received) }, receiptFault},
		"a receipt by nobody": {func(f *a) {
			f.receipt = []byte(`{"payloadType":"` + receiptType + `","payload":"e30=","signatures":[]}`)
		}, receiptFault},
		"a receipt of another version": {func(f *a) { f.received.Version = 2 }, receiptFault},
		"a receipt of another kind":    {func(f *a) { f.receipt = f.receipts.seal(statusType, f.received) }, receiptFault},
		"a receipt changed after signing": {func(f *a) {
			f.receipt = bytes.Replace(f.receipts.seal(receiptType, f.received), []byte(`"payload":"`), []byte(`"payload":"ICAg`), 1) // three spaces before it: still JSON
		}, receiptFault},
		"a receipt from another firm":                     {func(f *a) { f.received.From = "firm-c" }, "the receipt is from another firm"},
		"a receipt for another firm":                      {func(f *a) { f.received.To = "firm-c" }, "the receipt is for another firm"},
		"a receipt for another message":                   {func(f *a) { f.message = append(f.message, ' ') }, "the receipt is for another message"},
		"a receipt under another mandate":                 {func(f *a) { f.received.Record = strings.Repeat("33", 32) }, "the receipt is under another mandate than the delegation"},
		"a delegation and a receipt that name no mandate": {func(f *a) { f.delegated.Record, f.received.Record = "", "" }, "the delegation names no mandate"},
		"another mandate in the message":                  {naming(strings.Replace(goodMessage, "m/1", "m/2", 1)), mandateFault},
		"another mandate, in capitals":                    {naming(strings.Replace(goodMessage, `"trade"`, `"MANDATE":"m/2","trade"`, 1)), mandateFault},
		"another mandate, before the right one":           {naming(strings.Replace(goodMessage, `"mandate"`, `"mandate":"m/2","mandate"`, 1)), mandateFault},
		"a mandate that is no text":                       {naming(strings.Replace(goodMessage, `"m/1"`, `["m/1"]`, 1)), mandateFault},
		"a mandate in a message cut short":                {naming(goodMessage[:20]), mandateFault},
		"an approval that is a path":                      {func(f *a) { f.received.Grant = "../../entry" }, "the receipt names no approval"},
		"no approval":                                     {func(f *a) { f.received.Grant = "" }, "the receipt names no approval"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newA(t)
			c.change(f)
			if v := f.send(); v.word != refuse || v.reason != c.reason {
				t.Errorf("%v, want REFUSE: %s", v, c.reason)
			}
			if f.asked.Load() != 0 || f.entries() != 0 {
				t.Errorf("A was asked %d times, and %d entries were filed", f.asked.Load(), f.entries())
			}
		})
	}

	f := newA(t)
	f.send()
	ok(t, os.Remove(filepath.Join(f.dir, "receipt")))
	if v := f.again(); v.word != refuse || v.reason != "no receipt" {
		t.Errorf("no receipt: %v", v)
	}
}

func TestAMessageNeedNotNameAMandate(t *testing.T) {
	for _, message := range []string{`{"trade":"T-1"}`, `{"inner":{"mandate":"m/2"}}`, `[]`, `free text`} {
		f := newA(t)
		f.message, f.received.Message = []byte(message), digestOf([]byte(message))
		if v := f.send(); v.word != process {
			t.Errorf("%s: %v", message, v)
		}
	}
}

func TestWhatAnAnswerIsWorth(t *testing.T) {
	const (
		none     = "no answer from firm-a"
		signedBy = "the answer is not signed by the key that the owner named"
		stale    = "the answer is to another question"
		about    = "the answer is about another message or mandate"
		unclear  = "the answer does not say that the mandate is in force"
	)
	answer := func(change func(f *a, s *statement)) func(f *a) {
		return func(f *a) {
			f.answer = func(q question, w http.ResponseWriter) {
				s := f.state
				s.question = q
				change(f, &s)
				w.Write(f.states.seal(statusType, s))
			}
		}
	}
	raw := func(status int, body string) func(f *a) {
		return func(f *a) {
			f.answer = func(_ question, w http.ResponseWriter) { w.WriteHeader(status); w.Write([]byte(body)) }
		}
	}
	for name, c := range map[string]struct {
		change       func(f *a)
		word, reason string
	}{
		"stopped":          {func(f *a) { f.state.State = "stopped" }, refuse, "the mandate is stopped"},
		"another word":     {func(f *a) { f.state.State = "in Force" }, refuse, unclear},
		"no word":          {func(f *a) { f.state.State = "" }, refuse, unclear},
		"another version":  {func(f *a) { f.state.Version = 2 }, refuse, signedBy},
		"another question": {answer(func(_ *a, s *statement) { s.Question = strings.Repeat("0", 64) }), refuse, stale},
		"another message":  {answer(func(_ *a, s *statement) { s.Message = strings.Repeat("0", 64) }), refuse, about},
		"another mandate":  {answer(func(_ *a, s *statement) { s.Record = strings.Repeat("0", 64) }), refuse, about},
		"to another firm":  {answer(func(_ *a, s *statement) { s.To = "firm-c" }), refuse, about},
		"by the receipt key": {func(f *a) {
			f.answer = func(q question, w http.ResponseWriter) {
				s := f.state
				s.question = q
				w.Write(f.receipts.seal(statusType, s))
			}
		}, refuse, signedBy},
		"of another kind": {func(f *a) {
			f.answer = func(q question, w http.ResponseWriter) {
				s := f.state
				s.question = q
				w.Write(f.states.seal(receiptType, s))
			}
		}, refuse, signedBy},
		"an unsigned in force": {raw(200, `{"state":"in force"}`), refuse, signedBy},
		"a page":               {raw(200, "<html>"), hold, none},
		"nothing":              {raw(200, ""), hold, none},
		"an error":             {raw(503, "no answer"), hold, none},
		"an error in JSON":     {raw(404, `{"error":"no such page"}`), hold, none},
		"an answer too long": {func(f *a) {
			f.answer = func(q question, w http.ResponseWriter) {
				s := f.state
				s.question = q
				w.Write(append(append(f.states.seal(statusType, s), bytes.Repeat([]byte(" "), 1<<16)...), "{}"...))
			}
		}, hold, none},
		"nobody there": {func(f *a) { f.b.ask = "http://127.0.0.1:1" }, hold, none},
		"an answer elsewhere": {func(f *a) {
			moved := httptest.NewServer(http.RedirectHandler(f.b.ask, http.StatusTemporaryRedirect))
			f.t.Cleanup(moved.Close)
			f.b.ask = moved.URL
		}, hold, none},
		"too late": {func(f *a) {
			f.b.wait = 200 * time.Millisecond
			f.answer = func(q question, w http.ResponseWriter) {
				time.Sleep(time.Second)
				s := f.state
				s.question = q
				w.Write(f.states.seal(statusType, s))
			}
		}, hold, none},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newA(t)
			c.change(f)
			if v := f.send(); v.word != c.word || v.reason != c.reason {
				t.Errorf("%v, want %s: %s", v, c.word, c.reason)
			}
			if f.entries() != 0 {
				t.Error("it was filed")
			}
		})
	}
}

func TestEachQuestionIsNew(t *testing.T) {
	f, seen := newA(t), map[string]bool{}
	f.answer = func(q question, w http.ResponseWriter) {
		if len(q.Question) != 64 || seen[q.Question] {
			t.Errorf("question %q", q.Question)
		}
		seen[q.Question] = true
		w.WriteHeader(503)
	}
	f.send()
	f.again()
	if len(seen) != 2 {
		t.Errorf("%d questions", len(seen))
	}
}

// --- the register ---

func TestARegisterThatCannotBeReadHolds(t *testing.T) {
	f := newA(t)
	f.b.register = filepath.Join(f.dir, "gone")
	if v := f.send(); v.word != hold || v.reason != "the register cannot be read" || f.asked.Load() != 0 {
		t.Errorf("no folder: %v, A asked %d times", v, f.asked.Load())
	}
	ok(t, os.WriteFile(f.b.register, nil, 0o600))
	if v := f.again(); v.word != hold || v.reason != "the register cannot be read" {
		t.Errorf("a file in its place: %v", v)
	}
	// It goes away while A answers.
	ok(t, os.Remove(f.b.register))
	ok(t, os.Mkdir(f.b.register, 0o755))
	f.answer = func(q question, w http.ResponseWriter) {
		ok(t, os.Remove(f.b.register))
		s := f.state
		s.question = q
		w.Write(f.states.seal(statusType, s))
	}
	if v := f.again(); v.word != hold || v.reason != "the register cannot be written" {
		t.Errorf("gone before filing: %v", v)
	}
}

func TestTwoCopiesOfBFileOnce(t *testing.T) {
	f := newA(t)
	const copies = 8
	var ready sync.WaitGroup // every copy has asked before one of them files
	ready.Add(copies)
	f.answer = func(q question, w http.ResponseWriter) {
		ready.Done()
		ready.Wait()
		s := f.state
		s.question = q
		w.Write(f.states.seal(statusType, s))
	}
	f.delegation, f.receipt = f.owner.seal(delegationType, f.delegated), f.receipts.seal(receiptType, f.received)
	for name, raw := range map[string][]byte{"message": f.message, "receipt": f.receipt, "delegation": f.delegation} {
		ok(t, os.WriteFile(filepath.Join(f.dir, name), raw, 0o600))
	}
	words := make(chan verdict, copies)
	for range copies {
		go func() { words <- f.again() }()
	}
	count := map[string]int{}
	for range copies {
		count[(<-words).word]++
	}
	if count[process] != 1 || count[refuse] != copies-1 || f.entries() != 1 {
		t.Errorf("%v, %d entries", count, f.entries())
	}
}

// B stopped at each point of filing: what it finds when it starts again.
func TestAfterACrash(t *testing.T) {
	f := newA(t) // before the entry has its name
	ok(t, os.WriteFile(filepath.Join(f.b.register, ".filing-1"), []byte(`{"mess`), 0o600))
	if v := f.send(); v.word != process || f.entries() != 1 {
		t.Errorf("a half-written file left behind: %v, %d entries", v, f.entries())
	}
	// After it, and before anybody was told: the entry is there for the person.
	if v := f.again(); v.word != refuse || f.b.read(f.received.Grant).word != filed {
		t.Errorf("the proposal comes again: %v", v)
	}
}

func TestAnEntryIsCheckedAgain(t *testing.T) {
	f := newA(t)
	f.send()
	id := f.received.Grant
	file := f.b.path(id)
	raw, err := os.ReadFile(file)
	ok(t, err)
	put := func(e entry) {
		changed, err := json.Marshal(e)
		ok(t, err)
		ok(t, os.WriteFile(file, changed, 0o600))
	}
	answered := func(q question) []byte { s := f.state; s.question = q; return f.states.seal(statusType, s) }
	for name, change := range map[string]func(e *entry){
		"another message":  func(e *entry) { e.Message = []byte(`{"trade":"T-2"}`) },
		"another question": func(e *entry) { e.Asked.Question = strings.Repeat("0", 64) },
		"another answer":   func(e *entry) { s := f.state; s.question = e.Asked; e.Answer = f.receipts.seal(statusType, s) },
		// The next four are signed by A, and are answers to what was asked.
		"a question about another message": func(e *entry) { e.Asked.Message = strings.Repeat("0", 64); e.Answer = answered(e.Asked) },
		"a question about another mandate": func(e *entry) { e.Asked.Record = strings.Repeat("0", 64); e.Answer = answered(e.Asked) },
		"another firm's question":          func(e *entry) { e.Asked.To = "firm-c"; e.Answer = answered(e.Asked) },
		"a question without a number":      func(e *entry) { e.Asked.Question = ""; e.Answer = answered(e.Asked) },
		"a stop": func(e *entry) {
			s := f.state
			s.question, s.State = e.Asked, "stopped"
			e.Answer = f.states.seal(statusType, s)
		},
	} {
		var e entry
		ok(t, json.Unmarshal(raw, &e))
		change(&e)
		put(e)
		before := f.asked.Load()
		if v := f.b.read(id); v.word != refuse {
			t.Errorf("%s: read %v", name, v)
		}
		if v := f.b.decide(id); v.word != refuse || f.asked.Load() != before {
			t.Errorf("%s: decide %v, A asked %d times more", name, v, f.asked.Load()-before)
		}
	}
	for name, broken := range map[string][]byte{
		"half an entry": raw[:len(raw)/2], "something after it": append(bytes.Clone(raw), "{}"...), "a member more": bytes.Replace(raw, []byte("{"), []byte(`{"note":"",`), 1),
	} {
		ok(t, os.WriteFile(file, broken, 0o600))
		if v := f.b.read(id); v.word != hold {
			t.Errorf("%s: %v", name, v)
		}
	}
	other := "fedcba9876543210"
	ok(t, os.WriteFile(f.b.path(other), raw, 0o600))
	if v := f.b.read(other); v.word != refuse {
		t.Errorf("an entry under another approval's name: %v", v)
	}
	for _, id := range []string{"", "../register/" + id, strings.ToUpper(other)} {
		if v := f.b.read(id); v.word != refuse {
			t.Errorf("%q: %v", id, v)
		}
	}
	if v := f.b.read("0000000000000000"); v.word != hold {
		t.Errorf("no such entry: %v", v)
	}
}
