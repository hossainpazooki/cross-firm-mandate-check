// Command firm-a is Firm A's side: it declares a message to A's own gate,
// scores it for that gate, signs what B is given, and answers B's question.
//
//	firm-a declare  -message F -messages DIR -gate URL -policy HASH
//	firm-a score    -messages DIR -approved F
//	firm-a delegate -key F -store DIR -root F -unit NAME -version N
//	                -receipt-key F -status-key F -purpose TEXT -out F
//	firm-a sign     -message F -feed F -delegation F -key F -receipts DIR -out F
//	firm-a status   -store DIR -root F -key F
//
// score and status listen on a free port of this machine and print its address.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
)

const (
	name  = "firm-a"
	scope = name // of every idempotency key
)

func main() {
	commands := map[string]func(*flag.FlagSet, []string) error{
		"declare": declare, "score": score, "delegate": delegate, "sign": sign, "status": status,
	}
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "firm-a: one of declare, score, delegate, sign or status")
		os.Exit(2)
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	if err := commands[os.Args[1]](flags, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// parse reads a command's flags. Each has to be given.
func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%q is no flag", flags.Arg(0))
	}
	var missing error
	flags.VisitAll(func(f *flag.Flag) {
		if f.Value.String() == "" {
			missing = fmt.Errorf("-%s is missing", f.Name)
		}
	})
	return missing
}

// serve answers POSTs of JSON on a free port until the program is stopped.
func serve(path string, answer func(body []byte) (any, error)) error {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		out, err := answer(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, "firm-a: no answer:", err)
			http.Error(w, "no answer", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Printf("http://%s%s\n", listener.Addr(), path)
	return http.Serve(listener, mux)
}
