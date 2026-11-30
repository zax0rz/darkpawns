package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// runLauncher owns the console lifetime as well as the exit status. In a
// terminal, the caller already owns its console; only Explorer needs a pause.
// Keep this outside execute so errors are printed before waiting, including
// errors returned while dispatching to an updated release.
func runLauncher(args []string, explorer bool, run func([]string, io.Reader, *consoleInputState) error, in io.Reader, out, errOut io.Writer) int {
	// Our setup and explicit acknowledgement replace Cobra's timed Windows exit.
	cobra.MousetrapHelpText = ""
	consoleInput := newConsoleInputState()
	defer consoleInput.close()
	if explorer && len(args) == 0 {
		args = []string{"_open"}
	}
	var result error
	if err := run(args, in, consoleInput); err != nil {
		_, writeErr := fmt.Fprintln(errOut, "darkpawns:", err)
		result = errors.Join(err, writeErr)
	}
	if explorer {
		if err := holdExplorerConsole(in, out, consoleInput); err != nil {
			_, writeErr := fmt.Fprintln(errOut, "darkpawns: wait for console input:", err)
			result = errors.Join(result, err, writeErr)
		}
	}
	if result != nil {
		return 1
	}
	return 0
}

func holdExplorerConsole(in io.Reader, out io.Writer, consoleInput *consoleInputState) error {
	if _, err := fmt.Fprint(out, "\nPress Enter to close this window..."); err != nil {
		return err
	}
	if consoleInput != nil && consoleInput.started() {
		_, err := consoleInput.readLine(context.Background(), in)
		return explorerInputError(err)
	}
	_, err := bufio.NewReader(in).ReadString('\n')
	// EOF means the console/input has already closed; never spin or hang trying
	// to keep an unavailable window open. Ctrl+C and closing the window remain
	// normal ways to leave it.
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
