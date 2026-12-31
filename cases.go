package main

import (
	"bytes"
	"net"
)

// step is one answer of a firm, and what it was expected to be.
type step struct{ what, want, seen string }

type scenario struct {
	title string
	play  func(w *world) []step
	blind string // a criterion whose rule at A answers PASS and looks at nothing
}

const (
	processed = "PROCESS: a person may review it"
	noReceipt = "REFUSE: no receipt"
	stopped   = "REFUSE: the mandate is stopped"
	unsigned  = "not signed: the gate approved no such message"
)

func denied(why string) string { return "not approved (" + why + ")" }

var cases = []scenario{
	{title: "The proposal is on A's list and approved, and the mandate is in force", play: func(w *world) []step {
		return []step{
			{"B, on A's own proposal", processed, w.approvedAndSent(w.proposal("T-412"))},
			{"B, on a step in the shape of CDM", processed, w.approvedAndSent(w.message("messages/cdm-shaped-step.json"))},
		}
	}},
	{title: "A's policy does not allow it, and it is sent anyway", play: func(w *world) []step {
		off := w.proposal("T-999")
		accept := w.write(bytes.Replace(w.bytes(w.proposal("T-412")), []byte("propose-early-termination"), []byte("accept-early-termination"), 1))
		return []step{
			{"A's gate, on a trade that is not on the list", denied("POLICY_DENIED: trade-on-the-list"), w.declare(off)},
			{"B, on that proposal", noReceipt, w.sentAnyway(off)},
			{"A's gate, on an acceptance instead of a proposal", denied("POLICY_DENIED: is-a-proposal"), w.declare(accept)},
			{"B, on that acceptance", noReceipt, w.sentAnyway(accept)},
		}
	}},
	{title: "The owner stops the mandate after the approval and before the proposal arrives", play: func(w *world) []step {
		early, late := w.proposal("T-412"), w.proposal("T-413")
		first := w.approvedAndSent(early)
		w.approved(late)
		w.stop()
		return []step{
			{"B, on a proposal before the stop", processed, first},
			{"B, on the proposal after it", stopped, w.receive(late)},
			{"A's gate, on a new proposal", denied("REVOKED: revoked:<the mandate>"), w.declare(w.proposal("T-420"))},
			{"B, when a person takes up the first proposal", stopped, w.decide(early)},
			{"B, reading the first proposal's entry again", "FILED: the mandate was in force when A answered", w.read(early)},
		}
	}},
	{title: "The message is changed after the receipt was signed", play: func(w *world) []step {
		m := w.proposal("T-412")
		w.approved(m)
		w.change(m, "T-412", "T-413")
		return []step{{"B", "REFUSE: the receipt is for another message", w.receive(m)}}
	}},
	{title: "The same proposal and receipt come twice", play: func(w *world) []step {
		m := w.proposal("T-412")
		return []step{
			{"B, the first time", processed, w.approvedAndSent(m)},
			{"B, the second time", "REFUSE: this approval was used before", w.receive(m)},
		}
	}},
	{title: "The message names another mandate than its receipt", play: func(w *world) []step {
		m := w.proposal("T-412")
		w.change(m, "early-termination-proposals/1", "novation-proposals/3")
		return []step{{"B", "REFUSE: the message names another mandate than the receipt", w.approvedAndSent(m)}}
	}},
	{title: "A does not answer B's question", play: func(w *world) []step {
		silent, err := net.Listen("tcp", "127.0.0.1:0") // takes the call and says nothing
		w.must(err)
		w.atEnd(func() { silent.Close() })
		w.ask = "http://" + silent.Addr().String()
		return []step{{"B", "HOLD: no answer from firm-a", w.approvedAndSent(w.proposal("T-412"))}}
	}},
	{title: "One message is checked and another is to be approved", play: func(w *world) []step {
		good, bad := w.proposal("T-412"), w.proposal("T-999")
		w.approved(good)
		answer := w.declareAs(bad, good)
		return []step{
			{"A's gate, on the good message's digest with the bad one's key", "400", answer},
			{"A's signing program, asked for a receipt for the bad one", unsigned, w.sign(bad)},
			{"B, on the bad one", noReceipt, w.receive(bad)},
		}
	}},
	{title: "An old \"in force\" comes as the answer to a new question", play: func(w *world) []step {
		early, late := w.proposal("T-412"), w.proposal("T-413")
		w.ask = w.recorder()
		first := w.approvedAndSent(early)
		w.approved(late)
		w.stop()
		return []step{
			{"B, while the mandate is in force", processed, first},
			{"B, after the stop, given the first answer again", "REFUSE: the answer is to another question", w.receive(late)},
		}
	}},
	{title: "A's scorer says that one rule answered without the message", blind: "trade-on-the-list", play: func(w *world) []step {
		m := w.proposal("T-412")
		return []step{
			{"A's gate, which refuses nothing for that", "approved", w.declare(m)},
			{"A's signing program", `not signed: the scorer says that "trade-on-the-list" was not given the message`, w.sign(m)},
			{"B, on the proposal sent anyway", noReceipt, w.receive(m)},
		}
	}},
}
