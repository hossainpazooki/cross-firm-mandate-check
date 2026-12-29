# The three statements and the question

What passes between the two firms besides the message itself. Firm A writes it with `firm-a/statements.go`, Firm B reads it with its own `firm-b/statements.go`; this page is what the two agree on.

## The envelope

Each statement is JSON inside a DSSE envelope, the form that intent-plane uses:

```
{"payloadType": "<type>", "payload": "<base64>", "signatures": [{"keyid": "...", "sig": "<base64>", "key_authority": "test"}]}
```

The signature is ed25519 over `DSSEv1 <length of type> <type> <length of payload> <payload>`, so it covers the type: a receipt cannot stand for a status. B looks for a signature, by the one key that has to have signed, over the type that it expects. It does not go by `payloadType`, `keyid` or `key_authority`. A member that B does not know, or anything after the statement, makes it no statement.

Types: `application/vnd.cross-firm-mandate-check.` followed by `delegation+json`, `receipt+json` or `status+json`.

## Delegation, signed with the owner's key

| Member | Meaning |
|---|---|
| `delegation_version` | 1 |
| `mandate` | name and version of the unit record, as `name/version` |
| `record` | the unit record's address: the SHA-256 of the record as it was signed, without its envelope |
| `purpose` | what the mandate is for, in the owner's words |
| `receipt_key`, `status_key` | the ed25519 public keys, in base64, that may sign the other two |

## Receipt, signed with the receipt key

| Member | Meaning |
|---|---|
| `receipt_version` | 1 |
| `from`, `to` | `firm-a` and the recipient that the message names |
| `record` | the mandate the approval was made under |
| `message` | the SHA-256 of the message's bytes |
| `grant` | the id of the approval in A's feed, 16 lowercase hex digits. B uses it as a name in its own register and looks nothing up at A with it |
| `signed_at` | the time by A's clock. B shows it to nobody and compares it with nothing |

## The question, and the status, signed with the status key

B sends the question, its first four members here, as a POST. The status repeats them.

| Member | Meaning |
|---|---|
| `question` | 32 random bytes in lowercase hex, new for each question |
| `to` | `firm-b`, who asks |
| `record` | the mandate |
| `message` | the SHA-256 of the message |
| `status_version` | 1 |
| `state` | `in force` or `stopped`, as A read it in its store for this answer. A stop after that does not show |
| `answered_at` | the time by A's clock. B shows it to the person |

Where A cannot tell the state, it answers with an error and no statement, and B holds the proposal.

## The register

One file for each approval, named after `grant`. It holds the message, the receipt, the delegation, the question and the answer, which is all that `firm-b read` needs, with the owner's public key, to check it again. B puts it in place in one step that fails if it is there. B never takes an approval out of the register.
