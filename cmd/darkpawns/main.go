// darkpawns is the portable operator launcher. The legacy cmd/server flags and
// checkout startup remain unchanged; setup builds on the isolated instance boundary.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/inconshreveable/mousetrap"
	"github.com/spf13/cobra"
	"github.com/zax0rz/darkpawns/internal/portable"
)

var (
	version = "dev"
	commit  = "unknown"
)

func command() *cobra.Command {
	root := &cobra.Command{Use: "darkpawns", Short: "Run a private Dark Pawns instance from a portable release", SilenceUsage: true, SilenceErrors: true, Version: version + " (" + commit + ")"}
	var instance string
	root.PersistentFlags().Bool("plain", false, "Keep legacy plain output; disable interactive presentation")
	root.PersistentFlags().StringVar(&instance, "instance", "", "Instance directory outside the release (required for init/run)")
	bundle := func() (string, error) {
		path, err := os.Executable()
		if err != nil {
			return "", err
		}
		path, err = filepath.EvalSymlinks(path)
		return filepath.Dir(path), err
	}
	validate := func() error {
		if instance == "" {
			return fmt.Errorf("choose an instance directory with --instance <path>")
		}
		return nil
	}
	initCmd := &cobra.Command{Use: "init", Short: "Create a new instance; never overwrite an existing directory", Args: cobra.NoArgs}
	port := initCmd.Flags().Int("port", 4350, "Local web client port")
	telnetPort := initCmd.Flags().Int("telnet-port", 7777, "Loopback telnet port (0 disables it)")
	initCmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if err := validate(); err != nil {
			return err
		}
		base, err := bundle()
		if err != nil {
			return err
		}
		if err := portable.InitWithTelnet(base, instance, *port, *telnetPort); err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Instance created. Run %s to start it in the foreground.\n", portable.OperatorCommand(instance, "run"))
		return err
	}
	runCmd := &cobra.Command{Use: "run", Short: "Run an existing instance in the foreground on localhost", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := validate(); err != nil {
			return err
		}
		base, err := bundle()
		if err != nil {
			return err
		}
		return portable.Run(cmd.Context(), base, instance, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
	}}
	root.AddCommand(initCmd, runCmd, setupCommand(&instance, bundle))
	root.AddCommand(desktopCommand(bundle, portable.Start, openBrowser))
	addLifecycle(root, &instance, bundle)
	addUpdate(root, &instance, bundle)
	addInstances(root)
	return root
}

func execute(args []string, in io.Reader, consoleInput *consoleInputState) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if consoleInput != nil {
		ctx = withConsoleInput(ctx, consoleInput)
	}
	root := command()
	root.SetIn(in)
	root.SetContext(ctx)
	root.SetArgs(args)
	if forwarded, err := forwardActive(root, args); forwarded || err != nil {
		return err
	}
	return root.ExecuteContext(ctx)
}

func main() {
	// Take ownership of Explorer's console before Cobra's Windows pre-exec hook
	// can print its command-line-only notice and terminate the process.
	explorer := mousetrap.StartedByExplorer()
	if code := runLauncher(os.Args[1:], explorer, execute, os.Stdin, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
}
