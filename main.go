// Command cross-firm-mandate-check plays nine cases between two fictional firms
// against a real intent-plane gate, and says of each answer whether it was the
// expected one.
//
//	go run . [-keep]
//
// Everything runs on this machine, in a temporary folder that -keep leaves
// there. The exit is 0 only if every answer was as expected.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	keep := flag.Bool("keep", false, "leave the folder with every file of the run")
	flag.Parse()
	dir, err := os.MkdirTemp("", "cross-firm-")
	if err == nil {
		if err = build(filepath.Join(dir, "bin")); err == nil {
			err = run(os.Stdout, dir, cases)
		}
		if *keep {
			fmt.Println("the files of the run are in", dir)
		} else {
			os.RemoveAll(dir)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nRED:", err)
		os.Exit(1)
	}
}

// run plays the cases with the programs in dir/bin, each case in a world of its
// own: its own keys, policy, gate and register.
func run(out io.Writer, dir string, cases []scenario) error {
	answers, different := 0, 0
	for i, r := range cases {
		fmt.Fprintf(out, "%d. %s\n", i+1, r.title)
		steps, err := play(r, dir, i+1)
		if err != nil {
			return fmt.Errorf("case %d: %w", i+1, err)
		}
		if len(steps) == 0 {
			return fmt.Errorf("case %d gave no answer", i+1)
		}
		for _, s := range steps {
			answers++
			if s.seen == s.want {
				fmt.Fprintf(out, "   ok  %s -> %s\n", s.what, s.seen)
				continue
			}
			different++
			fmt.Fprintf(out, "   DIFFERENT  %s\n       expected  %s\n       seen      %s\n", s.what, s.want, s.seen)
		}
	}
	if different > 0 {
		return fmt.Errorf("%d of %d answers were not the expected ones", different, answers)
	}
	fmt.Fprintf(out, "\n%d cases, %d answers, each as expected\n", len(cases), answers)
	return nil
}
