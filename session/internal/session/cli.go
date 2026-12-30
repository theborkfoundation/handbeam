package session

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

type RunOptions struct {
	NoStart   bool
	NoVirpipe bool
	DryRun    bool
	ExtraEnv  []string
}

func Run(out io.Writer, opts RunOptions, rawArgs []string) error {
	cfg, _, err := LoadConfig(true)
	if err != nil {
		return err
	}
	envMap, extraKeys, err := BuildSessionEnv(cfg, opts.NoVirpipe, opts.ExtraEnv)
	if err != nil {
		return err
	}
	args := stripLeadingDashDash(rawArgs)
	if len(args) == 0 {
		return errors.New("a command is required, e.g.: handbeam-session run -- ./game")
	}
	if opts.DryRun {
		fmt.Fprintln(out, "# handbeam-session environment")
		PrintExports(out, envMap, extraKeys)
		fmt.Fprintln(out, "# command")
		fmt.Fprintln(out, ShellJoin(args))
		return nil
	}
	if err := PrepareSession(out, cfg, opts.NoVirpipe, opts.NoStart); err != nil {
		return err
	}
	exe, err := ResolveExecutable(args[0], envMap)
	if err != nil {
		return err
	}
	if err := unix.Exec(exe, args, envSlice(envMap)); err != nil {
		return fmt.Errorf("cannot execute %s: %w", args[0], err)
	}
	return nil
}

func Shell(out io.Writer, opts RunOptions) error {
	cfg, _, err := LoadConfig(true)
	if err != nil {
		return err
	}
	envMap, extraKeys, err := BuildSessionEnv(cfg, opts.NoVirpipe, opts.ExtraEnv)
	if err != nil {
		return err
	}
	shell := envMap["SHELL"]
	if shell == "" {
		shell = "/bin/sh"
	}
	if opts.DryRun {
		fmt.Fprintln(out, "# handbeam-session environment")
		PrintExports(out, envMap, extraKeys)
		fmt.Fprintln(out, "# shell")
		fmt.Fprintln(out, ShellQuote(shell))
		return nil
	}
	if err := PrepareSession(out, cfg, opts.NoVirpipe, opts.NoStart); err != nil {
		return err
	}
	exe, err := ResolveExecutable(shell, envMap)
	if err != nil {
		return err
	}
	if err := unix.Exec(exe, []string{shell}, envSlice(envMap)); err != nil {
		return fmt.Errorf("cannot execute shell %s: %w", shell, err)
	}
	return nil
}

func Env(out io.Writer, noVirpipe bool, extraEnv []string) error {
	cfg, _, err := LoadConfig(true)
	if err != nil {
		return err
	}
	envMap, extraKeys, err := BuildSessionEnv(cfg, noVirpipe, extraEnv)
	if err != nil {
		return err
	}
	PrintExports(out, envMap, extraKeys)
	return nil
}

func newInstallCommand() *cobra.Command {
	var (
		virpipeFlag   bool
		noVirpipeFlag bool
		agentFlag     bool
		noAgentFlag   bool
		libseatFlag   string
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install or update config, units and services",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := InstallOptions{}
			if cmd.Flags().Changed("virpipe") {
				value := virpipeFlag
				opts.Virpipe = &value
			}
			if cmd.Flags().Changed("no-virpipe") {
				value := !noVirpipeFlag
				opts.Virpipe = &value
			}
			if cmd.Flags().Changed("agent") {
				value := agentFlag
				opts.Agent = &value
			}
			if cmd.Flags().Changed("no-agent") {
				value := !noAgentFlag
				opts.Agent = &value
			}
			if cmd.Flags().Changed("libseat") {
				opts.Libseat = libseatFlag
			}
			return Install(cmd.OutOrStdout(), opts)
		},
	}
	cmd.Flags().BoolVar(&virpipeFlag, "virpipe", false, "enable the shared virpipe service")
	cmd.Flags().BoolVar(&noVirpipeFlag, "no-virpipe", false, "disable the shared virpipe service")
	cmd.Flags().BoolVar(&agentFlag, "agent", false, "enable the Handbeam agent service")
	cmd.Flags().BoolVar(&noAgentFlag, "no-agent", false, "disable the Handbeam agent service")
	cmd.Flags().StringVar(&libseatFlag, "libseat", "", "libseat backend: auto, seatd or builtin")
	cmd.MarkFlagsMutuallyExclusive("virpipe", "no-virpipe")
	cmd.MarkFlagsMutuallyExclusive("agent", "no-agent")
	return cmd
}

func addRunFlags(cmd *cobra.Command, opts *RunOptions) {
	cmd.Flags().BoolVar(&opts.NoStart, "no-start", false, "do not start inactive user services")
	cmd.Flags().BoolVar(&opts.NoVirpipe, "no-virpipe", false, "omit virpipe environment even if enabled")
	cmd.Flags().StringArrayVar(&opts.ExtraEnv, "env", nil, "add or override KEY=VALUE (repeatable)")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "print resolved environment and command")
}

func newRunCommand() *cobra.Command {
	opts := RunOptions{}
	cmd := &cobra.Command{
		Use:   "run [flags] -- <command> [args...]",
		Short: "Run a command inside the session environment",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return Run(cmd.OutOrStdout(), opts, args)
		},
	}
	addRunFlags(cmd, &opts)
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func newShellCommand() *cobra.Command {
	opts := RunOptions{}
	cmd := &cobra.Command{
		Use:   "shell [flags]",
		Short: "Open an interactive shell inside the session environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Shell(cmd.OutOrStdout(), opts)
		},
	}
	addRunFlags(cmd, &opts)
	return cmd
}

func newEnvCommand() *cobra.Command {
	var (
		noVirpipe bool
		extraEnv  []string
	)
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Print shell exports for the session environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Env(cmd.OutOrStdout(), noVirpipe, extraEnv)
		},
	}
	cmd.Flags().BoolVar(&noVirpipe, "no-virpipe", false, "omit virpipe environment even if enabled")
	cmd.Flags().StringArrayVar(&extraEnv, "env", nil, "add or override KEY=VALUE (repeatable)")
	return cmd
}

func newStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show session service and socket status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Status(cmd.OutOrStdout())
		},
	}
}

func newDoctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check session prerequisites and health",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Doctor(cmd.OutOrStdout())
		},
	}
}

func newLogsCommand() *cobra.Command {
	var (
		follow bool
		lines  int
	)
	cmd := &cobra.Command{
		Use:   "logs [service]",
		Short: "Show journal logs for session services",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			service := ""
			if len(args) == 1 {
				service = args[0]
			}
			return Logs(service, follow, lines)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow output")
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "lines to show")
	return cmd
}

func newRestartCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "restart [service]",
		Short: "Restart one or all session services",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			service := ""
			if len(args) == 1 {
				service = args[0]
			}
			return Restart(cmd.OutOrStdout(), service)
		},
	}
}

func newServeWaylandCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "serve-wayland",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ServeWayland(cmd.OutOrStdout())
		},
	}
}

func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           ScriptName,
		Short:         "Headless Sway/virpipe/Handbeam session manager",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newInstallCommand(),
		newRunCommand(),
		newShellCommand(),
		newEnvCommand(),
		newStatusCommand(),
		newDoctorCommand(),
		newLogsCommand(),
		newRestartCommand(),
		newServeWaylandCommand(),
	)
	return root
}
