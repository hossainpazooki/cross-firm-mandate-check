package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hossainpazooki/intent-plane/plane"
	"github.com/hossainpazooki/intent-plane/planetable/authority"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func shipped(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "messages", name))
	ok(t, err)
	return raw
}

func TestReadTakesTwoFormsAndNoOther(t *testing.T) {
	proposal, step := string(shipped(t, "proposal.json")), string(shipped(t, "cdm-shaped-step.json"))
	for name, c := range map[string]struct {
		message string
		want    facts
	}{
		"a proposal":         {proposal, facts{propose, "C17", "T-412", "firm-b"}},
		"a step":             {step, facts{propose, "C17", "T-420", "firm-b"}},
		"an acceptance":      {strings.Replace(proposal, "propose", "accept", 1), facts{"accept-early-termination", "C17", "T-412", "firm-b"}},
		"a step for another": {strings.NewReplacer("firm-b", "firm-c", "C17", "C18", "T-420", "T-9").Replace(step), facts{propose, "C18", "T-9", "firm-c"}},
	} {
		if got, err := read([]byte(c.message)); err != nil || got != c.want {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, c.want)
		}
	}

	trade, identifier := `"trade":"T-412"`, `{"identifier":{"@data":"T-420"}}`
	instruction := step[strings.Index(step, `{"before"`):strings.Index(step, `],"intent"`)]
	for name, message := range map[string]string{
		"empty": "", "a text": "T-412", "an empty object": "{}",
		"a line end":              proposal + "\n",
		"a space":                 strings.Replace(proposal, ",", ", ", 1),
		"a second message":        proposal + proposal,
		"a trade twice":           strings.Replace(proposal, trade, `"trade":"T-999",`+trade, 1),
		"an escaped letter":       strings.Replace(proposal, "T-412", `\u0054-412`, 1),
		"a quotation mark":        strings.Replace(proposal, "T-412", `T-412","trade":"T-999`, 1),
		"another order":           `{"trade":"T-412",` + strings.Replace(proposal[1:], ","+trade, "", 1),
		"a member more":           strings.Replace(proposal, trade, trade+`,"trade2":"T-999"`, 1),
		"no mandate":              strings.Replace(proposal, `"mandate":"early-termination-proposals/1",`, "", 1),
		"no trade":                strings.Replace(proposal, "T-412", "", 1),
		"two trades":              strings.Replace(proposal, `"T-412"`, `["T-412","T-999"]`, 1),
		"a step that happened":    strings.Replace(step, "proposedEvent", "businessEvent", 1),
		"a member more in a step": strings.Replace(step, `{"action"`, `{"account":[],"action"`, 1),
		"another change beside":   strings.Replace(step, `{"quantityChange"`, `{"partyChange":{},"quantityChange"`, 1),
		"another trade behind":    strings.Replace(step, identifier, identifier+","+strings.Replace(identifier, "T-420", "T-999", 1), 1),
		"two instructions":        strings.Replace(step, instruction, instruction+","+instruction, 1),
		"two recipients":          strings.Replace(step, `{"@data":"firm-b"}`, `{"@data":"firm-b"},{"@data":"firm-c"}`, 1),
		"a decrease":              strings.Replace(step, "Replace", "Decrease", 1),
		"not to nothing":          strings.Replace(step, `"value":0`, `"value":5`, 1),
		"another intent":          strings.Replace(step, "Compression", "Novation", 1),
		"a correction":            strings.Replace(step, `"New"`, `"Correct"`, 1),
	} {
		if message == proposal || message == step {
			t.Fatalf("%s: the fault was not planted", name)
		}
		if got, err := read([]byte(message)); err == nil {
			t.Errorf("%s: read as %+v, want an error", name, got)
		}
	}
	// A member that the scorer does not know, at each level of both forms.
	for _, message := range []string{proposal, step} {
		for i, c := range message {
			if c != '{' {
				continue
			}
			more := message[:i+1] + `"account":"X-1",` + message[i+1:]
			if got, err := read([]byte(more)); err == nil {
				t.Errorf("%s\nread as %+v, want an error", more, got)
			}
		}
	}
}

func TestMeetsReadsTheDeclaredBytes(t *testing.T) {
	dir := t.TempDir()
	approved := filepath.Join("..", "policy", "approved.json")
	message := shipped(t, "proposal.json")
	digest := digestOf(message)
	store := func(name string, raw []byte) { ok(t, os.WriteFile(filepath.Join(dir, name), raw, 0o600)) }
	store(digest, message)
	for _, criterion := range []string{"is-a-proposal", "trade-on-the-list", "for-an-approved-recipient"} {
		if met, err := meets(dir, approved, criterion, digest); !met || err != nil {
			t.Errorf("%s: %v, %v", criterion, met, err)
		}
	}
	change := func(old, new string) string {
		raw := bytes.Replace(message, []byte(old), []byte(new), 1)
		store(digestOf(raw), raw)
		return digestOf(raw)
	}
	for criterion, changed := range map[string]string{
		"is-a-proposal": change("propose", "accept"), "trade-on-the-list": change("T-412", "T-999"), "for-an-approved-recipient": change(`"firm-b"`, `"firm-c"`),
	} {
		if met, err := meets(dir, approved, criterion, changed); met || err != nil {
			t.Errorf("%s on a message that does not meet it: %v, %v", criterion, met, err)
		}
	}
	if met, err := meets(dir, approved, "trade-on-the-list", change("C17", "C18")); met || err != nil {
		t.Errorf("a listed trade in another cycle: %v, %v", met, err)
	}

	broken := filepath.Join(dir, "broken.json")
	store("broken.json", []byte("{"))
	other := strings.Repeat("0", 64)
	store(other, message) // the bytes under this name have another digest
	for name, c := range map[string][3]string{
		"another message's bytes": {approved, "is-a-proposal", other},
		"a message A never fixed": {approved, "is-a-proposal", strings.Repeat("1", 64)},
		"no digest":               {approved, "is-a-proposal", ""},
		"a path for a digest":     {approved, "is-a-proposal", "./" + digest},
		"another criterion":       {approved, "is-fine", digest},
		"no list":                 {filepath.Join(dir, "none"), "trade-on-the-list", digest},
		"a broken list":           {broken, "trade-on-the-list", digest},
	} {
		if met, err := meets(dir, c[0], c[1], c[2]); met || err == nil {
			t.Errorf("%s: %v, %v, want no answer", name, met, err)
		}
	}
}

// The scorer says that the rule was given the message where a rule answered, and
// nowhere else. If the gate approves, it records that word, and sign goes by it.
func TestTheScorerSaysWhatTheRuleWasGiven(t *testing.T) {
	dir := t.TempDir()
	approved := filepath.Join("..", "policy", "approved.json")
	store := func(raw []byte) string {
		ok(t, os.WriteFile(filepath.Join(dir, digestOf(raw)), raw, 0o600))
		return digestOf(raw)
	}
	good := store(shipped(t, "proposal.json"))
	off := store(bytes.Replace(shipped(t, "proposal.json"), []byte("T-412"), []byte("T-999"), 1))
	changed := strings.Repeat("0", 64)
	ok(t, os.WriteFile(filepath.Join(dir, changed), shipped(t, "proposal.json"), 0o600))
	for name, c := range map[string]struct{ criterion, digest, want string }{
		"a message that meets it":      {"trade-on-the-list", good, `{"action_given":"yes","result":"PASS"}`},
		"one that does not":            {"trade-on-the-list", off, `{"action_given":"yes","result":"FAIL"}`},
		"another criterion":            {"is-a-proposal", off, `{"action_given":"yes","result":"PASS"}`},
		"bytes that are not there":     {"trade-on-the-list", strings.Repeat("1", 64), `UNEVALUABLE`},
		"bytes that were not declared": {"trade-on-the-list", changed, `UNEVALUABLE`},
		"no such criterion":            {"is-fine", good, `UNEVALUABLE`},
	} {
		asked, _ := json.Marshal(map[string]string{"criterion": c.criterion, "action_digest": c.digest})
		said, err := scoreOf(dir, approved, asked)
		ok(t, err)
		text, err := json.Marshal(said)
		ok(t, err)
		if c.want == "UNEVALUABLE" {
			if !strings.Contains(string(text), `"result":"UNEVALUABLE"`) || strings.Contains(string(text), "given") {
				t.Errorf("%s: %s, want no word on what was given", name, text)
			}
		} else if string(text) != c.want {
			t.Errorf("%s: %s, want %s", name, text, c.want)
		}
	}
	if _, err := scoreOf(dir, approved, []byte("x")); err == nil {
		t.Error("a question that is no JSON gets an answer")
	}
}

// --- sign ---

type made struct{ typ, detail, scorer string }

// feedOf writes one decision after another as the gate does. One that ends in a
// score was cut short and carries no hash.
func feedOf(key, policy string, decisions ...[]made) []byte {
	var out bytes.Buffer
	seq := 0
	for n, events := range decisions {
		id := fmt.Sprintf("%016x", n)
		for i, e := range append([]made{{"DECLARED", id, ""}}, events...) {
			seq++
			record := map[string]any{"seq": seq, "intent_seq": i, "intent_id": id, "type": e.typ, "detail": e.detail}
			if e.scorer != "" {
				record["scorer_id"] = e.scorer
			}
			if e.typ == "ACHIEVED" {
				record["detail"], record["idempotency_key"], record["intent_spec_hash"] = id, key, policy
			}
			if i == len(events) && e.typ != "SCORED" {
				record["trajectory_hash"] = ""
			}
			line, _ := json.Marshal(record)
			out.Write(append(line, '\n'))
		}
	}
	return rehash(out.Bytes())
}

// rehash puts the right hash on each decision's last record that carries one.
func rehash(feed []byte) []byte {
	hashes, out := map[string][]string{}, &bytes.Buffer{}
	for line := range bytes.Lines(feed) {
		var r map[string]any
		_ = json.Unmarshal(line, &r)
		id := r["intent_id"].(string)
		hashes[id] = append(hashes[id], fmt.Sprint(r["intent_seq"]), r["type"].(string), r["detail"].(string))
		if _, carries := r["trajectory_hash"]; carries {
			h := sha256.New()
			for _, field := range hashes[id] {
				fmt.Fprintf(h, "%d:%s\n", len(field), field)
			}
			r["trajectory_hash"] = hex.EncodeToString(h.Sum(nil))
		}
		again, _ := json.Marshal(r)
		out.Write(append(again, '\n'))
	}
	return out.Bytes()
}

func TestGrantForTakesOnlyTheMessagesOwnApproval(t *testing.T) {
	message := shipped(t, "proposal.json")
	digest, key := digestOf(message), keyFor(facts{cycle: "C17"}, message)
	policy, record := strings.Repeat("11", 32), strings.Repeat("22", 32)
	version1 := func(record, digest string) string {
		return `{"binding_version":1,"intent_spec_hash":"` + policy + `","rule_artifact_hash":"","approving_keyid":"k","unit":"u","unit_version":1,"unit_record":"` +
			record + `","owner_keyid":"o","action_digest":"` + digest + `"}`
	}
	// boundTo is a record of version 2 with these entries: a criterion, and what the
	// scorer said at declaration and at dispatch.
	boundTo := func(entries string) func(record, digest string) made {
		return func(record, digest string) made {
			text := strings.Replace(version1(record, digest), `_version":1`, `_version":2`, 1)
			return made{"BOUND", strings.TrimSuffix(text, "}") + `,"trust_root":"` + strings.Repeat("44", 32) + `","scorer_says_given":[` + entries + `]}`, ""}
		}
	}
	bound := boundTo(`["a","yes",""]`)
	live, reserved, achieved := made{"SCORED", "a:PASS", "live"}, made{"IDEMPOTENCY_RESERVED", key, ""}, made{"ACHIEVED", "", ""}
	good := []made{live, reserved, bound(record, digest), achieved}
	refused := []made{live, {"FAILED", "a", ""}}
	cut := []made{live}

	for name, feed := range map[string][]byte{
		"alone":                                 feedOf(key, policy, good),
		"after a refusal":                       feedOf(key, policy, refused, good),
		"while another decision is being made":  feedOf(key, policy, good, cut),
		"with a last line that is half written": append(feedOf(key, policy, good), `{"seq":9,"in`...),
	} {
		if id, err := grantFor(feed, key, digest, record); err != nil || id == "" {
			t.Errorf("%s: %q, %v", name, id, err)
		}
	}
	forced := []made{{"SCORED", "a:PASS", "forced"}, reserved, boundTo(`["a","forced",""]`)(record, digest), achieved}
	unbound := []made{live, reserved, achieved}
	other := strings.Repeat("33", 32)
	lines := bytes.SplitAfterN(feedOf(key, policy, refused, good), []byte("\n"), 4) // the second one is the score of the refusal
	for name, c := range map[string]struct {
		feed []byte
		key  string
	}{
		"no approval":                                   {feedOf(key, policy, refused), key},
		"another message's approval":                    {feedOf(key, policy, good), keyFor(facts{cycle: "C17"}, []byte("x"))},
		"another cycle's approval":                      {feedOf(key, policy, good), keyFor(facts{cycle: "C18"}, message)},
		"no score at all":                               {feedOf(key, policy, []made{reserved, bound(record, digest), achieved}), key},
		"forced scores that also say live":              {bytes.ReplaceAll(feedOf(key, policy, forced), []byte(`"scorer_id":"forced"`), []byte(`"Scorer_ID":"live","scorer_id":"forced","SCORER_ID":"live"`)), key},
		"an approval that names no message":             {feedOf(key, policy, []made{live, reserved, bound(record, ""), achieved}), key},
		"an approval from before BOUND":                 {feedOf(key, policy, unbound), key},
		"an approval under another mandate":             {feedOf(key, policy, []made{live, reserved, bound(other, digest), achieved}), key},
		"a feed whose other decision was changed":       {bytes.Replace(feedOf(key, policy, refused, good), []byte(`"FAILED"`), []byte(`"REVOKED"`), 1), key},
		"a feed with a line cut out":                    {slices.Concat(lines[0], lines[2], lines[3]), key},
		"a feed with a line that cannot be read":        {append([]byte("{\n"), feedOf(key, policy, good)...), key},
		"an approval whose hash is missing":             {regexp.MustCompile(`,"trajectory_hash":"[0-9a-f]{64}"`).ReplaceAll(feedOf(key, policy, good), nil), key},
		"an approval in a form not known here":          {feedOf(key, policy, []made{live, reserved, {"BOUND", strings.Replace(bound(record, digest).detail, `_version":2`, `_version":3`, 1), ""}, achieved}), key},
		"an approval whose record is without a version": {feedOf(key, policy, []made{live, reserved, {"BOUND", strings.Replace(bound(record, digest).detail, `{"binding_version":2,`, `{`, 1), ""}, achieved}), key},
		"an empty feed":                                 {nil, key},
	} {
		if id, err := grantFor(c.feed, c.key, digest, record); err == nil {
			t.Errorf("%s: %q, want an error", name, id)
		}
	}
	// Scores that are not the scorer's own, or none, in the form of before version 2: in
	// version 2 the verifier refutes most of them already.
	for name, c := range map[string]struct {
		before []made
		want   string
	}{
		"scores that were forced":      {[]made{{"SCORED", "a:PASS", "forced"}}, "the approval was not scored by A's scorer"},
		"a last score that was forced": {[]made{live, {"RECHECK", "a:PASS", "forced"}}, "the approval was not scored by A's scorer"},
		"scores by nobody":             {[]made{{"SCORED", "a:PASS", ""}}, "the approval was not scored by A's scorer"},
	} {
		feed := feedOf(key, policy, append(c.before, reserved, made{"BOUND", version1(record, digest), ""}, achieved))
		if id, err := grantFor(feed, key, digest, record); err == nil || err.Error() != c.want {
			t.Errorf("%s: %q, %v; want %s", name, id, err, c.want)
		}
	}

	// approvedWith is what the gate writes for these entries: a score for each, a
	// second one where a word stands for the dispatch, and the record.
	approvedWith := func(entries ...[3]string) (all []made) {
		var again []made
		var texts []string
		for _, e := range entries {
			by := "live"
			if e[1] == "forced" {
				by = "forced"
			}
			all = append(all, made{"SCORED", e[0] + ":PASS", by})
			if e[2] != "" {
				again = append(again, made{"RECHECK", e[0] + ":PASS", by})
			}
			texts = append(texts, `["`+strings.Join(e[:], `","`)+`"]`)
		}
		return append(append(all, again...), reserved, boundTo(strings.Join(texts, ","))(record, digest), achieved)
	}
	// What A's scorer said of each rule, and what the program answers.
	const says, saysNot = "the scorer says that %q was not given the message", "the scorer does not say whether %q was given the message"
	for name, c := range map[string]struct {
		entries [][3]string
		want    string
	}{
		"every rule had it":                     {[][3]string{{"a", "yes", ""}, {"b", "yes", "yes"}, {"c", "yes", ""}}, ""},
		"no, in the first entry":                {[][3]string{{"a", "no", ""}, {"b", "yes", "yes"}, {"c", "yes", ""}}, fmt.Sprintf(says, "a")},
		"no, in the last entry":                 {[][3]string{{"a", "yes", ""}, {"b", "yes", "yes"}, {"c", "no", ""}}, fmt.Sprintf(says, "c")},
		"no, at dispatch":                       {[][3]string{{"a", "yes", ""}, {"b", "yes", "no"}, {"c", "yes", ""}}, fmt.Sprintf(says, "b")},
		"no, at declaration, and yes later":     {[][3]string{{"a", "yes", ""}, {"b", "no", "yes"}, {"c", "yes", ""}}, fmt.Sprintf(says, "b")},
		"no, at dispatch in the first entry":    {[][3]string{{"b", "yes", "no"}, {"a", "yes", ""}}, fmt.Sprintf(says, "b")},
		"unsaid, in the first entry":            {[][3]string{{"a", "unsaid", ""}, {"b", "yes", "yes"}}, fmt.Sprintf(saysNot, "a")},
		"unsaid, in the last entry":             {[][3]string{{"b", "yes", "yes"}, {"a", "unsaid", ""}}, fmt.Sprintf(saysNot, "a")},
		"unsaid, at dispatch":                   {[][3]string{{"a", "yes", ""}, {"b", "yes", "unsaid"}}, fmt.Sprintf(saysNot, "b")},
		"unsaid, at declaration, and yes later": {[][3]string{{"a", "yes", ""}, {"b", "unsaid", "yes"}}, fmt.Sprintf(saysNot, "b")},
		"forced":                                {[][3]string{{"a", "forced", "forced"}}, "the approval was not scored by A's scorer"},
	} {
		id, err := grantFor(feedOf(key, policy, approvedWith(c.entries...)), key, digest, record)
		if c.want == "" {
			if id == "" || err != nil {
				t.Errorf("%s: %q, %v", name, id, err)
			}
		} else if err == nil || err.Error() != c.want {
			t.Errorf("%s: %q, %v; want %s", name, id, err, c.want)
		}
	}
	// A gate from before version 2 did not record the word. It may stand beside a newer approval.
	old := []made{live, reserved, {"BOUND", version1(record, digest), ""}, achieved}
	if id, err := grantFor(feedOf(key, policy, old), key, digest, record); err == nil || !strings.Contains(err.Error(), "of version 1, which does not say") {
		t.Errorf("an approval of version 1: %q, %v", id, err)
	}
	// "Every word is yes" holds of no entry too, and of a word that is not there. No
	// record of the gate has either.
	for name, c := range map[string]struct {
		entries [][3]string
		want    string
	}{
		"no entry":               {nil, "names no rule"},
		"no word at declaration": {[][3]string{{"a", "yes", ""}, {"b", "", "yes"}}, fmt.Sprintf(saysNot, "b")},
		"a word not known here":  {[][3]string{{"a", "Yes", ""}}, fmt.Sprintf(saysNot, "a")},
		"forced":                 {[][3]string{{"a", "forced", ""}}, "not scored by A's scorer"},
	} {
		if err := everyRuleHadTheMessage(plane.Binding{Version: 2, ScorerSaysGiven: c.entries}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if id, err := grantFor(feedOf(key, policy, good), key, other, record); err == nil {
		t.Errorf("a digest that is not the approval's: %q", id)
	}
}

func TestSignGivesOneReceiptForEachApproval(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	message := shipped(t, "proposal.json")
	policy, record := strings.Repeat("11", 32), strings.Repeat("22", 32)
	key := keyFor(facts{cycle: "C17"}, message)
	feed := feedOf(key, policy, []made{{"SCORED", "a:PASS", "live"}, {"IDEMPOTENCY_RESERVED", key, ""},
		{"BOUND", `{"binding_version":2,"intent_spec_hash":"` + policy + `","rule_artifact_hash":"","approving_keyid":"k","unit":"u","unit_version":1,"unit_record":"` + record + `","owner_keyid":"o","action_digest":"` + digestOf(message) +
			`","trust_root":"` + strings.Repeat("44", 32) + `","scorer_says_given":[["a","yes",""]]}`, ""},
		{"ACHIEVED", "", ""}})
	for _, name := range []string{"owner.key", "receipt.key", "other.key"} {
		_, err := authority.Keygen(at(name))
		ok(t, err)
	}
	owner, err := readKey(at("owner.key"))
	ok(t, err)
	named, err := readKey(at("receipt.key"))
	ok(t, err)
	sealed, err := owner.seal(delegationType, delegation{1, "u/1", record, "p", named.Public, named.Public})
	ok(t, err)
	ok(t, writeJSON(at("delegation.json"), sealed))
	ok(t, os.WriteFile(at("message"), message, 0o600))
	ok(t, os.WriteFile(at("feed"), feed, 0o600))
	ok(t, os.Mkdir(at("receipts"), 0o755))
	request := func(key, out string) error {
		return sign(flag.NewFlagSet("sign", flag.ContinueOnError), []string{"-message", at("message"), "-feed", at("feed"), "-delegation", at("delegation.json"),
			"-key", at(key), "-receipts", at("receipts"), "-out", at(out)})
	}
	if err := request("other.key", "never"); err == nil {
		t.Error("a key that the owner did not name signed")
	}
	// Eight at the same time get one receipt.
	const copies = 8
	done := make(chan error, copies)
	for n := range copies {
		go func() { done <- request("receipt.key", fmt.Sprint("copy-", n)) }()
	}
	for range copies {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	first, err := os.ReadFile(at("copy-0"))
	ok(t, err)
	for n := range copies {
		if raw, err := os.ReadFile(at(fmt.Sprint("copy-", n))); err != nil || !bytes.Equal(raw, first) {
			t.Errorf("copy %d has another receipt: %v", n, err)
		}
	}
	// Another time by the clock would be another signature: mark the kept one.
	kept, err := filepath.Glob(at("receipts/*.json"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("receipts kept: %v, %v", kept, err)
	}
	marked := append(first, ' ')
	ok(t, os.WriteFile(kept[0], marked, 0o600))
	ok(t, request("receipt.key", "second"))
	second, err := os.ReadFile(at("second"))
	ok(t, err)
	if !bytes.Equal(second, marked) {
		t.Error("the second request was signed again")
	}
}

// --- status ---

func TestStateOf(t *testing.T) {
	dir := t.TempDir()
	owner, err := authority.Keygen(filepath.Join(dir, "owner.key"))
	ok(t, err)
	rootJSON, err := owner.TrustRootJSON()
	ok(t, err)
	root, err := plane.ParseTrustRoot(rootJSON)
	ok(t, err)

	// world is a mandate over two policies in a store of its own.
	world := func(name string) (folder string, store *plane.Store, record string, policies []string) {
		folder = filepath.Join(dir, name)
		store, err := plane.OpenStore(folder, root)
		ok(t, err)
		for _, class := range []string{"one", "two"} {
			payload, err := json.Marshal(plane.SpecPayload{SpecVersion: 1, ActionClass: class, Posture: plane.PostureEnforce, Unit: &plane.UnitRef{Name: "u", Version: 1},
				Criteria: []plane.CriterionSpec{{Name: "a", Threshold: 1, Volatility: "stable"}}})
			ok(t, err)
			env, _, err := owner.Attest(payload)
			ok(t, err)
			hash, err := store.Publish(env)
			ok(t, err)
			policies = append(policies, hash)
		}
		draft, err := json.Marshal(plane.UnitRecordPayload{RecordVersion: 1, Unit: "u", Version: 1, OwnerKeyID: owner.KeyID, Specs: policies, Statement: json.RawMessage(`{}`)})
		ok(t, err)
		env, err := owner.Sign(plane.UnitRecordPayloadType, draft)
		ok(t, err)
		record, err = store.PublishRecord(env)
		ok(t, err)
		return folder, store, record, policies
	}
	stop := func(store *plane.Store, hash string) {
		tomb, err := owner.RevocationTombstone(hash, "why")
		ok(t, err)
		_, err = store.Revoke(tomb)
		ok(t, err)
	}
	expect := func(name string, store *plane.Store, record, want string) {
		t.Helper()
		got, err := stateOf(store, record)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}
	const noAnswer = ""

	_, store, record, _ := world("fine")
	expect("in force", store, record, "in force")
	expect("another mandate", store, strings.Repeat("0", 64), noAnswer)

	_, store, record, policies := world("second-stopped")
	stop(store, policies[1])
	expect("the second policy stopped", store, record, "stopped")

	folder, store, record, policies := world("unreadable")
	ok(t, os.WriteFile(filepath.Join(folder, policies[0]+".revoked.json"), []byte("{"), 0o600))
	expect("a stop that cannot be read", store, record, noAnswer)
	stop(store, policies[1])
	expect("one that cannot be read and one that can", store, record, "stopped")

	// A verified stop is one, whatever its words are.
	_, store, record, policies = world("odd-words")
	tomb, err := owner.RevocationTombstone(policies[0], "unreadable-tombstone")
	ok(t, err)
	_, err = store.Revoke(tomb)
	ok(t, err)
	expect("a stop with intent-plane's own word for an unreadable one", store, record, "stopped")

	folder, store, record, policies = world("policy-gone")
	ok(t, os.Remove(filepath.Join(folder, policies[1]+".env.json")))
	expect("a policy that is gone", store, record, noAnswer)

	folder, store, record, _ = world("record-gone")
	ok(t, os.Remove(filepath.Join(folder, "unit.u.1.record.json")))
	expect("the mandate's record is gone", store, record, noAnswer)

	// A key that A trusts since today stops the mandate while the program runs.
	folder, _, record, policies = world("a-new-key")
	rootFile, asked := filepath.Join(dir, "root.json"), question{strings.Repeat("a", 64), "firm-b", record, strings.Repeat("b", 64)}
	ok(t, os.WriteFile(rootFile, rootJSON, 0o600))
	signs, err := readKey(filepath.Join(dir, "owner.key"))
	ok(t, err)
	ask := func(q question) string {
		body, err := json.Marshal(q)
		ok(t, err)
		sealed, err := answer(body, folder, rootFile, signs)
		if err != nil {
			return noAnswer
		}
		payload, err := base64.StdEncoding.DecodeString(sealed.(plane.Envelope).Payload)
		ok(t, err)
		var s statement
		ok(t, json.Unmarshal(payload, &s))
		if s.question != q {
			t.Errorf("asked %+v, answered %+v", q, s.question)
		}
		return s.State
	}
	if got := ask(asked); got != "in force" {
		t.Errorf("before the stop: %q", got)
	}
	second, err := authority.Keygen(filepath.Join(dir, "second.key"))
	ok(t, err)
	secondJSON, err := second.TrustRootJSON()
	ok(t, err)
	var both, more struct {
		Keys map[string]string `json:"keys"`
	}
	ok(t, json.Unmarshal(rootJSON, &both))
	ok(t, json.Unmarshal(secondJSON, &more))
	maps.Copy(both.Keys, more.Keys)
	ok(t, writeJSON(rootFile, both))
	wider, err := openStore(folder, rootFile)
	ok(t, err)
	tomb, err = second.RevocationTombstone(policies[1], "why")
	ok(t, err)
	_, err = wider.Revoke(tomb)
	ok(t, err)
	if got := ask(asked); got != "stopped" {
		t.Errorf("after a stop by a new key: %q", got)
	}
	for name, change := range map[string]func(q *question){
		"no number of its own": func(q *question) { q.Question = "" }, "no message": func(q *question) { q.Message = "x" }, "no mandate": func(q *question) { q.Record = "" },
	} {
		q := asked
		change(&q)
		if got := ask(q); got != noAnswer {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// --- declare and delegate ---

func TestDeclareAsksForExactlyTheseBytes(t *testing.T) {
	dir := t.TempDir()
	message := shipped(t, "proposal.json")
	file := filepath.Join(dir, "message")
	ok(t, os.WriteFile(file, message, 0o600))
	status, terminal, asked := 200, `{"terminal":"ACHIEVED","reason":""}`, 0
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet { // the client looks for the approval in the log
			id := strings.Split(r.URL.Path, "/")[3]
			fmt.Fprintf(w, `{"intent_id":%q,"events":[{"seq":1,"intent_seq":0,"intent_id":%q,"type":"ACHIEVED","detail":%q,"trajectory_hash":"x"}]}`, id, id, id)
			return
		}
		asked++
		var q struct {
			Key    string `json:"idempotency_key"`
			Digest string `json:"action_digest"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Digest != digestOf(message) || !strings.HasSuffix(q.Key, ":"+q.Digest) {
			t.Errorf("declared %+v, %v", q, err)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, q.Digest)); err != nil || !bytes.Equal(raw, message) {
			t.Errorf("the scorer does not find the message: %v", err)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, terminal)
	}))
	defer gate.Close()
	request := func() error {
		return declare(flag.NewFlagSet("declare", flag.ContinueOnError), []string{"-message", file, "-messages", dir, "-gate", gate.URL, "-policy", strings.Repeat("11", 32)})
	}
	ok(t, request())
	ok(t, request()) // the message is there already
	status = 500
	if err := request(); err == nil || !strings.Contains(err.Error(), "broke off") {
		t.Errorf("a gate that broke off: %v", err)
	}
	asked = 0
	ok(t, os.WriteFile(file, append(message, ' '), 0o600))
	if err := request(); err == nil || asked != 0 {
		t.Errorf("a message in neither form: %v, the gate was asked %d times", err, asked)
	}
}

func TestOnlyTheOwnerDelegates(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	owner, err := authority.Keygen(at("owner.key"))
	ok(t, err)
	_, err = authority.Keygen(at("other.key"))
	ok(t, err)
	root, err := owner.TrustRootJSON()
	ok(t, err)
	ok(t, os.WriteFile(at("root.json"), root, 0o600))
	store, err := openStore(at("store"), at("root.json"))
	ok(t, err)
	payload, err := json.Marshal(plane.SpecPayload{SpecVersion: 1, ActionClass: "one", Posture: plane.PostureEnforce, Unit: &plane.UnitRef{Name: "u", Version: 1},
		Criteria: []plane.CriterionSpec{{Name: "a", Threshold: 1, Volatility: "stable"}}})
	ok(t, err)
	env, _, err := owner.Attest(payload)
	ok(t, err)
	hash, err := store.Publish(env)
	ok(t, err)
	draft, err := json.Marshal(plane.UnitRecordPayload{RecordVersion: 1, Unit: "u", Version: 1, OwnerKeyID: owner.KeyID, Specs: []string{hash}, Statement: json.RawMessage(`{}`)})
	ok(t, err)
	env, err = owner.Sign(plane.UnitRecordPayloadType, draft)
	ok(t, err)
	record, err := store.PublishRecord(env)
	ok(t, err)
	request := func(key string) error {
		return delegate(flag.NewFlagSet("delegate", flag.ContinueOnError), []string{"-key", at(key), "-store", at("store"), "-root", at("root.json"), "-unit", "u", "-version", "1",
			"-receipt-key", at("other.key"), "-status-key", at("other.key"), "-purpose", "p", "-out", at("delegation.json")})
	}
	if err := request("other.key"); err == nil || !strings.Contains(err.Error(), "does not own") {
		t.Errorf("another key: %v", err)
	}
	ok(t, request("owner.key"))
	if d, err := ownDelegation(at("delegation.json")); err != nil || d.Record != record || d.Mandate != "u/1" {
		t.Errorf("%+v, %v", d, err)
	}
}
