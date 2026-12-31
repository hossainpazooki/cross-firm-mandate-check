package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hossainpazooki/intent-plane/declarant"
	"github.com/hossainpazooki/intent-plane/plane"
	"github.com/hossainpazooki/intent-plane/planetable/unitrecord"
)

// build makes the programs of the run: A's and B's from this repository, the
// gate and its control from the version of intent-plane in go.mod.
func build(bin string) error {
	const plane = "github.com/hossainpazooki/intent-plane/"
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"build", "-o", bin + "/", "./firm-a", plane + "planetable/control"},
		{"build", "-o", program(bin, "gate"), plane + "core/cmd/server"},
		{"build", "-C", "firm-b", "-o", program(bin, "firm-b"), "."},
	} {
		if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, out)
		}
	}
	return nil
}

func program(bin, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(bin, name)
}

// world is one case's two firms. A method that cannot do its part ends the case
// with failure, which play turns into an error.
type world struct {
	bin, dir string
	blind    string // see scenario
	policy   string // hash of the signed policy
	record   string // address of the unit record, which is the mandate
	gate     string
	ask      string // where B asks A
	status   string // where A answers
	messages int
	ends     []func()
}

type failure struct{ err error }

func play(r scenario, dir string, number int) (steps []step, err error) {
	own, err := os.MkdirTemp(dir, fmt.Sprintf("case-%d-", number))
	if err != nil {
		return nil, err
	}
	w := &world{bin: filepath.Join(dir, "bin"), dir: own, blind: r.blind}
	defer func() {
		for i := len(w.ends) - 1; i >= 0; i-- {
			w.ends[i]()
		}
		switch r := recover().(type) {
		case nil:
		case failure:
			err = r.err
		default:
			err = fmt.Errorf("the case broke off: %v", r)
		}
	}()
	w.setUp()
	return r.play(w), nil
}

func (w *world) must(err error) {
	if err != nil {
		panic(failure{err})
	}
}

func (w *world) atEnd(f func()) { w.ends = append(w.ends, f) }

func (w *world) path(name string) string { return filepath.Join(w.dir, name) }

// setUp gives A its keys, its signed policy, the mandate over it, its gate with
// its scorer, and the owner's delegation; and B the owner's public key and an
// empty register.
func (w *world) setUp() {
	for _, folder := range []string{"messages", "receipts", "sent", "register"} {
		w.must(os.MkdirAll(w.path(folder), 0o755))
	}
	keys := map[string]string{}
	for _, holder := range []string{"approver", "owner", "receipt", "status"} {
		w.control("keygen", "-key", w.path(holder+".key"))
		raw, err := os.ReadFile(w.path(holder + ".key"))
		w.must(err)
		var k struct{ KeyID, Public string }
		w.must(json.Unmarshal(raw, &k))
		if holder == "approver" || holder == "owner" {
			keys[k.KeyID] = k.Public
		}
		if holder == "owner" {
			w.must(os.WriteFile(w.path("owner.pub"), []byte(k.Public), 0o600)) // all that B is given by hand
			keys["owner"] = k.KeyID
		}
	}
	owner := keys["owner"]
	delete(keys, "owner")
	root, err := json.Marshal(map[string]any{"keys": keys})
	w.must(err)
	w.must(os.WriteFile(w.path("root.json"), root, 0o600))

	inStore := []string{"-root", w.path("root.json"), "-store", w.path("store")}
	w.control("attest", "-key", w.path("approver.key"), "-draft", "policy/policy.json", "-out", w.path("policy.env"))
	w.control(append([]string{"publish", "-env", w.path("policy.env")}, inStore...)...)
	policy, err := os.ReadFile("policy/policy.json")
	w.must(err)
	w.policy = plane.SpecHash(policy)
	said, err := os.ReadFile("policy/statement.json")
	w.must(err)
	draft, err := unitrecord.Draft("early-termination-proposals", 1, owner, []string{w.policy}, said)
	w.must(err)
	w.record = plane.SpecHash(draft)
	w.must(os.WriteFile(w.path("record.json"), draft, 0o600))
	w.control("attest-record", "-key", w.path("owner.key"), "-draft", w.path("record.json"), "-out", w.path("record.env"))
	w.control(append([]string{"publish-record", "-env", w.path("record.env")}, inStore...)...)

	scorer := w.serve(program(w.bin, "firm-a"), "score", "-messages", w.path("messages"), "-approved", "policy/approved.json")
	w.status = w.serve(program(w.bin, "firm-a"), append([]string{"status", "-key", w.path("status.key")}, inStore...)...)
	w.ask = w.status
	if w.blind != "" {
		scorer = w.ruleThatLooksAtNothing(scorer)
	}
	w.startGate(scorer)
	out, err := w.run("firm-a", append([]string{"delegate", "-key", w.path("owner.key"), "-unit", "early-termination-proposals", "-version", "1",
		"-receipt-key", w.path("receipt.key"), "-status-key", w.path("status.key"), "-purpose", "early termination proposals in trade compression cycles",
		"-out", w.path("sent/delegation.json")}, inStore...)...)
	if err != nil {
		w.must(errors.New(out))
	}
}

// run answers with the first line that a program prints.
func (w *world) run(name string, args ...string) (string, error) {
	out, err := exec.Command(program(w.bin, name), args...).CombinedOutput()
	line, _, _ := strings.Cut(string(out), "\n")
	if w.record != "" { // it is another one in each run
		line = strings.ReplaceAll(line, w.record, "<the mandate>")
	}
	return strings.TrimSpace(line), err
}

func (w *world) control(args ...string) {
	if out, err := w.run("control", args...); err != nil {
		w.must(fmt.Errorf("control %s: %s", args[0], out))
	}
}

// serve starts a program that prints the address it listens on.
func (w *world) serve(path string, args ...string) string {
	cmd := exec.Command(path, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	w.must(err)
	w.must(cmd.Start())
	w.atEnd(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	w.must(err)
	return strings.TrimSpace(address)
}

// startGate runs intent-plane's own server over A's store and scorer.
func (w *world) startGate(scorer string) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	w.must(err)
	address := free.Addr().String()
	free.Close()
	cmd := exec.Command(program(w.bin, "gate"))
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "INTENT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "INTENT_ADDR="+address, "INTENT_SCORER_URL="+scorer, "INTENT_DATA_DIR="+w.path("gate"),
		"INTENT_SPEC_DIR="+w.path("store"), "INTENT_TRUST_ROOT="+w.path("root.json"))
	said := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = said, said
	w.must(cmd.Start())
	w.atEnd(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	w.gate = "http://" + address
	for range 100 {
		if r, err := http.Get(w.gate + "/healthz"); err == nil {
			r.Body.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait() // from here on nobody writes to said
	w.must(fmt.Errorf("the gate did not start: %s", said))
}

// --- messages ---

func (w *world) message(file string) string {
	raw, err := os.ReadFile(file)
	w.must(err)
	return w.write(raw)
}

func (w *world) write(raw []byte) string {
	w.messages++
	file := w.path(fmt.Sprintf("sent/message-%d.json", w.messages))
	w.must(os.WriteFile(file, raw, 0o600))
	return file
}

func (w *world) bytes(file string) []byte {
	raw, err := os.ReadFile(file)
	w.must(err)
	return raw
}

// proposal is A's proposal to end one trade early.
func (w *world) proposal(trade string) string {
	file := w.message("messages/proposal.json")
	if trade != "T-412" {
		w.change(file, "T-412", trade)
	}
	return file
}

func (w *world) change(file, old, new string) {
	raw := w.bytes(file)
	if bytes.Count(raw, []byte(old)) != 1 {
		w.must(fmt.Errorf("%q does not stand once in %s", old, raw))
	}
	w.must(os.WriteFile(file, bytes.Replace(raw, []byte(old), []byte(new), 1), 0o600))
}

// --- what Firm A does ---

func (w *world) declare(message string) string {
	return w.answer("firm-a", "declare", "-message", message, "-messages", w.path("messages"), "-gate", w.gate, "-policy", w.policy)
}

func (w *world) sign(message string) string {
	return w.answer("firm-a", "sign", "-message", message, "-feed", w.path("gate/events.jsonl"), "-delegation", w.path("sent/delegation.json"),
		"-key", w.path("receipt.key"), "-receipts", w.path("receipts"), "-out", message+".receipt")
}

// approved has the gate approve a message and A sign its receipt.
func (w *world) approved(message string) {
	if out := w.declare(message); out != "approved" {
		w.must(errors.New(out))
	}
	if out := w.sign(message); out != "signed" {
		w.must(errors.New(out))
	}
}

func (w *world) approvedAndSent(message string) string {
	w.approved(message)
	return w.receive(message)
}

// sentAnyway sends a message that the gate refused. A's signing program is asked
// for a receipt first, and has to refuse as well.
func (w *world) sentAnyway(message string) string {
	if out := w.sign(message); out != unsigned {
		w.must(errors.New(out))
	}
	return w.receive(message)
}

// declareAs asks the gate to approve one message while its scorer is shown
// another. A's own program cannot do that, so this speaks to the gate itself.
func (w *world) declareAs(message, shown string) string {
	digest := plane.SpecHash(w.bytes(shown))
	key := declarant.DeriveKey("firm-a", "C17", "propose-early-termination", w.bytes(message))
	client := declarant.Client{BaseURL: w.gate}
	r, err := client.Declare(context.Background(), declarant.Request{EpisodeSeed: "swap", IdempotencyKey: key, ActionDigest: digest, IntentSpecHash: w.policy})
	w.must(err)
	return fmt.Sprint(r.HTTPStatus)
}

func (w *world) stop() {
	w.control("stop", "-key", w.path("owner.key"), "-root", w.path("root.json"), "-store", w.path("store"), "-unit", "early-termination-proposals", "-version", "1")
}

// ruleThatLooksAtNothing stands in front of A's scorer. It answers for the rule of
// one criterion, always PASS, and says that this rule was not given the message.
func (w *world) ruleThatLooksAtNothing(scorer string) string {
	front := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		asked, _ := io.ReadAll(r.Body)
		var q struct{ Criterion string }
		out.Header().Set("Content-Type", "application/json")
		if json.Unmarshal(asked, &q) == nil && q.Criterion == w.blind {
			_, _ = io.WriteString(out, `{"result":"PASS","action_given":"no"}`)
			return
		}
		if response, err := http.Post(scorer, "application/json", bytes.NewReader(asked)); err == nil {
			_, _ = io.Copy(out, response.Body)
			response.Body.Close()
		}
	}))
	w.atEnd(front.Close)
	return front.URL
}

// recorder stands between B and A. It passes the first question on, and then
// gives the first answer to every question.
func (w *world) recorder() string {
	var kept []byte
	between := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if kept == nil {
			if response, err := http.Post(w.status, "application/json", r.Body); err == nil {
				kept, _ = io.ReadAll(response.Body)
				response.Body.Close()
			}
		}
		_, _ = out.Write(kept)
	}))
	w.atEnd(between.Close)
	return between.URL
}

// --- what Firm B does ---

// answer runs a firm's program. Its exit has to say the same as its first word.
func (w *world) answer(name string, args ...string) string {
	out, err := w.run(name, args...)
	exit := 0
	if failed := (*exec.ExitError)(nil); errors.As(err, &failed) {
		exit = failed.ExitCode()
	}
	if !fits(out, exit) {
		w.must(fmt.Errorf("%s %s: %s, with exit %d", name, args[0], out, exit))
	}
	return out
}

func fits(answer string, exit int) bool {
	if end := strings.IndexAny(answer, ":("); end >= 0 {
		answer = answer[:end]
	}
	want, known := map[string]int{
		"approved": 0, "not approved": 1, "signed": 0, "not signed": 1,
		"PROCESS": 0, "FILED": 0, "REFUSE": 1, "HOLD": 3,
	}[strings.TrimSpace(answer)]
	return known && exit == want
}

func (w *world) receive(message string) string {
	return w.answer("firm-b", "receive", "-owner", w.path("owner.pub"), "-register", w.path("register"), "-ask", w.ask, "-wait", "2s",
		"-message", message, "-receipt", message+".receipt", "-delegation", w.path("sent/delegation.json"))
}

func (w *world) decide(message string) string {
	return w.answer("firm-b", "decide", "-owner", w.path("owner.pub"), "-register", w.path("register"), "-ask", w.ask, "-entry", w.entry(message))
}

func (w *world) read(message string) string {
	return w.answer("firm-b", "read", "-owner", w.path("owner.pub"), "-register", w.path("register"), "-entry", w.entry(message))
}

// entry finds a filed message's id, as a person at B would in the register.
func (w *world) entry(message string) string {
	files, err := filepath.Glob(w.path("register/*.json"))
	w.must(err)
	sent := []byte(base64.StdEncoding.EncodeToString(w.bytes(message)))
	for _, file := range files {
		if bytes.Contains(w.bytes(file), sent) {
			return strings.TrimSuffix(filepath.Base(file), ".json")
		}
	}
	w.must(fmt.Errorf("%s is not in the register", message))
	return ""
}
