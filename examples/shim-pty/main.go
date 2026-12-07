//go:build librio_shim

// Command pty runs a program in a pseudo-terminal with a shim.Terminal as
// its screen, and prints the screen as plain text when it changes.
//
//	go run . [command [args...]]
//
// Bytes flow both ways: the program's output goes into the terminal with
// Write, and what the terminal sends back (lines read from stdin, replies
// to queries) goes to the program from DrainOutput.
package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/raphamorim/go-librio/shim"
)

const columns, rows = 60, 8

// The default program asks for the cursor position (DSR 6) and prints
// the reply it reads back, so both directions show.
const demo = `printf 'hello from %s\n' "$(tty)"; printf '\033[6n'; ` +
	`IFS='[;R' read -rs -d R _ row col; echo "the terminal says the cursor was at row $row, col $col"; ` +
	`printf '\033[1mbold\033[0m and plain\n'`

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"bash", "-c", demo}
	}

	term, err := shim.New(shim.Options{Columns: columns, Rows: rows, Scrollback: 1000})
	if err != nil {
		log.Fatal(err)
	}
	defer term.Close()

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: columns, Rows: rows})
	if err != nil {
		log.Fatal(err)
	}
	defer ptmx.Close()

	// Bytes for the program leave in the order the terminal made them:
	// one lock covers taking them and writing them.
	var toProgram sync.Mutex
	flush := func() {
		toProgram.Lock()
		defer toProgram.Unlock()
		if out := term.DrainOutput(); len(out) > 0 {
			ptmx.Write(out)
		}
	}

	// Program output -> terminal, and the terminal's replies -> program.
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				term.Write(buf[:n])
				flush()
			}
			if err != nil {
				return
			}
		}
	}()

	// Lines on stdin -> terminal input -> program.
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			term.SendText(scanner.Text() + "\r")
			flush()
		}
	}()

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			render(term)
		case <-done:
			cmd.Wait()
			render(term)
			return
		}
	}
}

func render(term *shim.Terminal) {
	frame, err := term.Snapshot()
	if err != nil || len(frame.DirtyRows) == 0 {
		return
	}
	border := "+" + strings.Repeat("-", frame.Columns) + "+"
	fmt.Println(border)
	for row := range frame.Rows {
		fmt.Printf("|%-*s|\n", frame.Columns, frame.LineText(row))
	}
	fmt.Println(border)
}
