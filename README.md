# cross-firm-mandate-check (Azimuth)

**An automated service at Firm A sends Firm B a proposal. What can B check before a person acts on it?**

Both firms are fictional. They take part in one trade compression cycle, and A's service proposes ending trades early. A uses a program called [intent-plane](https://github.com/hossainpazooki/intent-plane) as its gate: before A sends a proposal, the gate checks it against a policy that a person signed. The gate does not hold a message back, so A can still send one that was refused. B sees neither the policy nor A's code.

A *mandate* is a signed record for a set of policies. It names the key whose holder can stop the mandate. A *receipt* is A's signed statement that its gate approved one exact message, for B, under this mandate.

**After a successful check:** B checked A's signed receipt against the proposal, and obtained A's signed statement of the mandate's status. This does not establish that A's controls worked.

## Run it

With Go 1.26:

```bash
go run .
```

This builds both firms' programs and a real gate, plays nine cases on your machine, and compares every answer with the expected one. It exits with an error if one differs.

```text
...
3. The owner stops the mandate after the approval and before the proposal arrives
   ok  B, on a proposal before the stop -> PROCESS: a person may review it
   ok  B, on the proposal after it -> REFUSE: the mandate is stopped
   ok  A's gate, on a new proposal -> not approved (REVOKED: revoked:<the mandate>)
   ok  B, when a person takes up the first proposal -> REFUSE: the mandate is stopped
   ok  B, reading the first proposal's entry again -> FILED: the mandate was in force when A answered
...
5. The same proposal and receipt come twice
   ok  B, the first time -> PROCESS: a person may review it
   ok  B, the second time -> REFUSE: this approval was used before
...
7. A does not answer B's question
   ok  B -> HOLD: no answer from firm-a
...

9 cases, 21 answers, each as expected
```

`go run . -keep` leaves the folder with every file of the run.

| Case | What B answers to the proposal |
|---|---|
| 1. The proposal is on A's list and approved, and the mandate is in force | PROCESS: a person may review it |
| 2. A's policy does not allow it, and it is sent anyway | REFUSE: no receipt |
| 3. The owner stops the mandate after the approval and before the proposal arrives | REFUSE: the mandate is stopped |
| 4. The message is changed after the receipt was signed | REFUSE: the receipt is for another message |
| 5. The same proposal and receipt come twice | REFUSE: this approval was used before |
| 6. The message names another mandate than its receipt | REFUSE: the message names another mandate than the receipt |
| 7. A does not answer B's question | HOLD: no answer from firm-a |
| 8. One message is checked and another is to be approved | REFUSE: no receipt |
| 9. An old "in force" comes as the answer to a new question | REFUSE: the answer is to another question |

- **PROCESS** sends the proposal to a person at B for review. It does not accept the proposal.
- **HOLD** means that B could not finish its check: A did not answer, or A answered that it cannot tell the mandate's status, or B could not read or write a file it needs. A receipt that is not there is a REFUSE.
- **FILED**, in case 3, speaks of the proposal that B filed before the stop. It repeats the status that A gave then, and asks nobody.

A's list is [`policy/approved.json`](policy/approved.json): the cycle, the trades, and the recipients that A's scorer accepts. The file is not signed, and the signed policy does not name its contents. The gate still approves each message on its own.

## How B checks

B is given one thing by hand: the public key of the mandate's owner. With it B verifies the owner's signature on a *delegation*, which names two more keys for this mandate: one signs receipts, the other signs status answers. The page on [the statements](docs/statements.md) lists every member. `firm-b/` is a Go module of its own, and its `go.mod` requires no other.

1. A's service fixes the bytes of the message and gives their digest to A's gate. For each criterion of the policy, the gate asks A's scorer whether the message meets it. The scorer finds the message by its digest, refuses any other bytes, and reads the action, the cycle, the trade, and the recipient from the message itself. It takes a message in one of two exact forms and refuses one with anything more. If the gate approves, it records the approval with the digest.
2. A's signing program looks for that approval in the gate's log. It refuses to sign if the log is refuted, or unless the log marks every score of that approval as the scorer's own and not forced by a test setting. A's service sends B the message with the signed receipt.
3. B verifies the receipt's signature. It checks that the receipt is for B, for the delegation's mandate, and for the digest of these exact bytes, and that B has not filed this approval before. If the message names a mandate at its top level, it has to be the same one. A message need not name any.
4. B asks A whether the mandate is in force. The question holds B's name, the mandate, the message's digest, and 32 new random bytes. A's signed answer has to repeat all four.
5. If the answer says "in force", B files the message, the receipt, the delegation, the question, and the answer for review. There is one file for each approval, and it stays, so an approval is used once.
6. When the reviewer decides, B asks A again. If A's store shows a stop by then, the answer says so.

`firm-b receive` does steps 3 to 5, and `firm-b decide` does step 6. `firm-b read` checks a filed proposal again.

## What the demo does not show

- That A's gate wrote its log, or which service at A sent the message. Someone who can write to the log can make an approval that A's signing program accepts.
- That a stop stays. It is a file in A's own store. Someone who can write to the store can take it away, and A then signs "in force" again.
- That only the owner can stop a mandate. Another key that A trusts can revoke its policies, and A then answers "stopped".
- That A's policy is sound
- How the owner's key reached B, or what someone could do with a stolen or withdrawn key of A's
- When A decided, or how old a receipt may be. B does not use the time on the receipt. It shows the reviewer the time that A gave for its status answer. Nothing compares the mandate's dates of validity with the date.
- A stop that comes after A's last answer, or while A reads a mandate of several policies one after another
- A second proposal for the same trade, a trade that changed in the meantime, or the rest of the cycle
- Who may accept a proposal, and who looks after one on HOLD
- Conformance with the Common Domain Model (CDM). Case 1 also plays a message shaped like a CDM step. Nothing checks the step against CDM.

All keys are test keys.

## License

MIT. See [LICENSE](LICENSE). intent-plane, which this demo fetches, is under Apache 2.0.
