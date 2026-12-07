// Snap runs a command in a terminal nobody sees, and prints what the terminal
// shows when the command ends or the time is up.
//
//	go run . -wait 1s -keys ':set number\r' vim -n main.go
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/creack/pty"
	librio "github.com/raphamorim/go-librio"
)

func main() {
	log.SetFlags(0)
	cols := flag.Uint("cols", 80, "terminal columns")
	rows := flag.Uint("rows", 24, "terminal rows")
	wait := flag.Duration("wait", 2*time.Second, "how long to let the command run")
	keys := flag.String("keys", "", `text to type halfway through, with Go escapes such as \r`)
	vt := flag.Bool("vt", false, "print colors and styles too, and the scrollback")
	flag.Parse()
	if flag.NArg() == 0 {
		log.Fatal("usage: snap [flags] command [args]")
	}
	if err := run(uint16(*cols), uint16(*rows), *wait, *keys, *vt, flag.Args()); err != nil {
		log.Fatal(err)
	}
}

func run(cols, rows uint16, wait time.Duration, keys string, vt bool, args []string) error {
	keys, err := strconv.Unquote(`"` + keys + `"`)
	if err != nil {
		return fmt.Errorf("-keys: %w", err)
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return err
	}
	defer tty.Close()

	// Input and the terminal's replies to queries go to the program.
	term, err := librio.NewTerminal(
		librio.WithSize(cols, rows),
		librio.WithOutput(func(p []byte) { tty.Write(p) }),
	)
	if err != nil {
		return err
	}
	defer term.Close()

	// The program's output goes to the terminal.
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(term, tty)
		if errors.Is(err, syscall.EIO) { // how Linux says the program is gone
			err = nil
		}
		done <- err
	}()

	typing := time.After(wait / 2)
	timeout := time.After(wait)
	for running := true; running; {
		select {
		case err := <-done:
			if err != nil {
				return err
			}
			running = false
		case <-typing:
			if err := term.SendText(keys); err != nil {
				return err
			}
		case <-timeout:
			running = false
		}
	}

	// Take the picture before ending the program, which may clear the screen.
	var picture string
	if vt {
		picture, err = term.Serialize()
	} else {
		var screen *librio.Screen
		if screen, err = term.Screen(); err == nil {
			picture = screen.String()
		}
	}
	cmd.Process.Kill()
	cmd.Wait()
	if err != nil {
		return err
	}
	fmt.Println(picture)
	return nil
}
