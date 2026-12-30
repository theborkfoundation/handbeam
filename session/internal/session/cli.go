package session

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

type RunOptions struct {
	NoVirpipe bool
	DryRun    bool
	ExtraEnv  []string
}

func Run(out io.Writer, opts RunOptions, rawArgs []string) error {
	cfg, _, err := LoadConfig()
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
	if err := ValidateSession(cfg); err != nil {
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
	cfg, _, err := LoadConfig()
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
	if err := ValidateSession(cfg); err != nil {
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
	cfg, _, err := LoadConfig()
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

func addRunFlags(cmd *cobra.Command, opts *RunOptions) {
	cmd.Flags().BoolVar(&opts.NoVirpipe, "no-virpipe", false, "omit virpipe environment for this command")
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

func newUpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "up",
		Short: "Start or reconcile enabled transient session services",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Up(cmd.OutOrStdout())
		},
	}
}

func newDownCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "down",
		Short: "Stop all transient session services",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Down(cmd.OutOrStdout())
		},
	}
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
			return RestartSession(cmd.OutOrStdout(), service)
		},
	}
}

func newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect or initialize session configuration",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "view",
			Short: "Print the config file path and content",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return ConfigView(cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use:   "example",
			Short: "Print a commented example config",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return ConfigExample(cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use:   "path",
			Short: "Print the config file path",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return ConfigPathCommand(cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use:   "validate",
			Short: "Validate the effective configuration",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return ConfigValidate(cmd.OutOrStdout())
			},
		},
		newConfigInitCommand(),
	)
	return cmd
}

func newConfigInitCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create the config file from the example",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ConfigInit(cmd.OutOrStdout(), force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config after backing it up")
	return cmd
}

func newServeSwayCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "serve-sway",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ServeSway(cmd.OutOrStdout())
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
		Example: "  handbeam-session up\n" +
			"  handbeam-session run -- ./game\n" +
			"  handbeam-session down\n" +
			"  handbeam-session status",
	}
	root.AddCommand(
		newRunCommand(),
		newShellCommand(),
		newUpCommand(),
		newDownCommand(),
		newEnvCommand(),
		newStatusCommand(),
		newDoctorCommand(),
		newLogsCommand(),
		newRestartCommand(),
		newConfigCommand(),
		newServeSwayCommand(),
	)
	return root
}
