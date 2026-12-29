// Command firm-b is Firm B's side: it checks a proposal from Firm A before a
// person at B looks at it. It has none of A's code, which its go.mod shows, and
// B is given one thing by hand: the public key of the mandate's owner at A.
//
//	firm-b receive -owner F -register DIR -ask URL [-wait D] -message F -receipt F -delegation F
//	firm-b decide  -owner F -register DIR -ask URL [-wait D] -entry ID
//	firm-b read    -owner F -register DIR -entry ID
//
// receive prints PROCESS, HOLD or REFUSE with the reason. PROCESS files the
// proposal in the register for a person; it accepts nothing. decide asks A once
// more about a filed proposal, when the person is ready. read checks a filed
// proposal again without asking anybody.
//
// Exit: 0 PROCESS or FILED, 1 REFUSE, 2 wrong usage, 3 HOLD.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

const (
	name   = "firm-b"
	sender = "firm-a" // whose proposals this owner's key stands for
)

func main() {
	if len(os.Args) < 2 {
		usage("one of receive, decide or read")
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	owner := flags.String("owner", "", "public key of the mandate's owner, in base64")
	register := flags.String("register", "", "folder of the filed proposals; it has to exist")
	need := []*string{owner, register}

	var ask, entry *string
	wait := new(time.Duration)
	asking := func() {
		ask = flags.String("ask", "", "address at which A answers")
		wait = flags.Duration("wait", 5*time.Second, "how long to wait for the answer; 0 is for ever")
		need = append(need, ask)
	}
	var run func(b firm) verdict
	switch os.Args[1] {
	case "receive":
		asking()
		message := flags.String("message", "", "the message that came")
		receipt := flags.String("receipt", "", "the receipt that came with it")
		delegation := flags.String("delegation", "", "the owner's delegation")
		need = append(need, message, receipt, delegation)
		run = func(b firm) verdict { return b.receive(*message, *receipt, *delegation) }
	case "decide":
		asking()
		entry = flags.String("entry", "", "id of the filed proposal")
		need = append(need, entry)
		run = func(b firm) verdict { return b.decide(*entry) }
	case "read":
		entry = flags.String("entry", "", "id of the filed proposal")
		need = append(need, entry)
		run = func(b firm) verdict { return b.read(*entry) }
	default:
		usage("one of receive, decide or read")
	}
	_ = flags.Parse(os.Args[2:]) // exits on an error
	for _, value := range need {
		if *value == "" || flags.NArg() > 0 {
			usage("see the head of main.go: a flag is missing, or there is a word too many")
		}
	}
	key, err := readOwner(*owner)
	if err != nil {
		usage(err.Error())
	}
	b := firm{owner: key, register: *register, wait: *wait}
	if ask != nil {
		b.ask = *ask
	}
	v := run(b)
	fmt.Println(v)
	switch v.word {
	case process, filed:
		os.Exit(0)
	case hold:
		os.Exit(3)
	}
	os.Exit(1)
}

func usage(why string) {
	fmt.Fprintln(os.Stderr, "firm-b:", why)
	os.Exit(2)
}
