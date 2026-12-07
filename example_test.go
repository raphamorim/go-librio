package rio_test

import (
	"fmt"
	"log"

	rio "github.com/raphamorim/librio-go"
)

// A program asks the terminal where the cursor is (DSR 6). The reply is
// output of the emulator: the host reads it with DrainOutput and sends it
// to the program's input.
func ExampleTerminal_DrainOutput() {
	term, err := rio.New(rio.DefaultOptions())
	if err != nil {
		log.Fatal(err)
	}
	defer term.Close()

	term.Write([]byte("hello\x1b[6n"))
	fmt.Printf("%q\n", term.DrainOutput())
	// Output: "\x1b[1;6R"
}
